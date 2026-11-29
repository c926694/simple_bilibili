package bootstrap

import (
	"context"
	"crypto/rand"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/modules/comment"
	"simple_bilibili/backend/internal/pkg/snowflake"
)

type commentPage struct {
	Items    []comment.Item
	Total    int64
	TotalAll int64 `json:"total_all"`
	Page     int
	PageSize int `json:"page_size"`
}

func TestCommentIntegration(t *testing.T) {
	if os.Getenv("BILIBILI_COMMENT_INTEGRATION") != "1" {
		t.Skip("设置 BILIBILI_COMMENT_INTEGRATION=1 以使用真实容器")
	}
	for _, key := range []string{"MYSQL_ADDR", "MYSQL_USER", "MYSQL_PASSWORD", "MYSQL_DATABASE", "REDIS_ADDR", "REDIS_USERNAME",
		"REDIS_PASSWORD", "REDIS_DB", "MINIO_ENDPOINT", "MINIO_ACCESS_KEY", "MINIO_SECRET_KEY", "MINIO_SECURE", "ROCKETMQ_NAME_SERVERS"} {
		if value, ok := os.LookupEnv("BILIBILI_USER_TEST_" + key); ok {
			t.Setenv("BILIBILI_"+key, value)
		}
	}
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(cfg.MySQL.Database, "_test") {
		t.Fatal("评论测试要求使用独立的 MySQL 测试数据库")
	}
	nonce := strings.ToLower(rand.Text())[:16]
	cfg.MinIO.Bucket = "bilibili-comment-test-" + nonce
	cfg.FFmpeg.WorkDir = filepath.Join(t.TempDir(), "transcode")
	cfg.App.TrustedProxies = []string{"127.0.0.1/32"}
	app, err := New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	cleanAvatarTestBucket(t, cfg.MinIO)
	c := userIntegration{client: &http.Client{Timeout: 10 * time.Second}, ip: "2001:db8:ca::8"}
	ids, err := snowflake.New(1023)
	if err != nil {
		t.Fatal(err)
	}
	videoID, otherID, pendingID := ids.Next(), ids.Next(), ids.Next()
	bvid, other, pending := "BV"+nonce, "BV"+nonce+"O", "BV"+nonce+"P"
	var users []string
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, id := range []int64{videoID, otherID, pendingID} {
			var comments []int64
			if err := app.db.SelectContext(ctx, &comments, "SELECT id FROM comment WHERE video_id = ?", id); err != nil {
				t.Error(err)
			}
			for _, id := range comments {
				if _, err := app.db.ExecContext(ctx, "DELETE FROM comment_reaction WHERE comment_id = ?", id); err != nil {
					t.Error(err)
				}
			}
			for _, table := range []string{"comment", "comment_stat_outbox", "video_stat_event", "video_stat"} {
				if _, err := app.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE video_id = ?", id); err != nil {
					t.Error(err)
				}
			}
			if _, err := app.db.ExecContext(ctx, "DELETE FROM video WHERE id = ?", id); err != nil {
				t.Error(err)
			}
		}
		keys := []string{"rate:auth:register:" + c.ip}
		for _, id := range users {
			cleanTestCheckin(t, ctx, app, id)
			if _, err := app.db.ExecContext(ctx, "DELETE FROM user WHERE id = ?", id); err != nil {
				t.Error(err)
			}
			keys = append(keys, "user:refresh:"+id, "rate:user:comment:"+id)
		}
		for _, code := range []string{bvid, other, pending} {
			key := "video:detail:{" + code + "}"
			keys = append(keys, key)
		}
		if err := app.redis.Del(ctx, keys...).Err(); err != nil {
			t.Error(err)
		}
	})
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
	register := func(name string) string {
		t.Helper()
		var result struct {
			userTokens
			User integrationProfile
		}
		c.call(t, http.MethodPost, authURL+"/register", "", map[string]string{"username": name + "_" + nonce, "password": "1", "nickname": name}, 0, &result)
		users = append(users, result.User.ID)
		return result.Access
	}
	up, a, b, c3 := register("up"), register("jia"), register("yi"), register("bing")
	for _, item := range []struct {
		id     int64
		code   string
		status int
	}{{videoID, bvid, 3}, {otherID, other, 3}, {pendingID, pending, 1}} {
		if _, err := app.db.ExecContext(ctx, "INSERT INTO video (id,bv_id,author_id,category_id,title,status,published_at) VALUES (?,?,?,1,?,?,CURRENT_TIMESTAMP)",
			item.id, item.code, users[0], "测试评论", item.status); err != nil {
			t.Fatal(err)
		}
		if _, err := app.db.ExecContext(ctx, "INSERT INTO video_stat (video_id) VALUES (?)", item.id); err != nil {
			t.Fatal(err)
		}
	}
	path := videosURL + "/" + bvid + "/comments"
	post := func(access, content string, parent int64) comment.Item {
		t.Helper()
		var item comment.Item
		c.call(t, http.MethodPost, path, access, map[string]string{"content": content, "parent_id": formatCommentID(parent)}, 0, &item)
		return item
	}
	endpoint := func(id int64) string { return "/api/v1/comments/" + formatCommentID(id) }
	c.call(t, http.MethodGet, videosURL+"/"+pending+"/comments", "", nil, 20005, nil)
	c.call(t, http.MethodPost, path, "", map[string]string{"content": "未登录"}, 10002, nil)
	var initial commentPage
	c.call(t, http.MethodGet, path, "", nil, 0, &initial)
	if initial.Items == nil || initial.Total != 0 || initial.TotalAll != 0 || initial.PageSize != 20 {
		t.Fatalf("初始评论列表不符: %+v", initial)
	}
	waitInteractionStat(t, c, app, bvid, "comment_count", 0)
	root := post(a, "  第一条根评论  ", 0)
	latest := post(up, "UP 主的根评论", 0)
	if root.RootID != 0 || root.ParentID != 0 || root.Content != "第一条根评论" || root.ReplyToUser != nil ||
		root.Author.IsUP || !latest.Author.IsUP || root.VideoID != videoID || root.CreatedAt.IsZero() {
		t.Fatalf("根评论字段不符: %+v，%+v", root, latest)
	}
	first := post(b, "回复根评论", root.ID)
	deep := post(a, "回复子评论", first.ID)
	third := post(c3, "第三条回复", root.ID)
	fourth := post(c3, "第四条回复", root.ID)
	if first.RootID != root.ID || first.ParentID != root.ID || first.ReplyToUser != nil ||
		deep.RootID != root.ID || deep.ParentID != first.ID || deep.ReplyToUser == nil || formatCommentID(deep.ReplyToUser.ID) != users[2] ||
		deep.ReplyToUser.Nickname != "yi" || deep.RepliesPreview != nil {
		t.Fatalf("楼中楼归属或回复对象不符: %+v，%+v", first, deep)
	}
	c.call(t, http.MethodPost, videosURL+"/"+other+"/comments", a, map[string]string{"content": "错误的归属", "parent_id": formatCommentID(root.ID)}, 30001, nil)
	c.call(t, http.MethodPost, path, a, map[string]string{"content": "第四次请求"}, 10005, nil)
	c.call(t, http.MethodPost, videosURL+"/"+pending+"/comments", b, map[string]string{"content": "未发布视频"}, 20005, nil)
	c.call(t, http.MethodPost, path, b, map[string]string{"content": "  \t "}, 10001, nil)

	var list commentPage
	c.call(t, http.MethodGet, path+"?sort=hot", "", nil, 0, &list)
	if list.Total != 2 || list.TotalAll != 6 || len(list.Items) != 2 || list.Items[0].ID != root.ID ||
		list.Items[0].ReplyCount != 4 || list.Items[0].RepliesPreview == nil || list.Items[1].RepliesPreview == nil ||
		len(*list.Items[1].RepliesPreview) != 0 {
		t.Fatalf("热门评论列表不符: %+v", list)
	}
	preview := *list.Items[0].RepliesPreview
	if len(preview) != 3 || preview[0].ID != first.ID || preview[1].ID != deep.ID || preview[2].ID != third.ID {
		t.Fatalf("前 3 条回复不符: %+v", preview)
	}
	c.call(t, http.MethodGet, path+"?sort=latest&page_size=1", "", nil, 0, &list)
	if len(list.Items) != 1 || list.Items[0].ID != latest.ID || list.Total != 2 {
		t.Fatalf("按时间排序分页不符: %+v", list)
	}
	c.call(t, http.MethodGet, endpoint(root.ID)+"/replies?page_size=2&page=2", "", nil, 0, &list)
	if list.Total != 4 || len(list.Items) != 2 || list.Items[0].ID != third.ID || list.Items[1].ID != fourth.ID {
		t.Fatalf("子回复分页不符: %+v", list)
	}
	c.call(t, http.MethodGet, endpoint(first.ID)+"/replies", "", nil, 30001, nil)
	waitInteractionStat(t, c, app, bvid, "comment_count", 6)

	reactionPath := endpoint(root.ID) + "/reaction"
	checkConcurrentCodes(t, func(_ int) (userEnvelope, error) {
		return c.request(ctx, http.MethodPost, reactionPath, b, map[string]int{"type": 1})
	}, 0, 0)
	type reaction struct {
		Kind    int  `json:"my_reaction"`
		Likes   int  `json:"like_count"`
		UPLiked bool `json:"is_up_liked"`
	}
	var state reaction
	c.call(t, http.MethodPost, reactionPath, b, map[string]int{"type": 1}, 0, &state)
	if state.Kind != 1 || state.Likes != 1 || state.UPLiked {
		t.Fatalf("并发点赞重复计数: %+v", state)
	}
	c.call(t, http.MethodGet, path, b, nil, 0, &list)
	if list.Items[0].MyReaction != 1 {
		t.Fatalf("未合并当前用户表态: %+v", list.Items[0])
	}
	c.call(t, http.MethodGet, path, "", nil, 0, &list)
	if list.Items[0].MyReaction != 0 {
		t.Fatal("游客看到其他用户的表态")
	}
	c.call(t, http.MethodPost, reactionPath, up, map[string]int{"type": 1}, 0, &state)
	if state.Likes != 2 || !state.UPLiked {
		t.Fatalf("UP 主点赞状态不符: %+v", state)
	}
	c.call(t, http.MethodPost, reactionPath, b, map[string]int{"type": 2}, 0, &state)
	if state.Kind != 2 || state.Likes != 1 || !state.UPLiked {
		t.Fatalf("点赞改点踩状态不符: %+v", state)
	}
	c.call(t, http.MethodPost, reactionPath, up, map[string]int{"type": 2}, 0, &state)
	if state.Likes != 0 || state.UPLiked {
		t.Fatalf("UP 主改点踩状态不符: %+v", state)
	}
	c.call(t, http.MethodPost, reactionPath, b, map[string]int{"type": 0}, 0, &state)
	if state.Kind != 0 || state.Likes != 0 {
		t.Fatalf("取消表态状态不符: %+v", state)
	}

	c.call(t, http.MethodPost, endpoint(root.ID)+"/pin", b, nil, 10003, nil)
	c.call(t, http.MethodPost, endpoint(first.ID)+"/pin", up, nil, 10001, nil)
	checkConcurrentCodes(t, func(i int) (userEnvelope, error) {
		id := []int64{root.ID, latest.ID}[i]
		return c.request(ctx, http.MethodPost, endpoint(id)+"/pin", up, nil)
	}, 0, 0)
	var pinned int64
	if err := app.db.GetContext(ctx, &pinned, "SELECT COUNT(*) FROM comment WHERE video_id = ? AND is_pinned = 1 AND status = 1", videoID); err != nil {
		t.Fatal(err)
	}
	if pinned != 1 {
		t.Fatalf("并发置顶后有 %d 条置顶", pinned)
	}
	c.call(t, http.MethodPost, endpoint(latest.ID)+"/pin", up, nil, 0, nil)
	c.call(t, http.MethodGet, path+"?sort=hot", "", nil, 0, &list)
	if len(list.Items) != 2 || list.Items[0].ID != latest.ID || !list.Items[0].IsPinned || list.Items[1].IsPinned {
		t.Fatalf("置顶优先级不符: %+v", list)
	}
	c.call(t, http.MethodDelete, endpoint(latest.ID)+"/pin", up, nil, 0, nil)

	c.call(t, http.MethodDelete, endpoint(first.ID), c3, nil, 10003, nil)
	var deleted struct {
		Count int64 `json:"deleted_count"`
	}
	c.call(t, http.MethodDelete, endpoint(third.ID), up, nil, 0, &deleted)
	if deleted.Count != 1 {
		t.Fatalf("删除子回复返回 %+v", deleted)
	}
	c.call(t, http.MethodGet, path, "", nil, 0, &list)
	if list.Items[0].ID != root.ID || list.Items[0].ReplyCount != 3 || list.TotalAll != 5 {
		t.Fatalf("删除子回复后计数不符: %+v", list)
	}
	c.call(t, http.MethodPost, endpoint(root.ID)+"/pin", up, nil, 0, nil)
	c.call(t, http.MethodDelete, endpoint(root.ID), a, nil, 0, &deleted)
	if deleted.Count != 4 {
		t.Fatalf("级联删除有效回复返回 %+v", deleted)
	}
	if err := app.db.GetContext(ctx, &pinned, "SELECT COUNT(*) FROM comment WHERE video_id = ? AND status = 2 AND is_pinned = 1", videoID); err != nil {
		t.Fatal(err)
	}
	if pinned != 0 {
		t.Fatal("逻辑删除后的评论仍有置顶标记")
	}
	c.call(t, http.MethodGet, endpoint(root.ID)+"/replies", "", nil, 30001, nil)
	c.call(t, http.MethodPost, endpoint(fourth.ID)+"/reaction", up, map[string]int{"type": 1}, 30001, nil)
	c.call(t, http.MethodDelete, endpoint(root.ID), up, nil, 30001, nil)
	c.call(t, http.MethodGet, path, "", nil, 0, &list)
	if list.Total != 1 || list.TotalAll != 1 || list.Items[0].ID != latest.ID {
		t.Fatalf("级联删除后的评论列表不符: %+v", list)
	}
	waitInteractionStat(t, c, app, bvid, "comment_count", 1)
	if _, err := app.db.ExecContext(ctx, "UPDATE video SET status = 5 WHERE id = ?", videoID); err != nil {
		t.Fatal(err)
	}
	c.call(t, http.MethodGet, endpoint(latest.ID)+"/replies", "", nil, 20005, nil)
	c.call(t, http.MethodPost, endpoint(latest.ID)+"/reaction", up, map[string]int{"type": 1}, 20005, nil)
}

func formatCommentID(id int64) string { return strconv.FormatInt(id, 10) }
