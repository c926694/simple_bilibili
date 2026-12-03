package bootstrap

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jmoiron/sqlx"
	miniogo "github.com/minio/minio-go/v7"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/outbox"
	"simple_bilibili/backend/internal/modules/social"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/snowflake"
	"simple_bilibili/backend/internal/pkg/tx"
)

const (
	dynamicsURL      = "/api/v1/dynamics"
	notificationsURL = "/api/v1/notifications"
)

type socialPage[T any] struct {
	Items      []T
	Total      int64
	PageSize   int    `json:"page_size"`
	NextCursor string `json:"next_cursor"`
	HasMore    bool   `json:"has_more"`
}

type socialTestUser struct {
	userTokens
	User integrationProfile
}

func (u socialTestUser) path() string { return "/api/v1/users/" + u.User.ID }

func TestSocialIntegration(t *testing.T) {
	if os.Getenv("BILIBILI_SOCIAL_INTEGRATION") != "1" {
		t.Skip("设置 BILIBILI_SOCIAL_INTEGRATION=1 以使用真实容器")
	}
	for _, key := range []string{"MYSQL_ADDR", "MYSQL_USER", "MYSQL_PASSWORD", "MYSQL_DATABASE", "REDIS_ADDR", "REDIS_USERNAME",
		"REDIS_PASSWORD", "REDIS_DB", "MINIO_ENDPOINT", "MINIO_ACCESS_KEY", "MINIO_SECRET_KEY", "MINIO_SECURE",
		"ROCKETMQ_NAME_SERVERS", "FFMPEG_BINARY", "FFMPEG_PROBE_BINARY"} {
		if value, ok := os.LookupEnv("BILIBILI_USER_TEST_" + key); ok {
			t.Setenv("BILIBILI_"+key, value)
		}
	}
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(cfg.MySQL.Database, "_test") {
		t.Fatal("社交测试要求使用独立的 MySQL 测试数据库")
	}
	nonce := strings.ToLower(rand.Text())[:16]
	cfg.MinIO.Bucket = "bilibili-social-test-" + nonce
	cfg.MinIO.PublicEndpoint = testUploadProxy(t, cfg.MinIO)
	cfg.MinIO.PublicSecure = false
	cfg.FFmpeg.WorkDir = filepath.Join(t.TempDir(), "transcode")
	cfg.App.TrustedProxies = []string{"127.0.0.1/32"}
	cfg.Social.FanoutThreshold = 2
	app, err := New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	objects := cleanAvatarTestBucket(t, cfg.MinIO)
	var users []socialTestUser
	c := userIntegration{client: &http.Client{Timeout: 10 * time.Second}, ip: "2001:db8:50c::8"}
	t.Cleanup(func() { cleanSocialRows(t, app, c.ip, users) })
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- app.serveAPIAndWorker(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	c.url = "http://" + listener.Addr().String()
	c.call(t, http.MethodGet, "/healthz", "", nil, 0, nil)
	for _, label := range []string{"viewer", "small", "large", "other"} {
		var u socialTestUser
		c.call(t, http.MethodPost, authURL+"/register", "", map[string]string{
			"username": "social_" + label + "_" + nonce, "password": "1", "nickname": label,
		}, 0, &u)
		users = append(users, u)
	}
	viewer, small, large, other := users[0], users[1], users[2], users[3]

	t.Run("业务和发件箱一起回退", func(t *testing.T) {
		verifySocialOutboxRollback(t, app, viewer.User.ID, small.User.ID)
	})
	t.Run("关注计数和游标", func(t *testing.T) {
		verifySocialFollows(t, c, viewer, small, large, other)
	})
	t.Run("动态分发与图片", func(t *testing.T) {
		verifySocialDynamics(t, c, app, cfg.MinIO, objects, viewer, small, large, other)
	})
	t.Run("投稿动态和站内通知", func(t *testing.T) {
		verifySocialNotifications(t, c, app, cfg, viewer, small)
	})
	t.Run("互关私信和已读状态", func(t *testing.T) {
		verifyPrivateMessages(t, c, viewer, small, other)
	})
}

func verifyPrivateMessages(t *testing.T, c userIntegration, sender, receiver, outsider socialTestUser) {
	t.Helper()
	const base = "/api/v1/private"
	wsURL := "ws" + strings.TrimPrefix(c.url, "http") + "/ws/private-messages"
	connect := func() *websocket.Conn {
		t.Helper()
		dialer := websocket.Dialer{Subprotocols: []string{"bilibili", "bearer." + receiver.Access}, HandshakeTimeout: 5 * time.Second}
		conn, _, err := dialer.DialContext(t.Context(), wsURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	readFrame := func(conn *websocket.Conn, kind string, messageID int64) {
		t.Helper()
		if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var frame struct {
			Type string
			Data struct {
				ID     int64 `json:"id,string"`
				ReadID int64 `json:"last_read_message_id,string"`
			}
		}
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatal(err)
		}
		if frame.Type != kind || max(frame.Data.ID, frame.Data.ReadID) != messageID {
			t.Fatalf("私信事件为 %+v，期望 %s %d", frame, kind, messageID)
		}
	}
	c.call(t, http.MethodPost, base+"/messages", outsider.Access, map[string]string{
		"recipient_id": receiver.User.ID, "content": "未经互关的消息", "client_message_id": "blocked",
	}, 10003, nil)
	conn := connect()
	send := func(clientID, content string) social.PrivateMessage {
		t.Helper()
		var result social.PrivateMessage
		c.call(t, http.MethodPost, base+"/messages", sender.Access, map[string]string{
			"recipient_id": receiver.User.ID, "content": content, "client_message_id": clientID,
		}, 0, &result)
		return result
	}
	first := send("first", "在线消息")
	readFrame(conn, "message_created", first.ID)
	if duplicate := send("first", "客户端重试"); duplicate.ID != first.ID || duplicate.Content != first.Content {
		t.Fatalf("重试返回 %+v，期望 %+v", duplicate, first)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	second := send("second", "离线消息")
	conv := base + "/conversations/" + strconv.FormatInt(first.ConversationID, 10)
	var page socialPage[social.PrivateMessage]
	c.call(t, http.MethodGet, conv+"/messages?page_size=1", outsider.Access, nil, 10003, nil)
	c.call(t, http.MethodGet, conv+"/messages?page_size=1", receiver.Access, nil, 0, &page)
	if len(page.Items) != 1 || page.Items[0].ID != second.ID || page.NextCursor == "" {
		t.Fatalf("离线历史为 %+v", page)
	}
	c.call(t, http.MethodGet, conv+"/messages?page_size=1&cursor="+page.NextCursor, receiver.Access, nil, 0, &page)
	if len(page.Items) != 1 || page.Items[0].ID != first.ID || page.NextCursor != "" {
		t.Fatalf("私信历史末页为 %+v", page)
	}
	type item struct {
		Unread int64 `json:"unread_count"`
		ReadID int64 `json:"last_read_message_id,string"`
	}
	checkUnread := func(unread, readID int64) {
		t.Helper()
		var list socialPage[item]
		c.call(t, http.MethodGet, base+"/conversations", receiver.Access, nil, 0, &list)
		if len(list.Items) != 1 || list.Items[0] != (item{Unread: unread, ReadID: readID}) {
			t.Fatalf("私信会话为 %+v，期望未读 %d，已读位置 %d", list, unread, readID)
		}
	}
	checkUnread(2, 0)
	reopened := connect()
	read := map[string]string{"last_read_message_id": strconv.FormatInt(second.ID, 10)}
	c.call(t, http.MethodPut, conv+"/read", outsider.Access, read, 10003, nil)
	c.call(t, http.MethodPut, conv+"/read", receiver.Access, read, 0, nil)
	readFrame(reopened, "conversation_read", second.ID)
	checkUnread(0, second.ID)
	c.call(t, http.MethodDelete, receiver.path()+"/follow", sender.Access, nil, 0, nil)
	c.call(t, http.MethodPost, base+"/messages", sender.Access, map[string]string{
		"recipient_id": receiver.User.ID, "content": "取消关注后的消息", "client_message_id": "after-unfollow",
	}, 10003, nil)
	c.call(t, http.MethodGet, conv+"/messages", sender.Access, nil, 0, &page)
	if len(page.Items) != 2 {
		t.Fatalf("取关后的会话历史为 %+v", page)
	}
}

func verifySocialOutboxRollback(t *testing.T, app *App, sourceID, targetID string) {
	t.Helper()
	ctx := t.Context()
	source, err := strconv.ParseInt(sourceID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	target, err := strconv.ParseInt(targetID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := snowflake.New(1000)
	if err != nil {
		t.Fatal(err)
	}
	event := mq.NotificationEvent{ID: ids.Next(), ReceiverID: target, SenderID: source, NotifyType: 3,
		Content: "关注了你", CreatedAt: time.Now().UTC()}
	destination := outbox.NewStore(app.db)
	rollback := errors.New("测试事务回退")
	err = tx.WithTx(ctx, app.db, func(ctx context.Context) error {
		if err := app.Modules.User.ChangeFollowCounts(ctx, source, target, 1); err != nil {
			return err
		}
		if err := destination.Enqueue(ctx, event.ID, mq.NotificationTopic, event); err != nil {
			return err
		}
		accounts, err := app.Modules.User.SocialAccounts(ctx, []int64{source, target})
		if err != nil {
			return err
		}
		var exists bool
		if err := sqlx.GetContext(ctx, tx.Executor(ctx, app.db), &exists,
			"SELECT EXISTS(SELECT 1 FROM social_outbox WHERE id = ?)", event.ID); err != nil {
			return err
		}
		if accounts[source].Following != 1 || accounts[target].Followers != 1 || !exists {
			t.Errorf("事务内的关注计数或发件箱记录不符: %v，已记录 %t", accounts, exists)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("事务返回 %v，期望测试回退错误", err)
	}
	accounts, err := app.Modules.User.SocialAccounts(ctx, []int64{source, target})
	if err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := app.db.GetContext(ctx, &exists, "SELECT EXISTS(SELECT 1 FROM social_outbox WHERE id = ?)", event.ID); err != nil {
		t.Fatal(err)
	}
	if accounts[source].Following != 0 || accounts[target].Followers != 0 || exists {
		t.Fatalf("回退后的关注计数或发件箱记录不符: %v，已记录 %t", accounts, exists)
	}
}

func verifySocialFollows(t *testing.T, c userIntegration, viewer, small, large, other socialTestUser) {
	path := small.path() + "/follow"
	c.call(t, http.MethodPost, viewer.path()+"/follow", viewer.Access, nil, 50001, nil)
	c.call(t, http.MethodPost, "/api/v1/users/1/follow", viewer.Access, nil, 11006, nil)
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		var group sync.WaitGroup
		for range 8 {
			group.Add(1)
			go func() {
				defer group.Done()
				got, err := c.request(t.Context(), method, path, viewer.Access, nil)
				if err != nil || got.Code != 0 {
					t.Errorf("并发 %s 关注关系返回 %+v，%v", method, got, err)
				}
			}()
		}
		group.Wait()
		var result struct {
			FollowerCount  int64 `json:"follower_count"`
			FollowingCount int64 `json:"following_count"`
		}
		c.call(t, method, path, viewer.Access, nil, 0, &result)
		var want int64
		if method == http.MethodPost {
			want = 1
		}
		if result.FollowerCount != want || result.FollowingCount != want {
			t.Fatalf("关注人数计算错误: %+v", result)
		}
	}
	for _, pair := range [][2]socialTestUser{{viewer, small}, {viewer, large}, {other, large}, {small, viewer}} {
		c.call(t, http.MethodPost, pair[1].path()+"/follow", pair[0].Access, nil, 0, nil)
	}
	var state social.FollowState
	c.call(t, http.MethodGet, small.path()+"/follow-status", viewer.Access, nil, 0, &state)
	if !state.Following || !state.FollowedBy || !state.Mutual {
		t.Fatalf("互相关注状态为 %+v", state)
	}
	c.call(t, http.MethodGet, small.path()+"/follow-status", "", nil, 0, &state)
	if state != (social.FollowState{}) {
		t.Fatalf("游客关注状态为 %+v", state)
	}
	type item struct {
		User struct{ ID string }
		social.FollowState
		FollowedAt time.Time `json:"followed_at"`
	}
	for _, query := range []struct{ path, newest, oldest string }{
		{viewer.path() + "/following?page_size=1", large.User.ID, small.User.ID},
		{large.path() + "/followers?page_size=1", other.User.ID, viewer.User.ID},
	} {
		var page socialPage[item]
		c.call(t, http.MethodGet, query.path, viewer.Access, nil, 0, &page)
		if len(page.Items) != 1 || page.Items[0].User.ID != query.newest || page.Items[0].FollowedAt.IsZero() ||
			page.Total != 2 || !page.HasMore || page.NextCursor == "" || page.PageSize != 1 {
			t.Fatalf("关注列表首页为 %+v", page)
		}
		c.call(t, http.MethodGet, query.path+"&cursor="+url.QueryEscape(page.NextCursor), viewer.Access, nil, 0, &page)
		if len(page.Items) != 1 || page.Items[0].User.ID != query.oldest || page.Total != 2 || page.HasMore || page.NextCursor != "" {
			t.Fatalf("关注列表末页为 %+v", page)
		}
		if query.oldest == small.User.ID && !page.Items[0].Mutual {
			t.Fatalf("关注列表缺少查看者的互关状态: %+v", page.Items[0])
		}
		c.call(t, http.MethodGet, query.path+"&cursor=%25", viewer.Access, nil, 10001, nil)
	}
}

func verifySocialDynamics(t *testing.T, c userIntegration, app *App, cfg config.MinIO, objects *miniogo.Client, viewer, small, large, other socialTestUser) {
	var pngFile bytes.Buffer
	if err := png.Encode(&pngFile, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	sign := func() signedImage {
		t.Helper()
		var signed signedImage
		c.call(t, http.MethodPost, uploadsURL+"/image-presign", small.Access, map[string]any{
			"biz_type": "dynamic", "content_type": "image/png", "file_size": pngFile.Len(),
		}, 0, &signed)
		c.putPresigned(t, signed.UploadURL, signed.Headers, pngFile.Bytes())
		return signed
	}
	signed := sign()
	c.call(t, http.MethodPost, dynamicsURL, other.Access, map[string]any{"image_urls": []string{signed.PublicURL}}, 10001, nil)
	var smallPost, largePost social.DynamicItem
	c.call(t, http.MethodPost, dynamicsURL, small.Access, map[string]any{
		"content": "  配图动态  ", "image_urls": []string{signed.PublicURL},
	}, 0, &smallPost)
	if smallPost.Type != 2 || smallPost.Content != "配图动态" || smallPost.Video != nil ||
		len(smallPost.ImageURLs) != 1 || !strings.HasPrefix(smallPost.ImageURLs[0], "/storage/dynamics/"+small.User.ID+"/") {
		t.Fatalf("图文动态返回 %+v", smallPost)
	}
	key := strings.TrimPrefix(smallPost.ImageURLs[0], "/storage/")
	if _, err := objects.StatObject(t.Context(), cfg.Bucket, key, miniogo.StatObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := objects.StatObject(t.Context(), cfg.Bucket, signed.ObjectKey, miniogo.StatObjectOptions{}); miniogo.ToErrorResponse(err).Code != "NoSuchKey" {
		t.Fatalf("配图临时对象查询返回 %v", err)
	}
	c.call(t, http.MethodPost, dynamicsURL, large.Access, map[string]string{"content": "大账号动态"}, 0, &largePost)
	waitInteraction(t, func() bool {
		var inbox int
		err := app.db.GetContext(t.Context(), &inbox,
			"SELECT COUNT(*) FROM dynamic_inbox WHERE receiver_id = ? AND dynamic_id = ? AND author_id = ? AND dynamic_type = 2 AND video_id IS NULL",
			viewer.User.ID, smallPost.ID, small.User.ID)
		if err != nil {
			t.Fatal(err)
		}
		return inbox == 1
	})
	waitInteraction(t, func() bool {
		var pending int
		err := app.db.GetContext(t.Context(), &pending, "SELECT COUNT(*) FROM social_outbox WHERE topic = ?", mq.DynamicFanoutTopic)
		if err != nil {
			t.Fatal(err)
		}
		return pending == 0
	})
	var n int
	if err := app.db.GetContext(t.Context(), &n, "SELECT COUNT(*) FROM dynamic_inbox WHERE dynamic_id = ?", largePost.ID); err != nil || n != 1 {
		t.Fatalf("大账号动态收件箱有 %d 条，%v", n, err)
	}
	var feed socialPage[social.DynamicItem]
	query := dynamicsURL + "/feed?type=text&page_size=1"
	c.call(t, http.MethodGet, query, viewer.Access, nil, 0, &feed)
	if len(feed.Items) != 1 || feed.Items[0].ID != largePost.ID || !feed.HasMore || feed.NextCursor == "" {
		t.Fatalf("关注动态首页为 %+v", feed)
	}
	cursor := url.QueryEscape(feed.NextCursor)
	c.call(t, http.MethodGet, query+"&cursor="+cursor, viewer.Access, nil, 0, &feed)
	if len(feed.Items) != 1 || feed.Items[0].ID != smallPost.ID || feed.HasMore || feed.NextCursor != "" {
		t.Fatalf("关注动态末页为 %+v", feed)
	}
	c.call(t, http.MethodGet, dynamicsURL+"/feed?type=video&cursor="+cursor, viewer.Access, nil, 10001, nil)
	c.call(t, http.MethodGet, dynamicsURL+"/feed?author_id="+other.User.ID, viewer.Access, nil, 0, &feed)
	if feed.Items == nil || len(feed.Items) != 0 {
		t.Fatalf("未关注作者筛选返回 %+v", feed)
	}
	c.call(t, http.MethodDelete, dynamicsURL+"/"+strconv.FormatInt(smallPost.ID, 10), viewer.Access, nil, 10003, nil)
	c.call(t, http.MethodDelete, dynamicsURL+"/"+strconv.FormatInt(smallPost.ID, 10), small.Access, nil, 0, nil)
	c.call(t, http.MethodDelete, dynamicsURL+"/"+strconv.FormatInt(smallPost.ID, 10), small.Access, nil, 50002, nil)
	if _, err := objects.StatObject(t.Context(), cfg.Bucket, key, miniogo.StatObjectOptions{}); miniogo.ToErrorResponse(err).Code != "NoSuchKey" {
		t.Fatalf("动态删除后图片查询返回 %v", err)
	}
	if err := app.db.GetContext(t.Context(), &n, "SELECT COUNT(*) FROM dynamic_inbox WHERE dynamic_id = ?", smallPost.ID); err != nil || n != 0 {
		t.Fatalf("动态删除后收件箱有 %d 条，%v", n, err)
	}
	c.call(t, http.MethodPost, dynamicsURL, small.Access, map[string]string{"content": "第二条"}, 0, nil)
	c.call(t, http.MethodPost, dynamicsURL, small.Access, map[string]string{"content": "第三条"}, 0, nil)
	c.call(t, http.MethodPost, dynamicsURL, small.Access, map[string]string{"content": "限制发布"}, 10005, nil)
}

func verifySocialNotifications(t *testing.T, c userIntegration, app *App, cfg config.Config, viewer, author socialTestUser) {
	sample := videoSample(t, cfg.FFmpeg.Binary, "320x180", false)
	task := c.uploadVideoSample(t, author.Access, "social.mp4", sample)
	create := func(title, uploadID string) integrationVideo {
		t.Helper()
		var video integrationVideo
		c.call(t, http.MethodPost, videosURL, author.Access, map[string]any{"title": title, "category_id": 1, "upload_task_id": uploadID}, 0, &video)
		return video
	}
	first := create("社交测试稿件", task)
	c.waitVideoState(t, first.BVID, author.Access, 3)
	reused := create("复用社交测试稿件", task)
	if reused.Status != 3 {
		t.Fatalf("复用稿件状态为 %d", reused.Status)
	}
	var profile socialPage[social.DynamicItem]
	waitInteraction(t, func() bool {
		c.call(t, http.MethodGet, author.path()+"/dynamics?type=video", "", nil, 0, &profile)
		return profile.Total == 2 && len(profile.Items) == 2
	})
	if len(profile.Items) != 2 || profile.Items[0].Video.BVID != reused.BVID ||
		profile.Items[1].Video.BVID != first.BVID || len(profile.Items[0].ImageURLs) != 0 {
		t.Fatalf("投稿动态列表为 %+v", profile)
	}
	// 验证推模式视频动态在收件箱内已冗余 author_id、dynamic_type 与 video_id，且关注动态流可直接按视频筛选读取。
	waitInteraction(t, func() bool {
		var matched int
		err := app.db.GetContext(t.Context(), &matched,
			"SELECT COUNT(*) FROM dynamic_inbox WHERE receiver_id = ? AND author_id = ? AND dynamic_type = 1 AND video_id IN (?, ?)",
			viewer.User.ID, author.User.ID, first.ID, reused.ID)
		if err != nil {
			t.Fatal(err)
		}
		return matched == 2
	})
	var videoFeed socialPage[social.DynamicItem]
	c.call(t, http.MethodGet, dynamicsURL+"/feed?type=video&author_id="+author.User.ID, viewer.Access, nil, 0, &videoFeed)
	if len(videoFeed.Items) != 2 || videoFeed.Items[0].Video == nil || videoFeed.Items[1].Video == nil ||
		videoFeed.Items[0].Video.BVID != reused.BVID || videoFeed.Items[1].Video.BVID != first.BVID {
		t.Fatalf("收件箱视频动态流返回 %+v", videoFeed)
	}
	path := videosURL + "/" + first.BVID
	var comment struct{ ID string }
	c.call(t, http.MethodPost, path+"/comments", viewer.Access, map[string]string{"content": "第一条评论"}, 0, &comment)
	c.call(t, http.MethodPost, path+"/comments", author.Access, map[string]string{"content": "回复测试", "parent_id": comment.ID}, 0, nil)
	c.call(t, http.MethodPost, "/api/v1/comments/"+comment.ID+"/reaction", author.Access, map[string]int{"type": 1}, 0, nil)
	for range 2 {
		c.call(t, http.MethodPost, path+"/like", viewer.Access, nil, 0, nil)
	}
	c.call(t, http.MethodPost, path+"/like", author.Access, nil, 0, nil)

	type counts struct{ Total, Reply, Like, Follow, System int }
	var got counts
	want := counts{Total: 6, Reply: 1, Like: 1, Follow: 2, System: 2}
	waitInteraction(t, func() bool {
		c.call(t, http.MethodGet, notificationsURL+"/unread-count", author.Access, nil, 0, &got)
		return got == want
	})
	waitInteraction(t, func() bool {
		c.call(t, http.MethodGet, notificationsURL+"/unread-count", viewer.Access, nil, 0, &got)
		return got == (counts{Total: 3, Reply: 1, Like: 1, Follow: 1})
	})
	cacheKey := "social:unread:{" + author.User.ID + "}"
	fields, err := app.redis.HGetAll(t.Context(), cacheKey).Result()
	if err != nil || fields["1"] != "1" || fields["2"] != "1" || fields["3"] != "2" || fields["4"] != "2" {
		t.Fatalf("Redis 未读分类返回 %v，%v", fields, err)
	}
	var list socialPage[social.NotificationItem]
	c.call(t, http.MethodGet, notificationsURL+"?type=1", author.Access, nil, 0, &list)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Sender == nil || list.Items[0].Video == nil ||
		list.Items[0].Video.BVID != first.BVID || list.Items[0].Content != "第一条评论" {
		t.Fatalf("回复通知返回 %+v", list)
	}
	id := strconv.FormatInt(list.Items[0].ID, 10)
	c.call(t, http.MethodPost, notificationsURL+"/read", author.Access, map[string]any{"id": id, "all": true}, 10001, nil)
	c.call(t, http.MethodPost, notificationsURL+"/read", author.Access, map[string]string{"id": id}, 0, &got)
	if got.Reply != 0 || got.Total != 5 {
		t.Fatalf("单条已读后返回 %+v", got)
	}
	c.call(t, http.MethodGet, notificationsURL+"?page_size=1", author.Access, nil, 0, &list)
	if len(list.Items) != 1 || !list.HasMore || list.NextCursor == "" || list.Total != 6 {
		t.Fatalf("通知首页为 %+v", list)
	}
	latest := list.Items[0].ID
	cursor := url.QueryEscape(list.NextCursor)
	c.call(t, http.MethodGet, notificationsURL+"?type=2&cursor="+cursor, author.Access, nil, 10001, nil)
	c.call(t, http.MethodGet, notificationsURL+"?page_size=1&cursor="+cursor, author.Access, nil, 0, &list)
	if len(list.Items) != 1 || list.Items[0].ID == latest || list.Total != 6 {
		t.Fatalf("通知第二页为 %+v", list)
	}
	c.call(t, http.MethodPost, notificationsURL+"/read", author.Access, map[string]int{"notify_type": 2}, 0, &got)
	if got.Like != 0 || got.Total != 4 {
		t.Fatalf("按分类已读后返回 %+v", got)
	}
	c.call(t, http.MethodPost, notificationsURL+"/read", author.Access, map[string]bool{"all": true}, 0, &got)
	if got != (counts{}) {
		t.Fatalf("全部已读后返回 %+v", got)
	}
	verifyNotificationReplay(t, c, app, author, list.Total)
	if err := app.redis.Del(t.Context(), cacheKey).Err(); err != nil {
		t.Fatal(err)
	}
	c.call(t, http.MethodGet, notificationsURL+"/unread-count", author.Access, nil, 0, &got)
	if got != (counts{}) {
		t.Fatalf("未读缓存回填后返回 %+v", got)
	}
	badTask := c.uploadVideoSample(t, author.Access, "broken.mp4", []byte("无效的视频文件"))
	failed := create("无法转码的稿件", badTask)
	c.waitVideoState(t, failed.BVID, author.Access, 4)
	waitInteraction(t, func() bool {
		c.call(t, http.MethodGet, notificationsURL+"/unread-count", author.Access, nil, 0, &got)
		return got == (counts{Total: 1, System: 1})
	})
	c.call(t, http.MethodGet, notificationsURL+"?type=4", author.Access, nil, 0, &list)
	if len(list.Items) != 3 || list.Items[0].Sender != nil || list.Items[0].Video == nil ||
		list.Items[0].Video.BVID != failed.BVID || list.Items[0].Content != "视频转码失败" {
		t.Fatalf("转码失败通知返回 %+v", list)
	}
	c.call(t, http.MethodDelete, videosURL+"/"+reused.BVID, author.Access, nil, 0, nil)
	c.call(t, http.MethodGet, author.path()+"/dynamics?type=video", "", nil, 0, &profile)
	if profile.Total != 1 || len(profile.Items) != 1 || profile.Items[0].Video.BVID != first.BVID {
		t.Fatalf("稿件下架后动态列表为 %+v", profile)
	}
}

func verifyNotificationReplay(t *testing.T, c userIntegration, app *App, receiver socialTestUser, wantTotal int64) {
	t.Helper()
	var row struct {
		ID         int64
		ReceiverID int64 `db:"receiver_id"`
		SenderID   int64 `db:"sender_id"`
		Content    string
		CreatedAt  time.Time `db:"created_at"`
	}
	if err := app.db.GetContext(t.Context(), &row,
		"SELECT id, receiver_id, sender_id, content, created_at FROM notification WHERE receiver_id = ? AND notify_type = 3 ORDER BY id LIMIT 1",
		receiver.User.ID); err != nil {
		t.Fatal(err)
	}
	event := mq.NotificationEvent{
		ID: row.ID, ReceiverID: row.ReceiverID, SenderID: row.SenderID, NotifyType: 3, Content: row.Content, CreatedAt: row.CreatedAt,
	}
	// 直接等待同一条消息处理完成，再检查数据库和缓存。
	if err := app.Modules.Social.SaveNotification(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	var unread struct{ Total int }
	c.call(t, http.MethodGet, notificationsURL+"/unread-count", receiver.Access, nil, 0, &unread)
	if unread.Total != 0 {
		t.Fatalf("通知重投后未读数为 %d", unread.Total)
	}
	var list socialPage[social.NotificationItem]
	c.call(t, http.MethodGet, notificationsURL+"?type=", receiver.Access, nil, 0, &list)
	if list.Total != wantTotal {
		t.Fatalf("通知重投后消息总数为 %d，期望 %d", list.Total, wantTotal)
	}
}

func cleanSocialRows(t *testing.T, app *App, ip string, users []socialTestUser) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := app.db.ExecContext(ctx, query, args...); err != nil {
			t.Error(err)
		}
	}
	keys := []string{"rate:auth:register:" + ip}
	for _, u := range users {
		id := u.User.ID
		var conversations []int64
		if err := app.db.SelectContext(ctx, &conversations, "SELECT id FROM private_conversation WHERE lower_user_id = ? OR upper_user_id = ?", id, id); err != nil {
			t.Error(err)
		}
		for _, conversationID := range conversations {
			exec("DELETE FROM private_message WHERE conversation_id = ?", conversationID)
			exec("DELETE FROM private_conversation WHERE id = ?", conversationID)
		}
		var postIDs []int64
		if err := app.db.SelectContext(ctx, &postIDs, "SELECT id FROM dynamic_post WHERE user_id = ?", id); err != nil {
			t.Error(err)
		}
		for _, postID := range postIDs {
			exec("DELETE FROM dynamic_inbox WHERE dynamic_id = ?", postID)
		}
		var videos []struct {
			ID   int64
			BVID string `db:"bv_id"`
		}
		if err := app.db.SelectContext(ctx, &videos, "SELECT id, bv_id FROM video WHERE author_id = ?", id); err != nil {
			t.Error(err)
		}
		for _, video := range videos {
			var comments []int64
			if err := app.db.SelectContext(ctx, &comments, "SELECT id FROM comment WHERE video_id = ?", video.ID); err != nil {
				t.Error(err)
			}
			for _, comment := range comments {
				exec("DELETE FROM comment_reaction WHERE comment_id = ?", comment)
			}
			for _, table := range []string{"comment", "comment_stat_outbox", "interaction_stat_outbox", "social_video_publication",
				"video_interaction", "video_part", "video_stat", "video_stat_event"} {
				exec("DELETE FROM "+table+" WHERE video_id = ?", video.ID)
			}
			exec("DELETE FROM video WHERE id = ?", video.ID)
			key := "video:detail:{" + video.BVID + "}"
			keys = append(keys, key)
		}
		exec("DELETE FROM user_follow WHERE followee_id = ? OR follower_id = ?", id, id)
		exec("DELETE FROM notification WHERE receiver_id = ? OR sender_id = ?", id, id)
		exec("DELETE FROM dynamic_post WHERE user_id = ?", id)
		exec("DELETE FROM upload_task WHERE user_id = ?", id)
		cleanTestCheckin(t, ctx, app, id)
		exec("DELETE FROM user WHERE id = ?", id)
		key := "social:unread:{" + id + "}"
		keys = append(keys, key, "user:refresh:"+id, "rate:user:comment:"+id, "rate:user:dynamic:"+id)
	}
	if err := app.redis.Del(ctx, keys...).Err(); err != nil {
		t.Error(err)
	}
}
