package bootstrap

import (
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/modules/recommend"
	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/snowflake"
)

const (
	rankingsURL  = "/api/v1/rankings"
	recommendURL = "/api/v1/recommendations/feed"
	bannersURL   = "/api/v1/home/banners"
)

type recommendAccount struct {
	userTokens
	User integrationProfile
}

type recommendTestVideo struct {
	id, partID, author int64
	bvid               string
	category           int
}

type recommendFixture struct {
	app     *App
	client  userIntegration
	ids     *snowflake.Generator
	users   []recommendAccount
	videos  []recommendTestVideo
	banners []int64
	tags    []int64
}

type recommendRankingPage struct {
	Items []struct {
		Rank     int
		HotScore float64 `json:"hot_score"`
		Video    video.Summary
	}
	CategoryID int       `json:"category_id"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type recommendPage struct {
	Items    []video.Summary
	PageSize int `json:"page_size"`
}

func TestRecommendIntegration(t *testing.T) {
	if os.Getenv("BILIBILI_RECOMMEND_INTEGRATION") != "1" {
		t.Skip("设置 BILIBILI_RECOMMEND_INTEGRATION=1 以使用真实容器")
	}
	for _, key := range []string{"MYSQL_ADDR", "MYSQL_USER", "MYSQL_PASSWORD", "MYSQL_DATABASE",
		"REDIS_ADDR", "REDIS_USERNAME", "REDIS_PASSWORD", "REDIS_DB", "MINIO_ENDPOINT", "MINIO_ACCESS_KEY",
		"MINIO_SECRET_KEY", "MINIO_SECURE", "ROCKETMQ_NAME_SERVERS"} {
		if value, ok := os.LookupEnv("BILIBILI_USER_TEST_" + key); ok {
			t.Setenv("BILIBILI_"+key, value)
		}
	}
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(cfg.MySQL.Database, "_test") {
		t.Fatal("推荐集成测试需要独立的 MySQL 测试数据库")
	}
	nonce := strings.ToLower(rand.Text())[:16]
	cfg.MinIO.Bucket = "bilibili-recommend-test-" + nonce
	cfg.Recommend.HotRefreshInterval = time.Hour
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
	ids, err := snowflake.New(1001)
	if err != nil {
		t.Fatal(err)
	}
	f := &recommendFixture{app: app, ids: ids, client: userIntegration{
		client: &http.Client{Timeout: 10 * time.Second}, ip: "2001:db8:ac1::1",
	}}
	t.Cleanup(func() { f.clean(t) })
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- app.serveAPIAndWorker(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	f.client.url = "http://" + listener.Addr().String()
	f.client.call(t, http.MethodGet, "/healthz", "", nil, 0, nil)
	for _, name := range []string{"owner", "other", "viewer"} {
		var u recommendAccount
		f.client.call(t, http.MethodPost, authURL+"/register", "", map[string]string{
			"username": "rec_" + name + "_" + nonce, "password": "1",
		}, 0, &u)
		f.users = append(f.users, u)
	}
	f.seed(t, nonce)
	t.Run("热度公式与排行缓存", func(t *testing.T) { f.verifyRankings(t) })
	t.Run("行为采集和画像去重", func(t *testing.T) { f.verifyBehaviors(t) })
	t.Run("多路召回和相关视频", func(t *testing.T) { f.verifyRecall(t) })
	t.Run("轮播时间窗", func(t *testing.T) { f.verifyBanners(t) })
}

func (f *recommendFixture) seed(t *testing.T, nonce string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	author := func(index int) int64 {
		id, err := strconv.ParseInt(f.users[index].User.ID, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	addVideo := func(label string, owner, cat, status, plays int, published time.Time) {
		row := recommendTestVideo{f.ids.Next(), f.ids.Next(), author(owner), "BV" + nonce + label, cat}
		f.videos = append(f.videos, row)
		f.exec(t, "INSERT INTO video (id,bv_id,author_id,category_id,title,duration_sec,status,published_at) VALUES (?,?,?,?,?,20,?,?)",
			row.id, row.bvid, row.author, row.category, label, status, published)
		f.exec(t, "INSERT INTO video_part (id,video_id,part_index,title,duration_sec,raw_object_key,transcode_status) VALUES (?,?,1,'测试分集',20,'raw/recommend-test.mp4',2)",
			row.partID, row.id)
		f.exec(t, "INSERT INTO video_stat (video_id,play_count) VALUES (?,?)", row.id, plays)
	}
	addVideo("Target", 0, 1, 3, 10, now.Add(time.Hour))
	addVideo("Tags", 1, 2, 3, 0, now.Add(-48*time.Hour))
	addVideo("Category", 1, 1, 3, 0, now.Add(-24*time.Hour))
	addVideo("Overlap", 2, 1, 3, 0, now.Add(-24*time.Hour))
	addVideo("Author", 0, 2, 3, 1, now.Add(-12*time.Hour))
	addVideo("Draft", 0, 1, 0, 0, now)
	// 超过热门和最新列表的大小，确保标签和分区候选只能通过各自的来源进入。
	for i := range 150 {
		addVideo("Recent"+strconv.Itoa(i), 2, 3, 3, 1, now)
	}
	f.exec(t, `UPDATE video_stat SET danmaku_count=2, like_count=3, coin_count=4, favorite_count=5, share_count=6, comment_count=7
		WHERE video_id = ?`, f.videos[0].id)
	for i := range 2 {
		id := f.ids.Next()
		f.tags = append(f.tags, id)
		f.exec(t, "INSERT INTO tag (id,name) VALUES (?,?)", id, fmt.Sprintf("%s-%d", nonce, i))
	}
	for _, index := range []int{0, 1, 3} {
		f.exec(t, "INSERT INTO video_tag (id,video_id,tag_id) VALUES (?,?,?)", f.ids.Next(), f.videos[index].id, f.tags[0])
		if index != 3 {
			f.exec(t, "INSERT INTO video_tag (id,video_id,tag_id) VALUES (?,?,?)", f.ids.Next(), f.videos[index].id, f.tags[1])
		}
	}
}

func (f *recommendFixture) verifyRankings(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	if err := f.app.Modules.Recommend.RefreshHotScores(ctx); err != nil {
		t.Fatal(err)
	}
	a, d, older := f.videos[0], f.videos[3], f.videos[4]
	for _, test := range []struct {
		id   int64
		want float64
	}{{a.id, 120 / math.Pow(2, 1.5)}, {older.id, 1 / math.Pow(14, 1.5)}} {
		var actual float64
		if err := f.app.db.GetContext(ctx, &actual, "SELECT hot_score FROM video_stat WHERE video_id = ?", test.id); err != nil {
			t.Fatal(err)
		}
		if math.Abs(actual-test.want) > 0.0001 {
			t.Fatalf("视频 %d 热度为 %g，期望 %g", test.id, actual, test.want)
		}
	}
	f.exec(t, "UPDATE video_stat SET hot_score = 300 WHERE video_id = ?", d.id)
	for _, scope := range []struct {
		id      int
		key     string
		wantLen int
	}{{0, "recommend:rank:all", 100}, {1, "recommend:rank:cat:{1}", 3}, {3, "recommend:rank:cat:{3}", 50}} {
		path := fmt.Sprintf("%s?category_id=%d&limit=100", rankingsURL, scope.id)
		before, err := f.app.redis.Get(ctx, scope.key).Result()
		if err != nil {
			t.Fatal(err)
		}
		responseKey := fmt.Sprintf("recommend:rankings:{%d}", scope.id)
		var first recommendRankingPage
		f.client.call(t, http.MethodGet, strings.Replace(path, "limit=100", "limit=1", 1), "", nil, 0, &first)
		if len(first.Items) != 1 {
			t.Fatalf("limit=1 返回 %d 条", len(first.Items))
		}
		top := first.Items[0].Video
		f.exec(t, "UPDATE video SET title = ? WHERE id = ?", "榜单缓存测试标题", top.ID)
		var page recommendRankingPage
		f.client.call(t, http.MethodGet, path, "", nil, 0, &page)
		f.exec(t, "UPDATE video SET title = ? WHERE id = ?", top.Title, top.ID)
		if page.CategoryID != scope.id || len(page.Items) != scope.wantLen || page.UpdatedAt.IsZero() {
			t.Fatalf("榜单字段不符，分区 %d，条目 %d，时间 %s", page.CategoryID, len(page.Items), page.UpdatedAt)
		}
		if page.Items[0].Video.Title != top.Title || !page.UpdatedAt.Equal(first.UpdatedAt) {
			t.Fatalf("完整榜单缓存返回标题 %q、时间 %s", page.Items[0].Video.Title, page.UpdatedAt)
		}
		if ttl, err := f.app.redis.TTL(ctx, responseKey).Result(); err != nil || ttl <= 0 || ttl > 30*time.Second {
			t.Fatalf("完整榜单缓存有效期 %s，错误 %v", ttl, err)
		}
		for i, item := range page.Items {
			if item.Rank != i+1 || item.Video.Author == nil || (scope.id > 0 && int(item.Video.Category.ID) != scope.id) {
				t.Fatalf("榜单卡片字段不符 %+v", item)
			}
		}
		if scope.id == 3 {
			continue
		}
		if page.Items[0].Video.ID != a.id || math.Abs(page.Items[0].HotScore-120/math.Pow(2, 1.5)) > 0.0001 {
			t.Fatalf("命中缓存后榜首不符 %+v", page.Items[0])
		}
		if after, err := f.app.redis.Get(ctx, scope.key).Result(); err != nil || after != before {
			t.Fatalf("榜单命中缓存时内容变化 %v", err)
		}
		if err := f.app.redis.Del(ctx, scope.key, responseKey).Err(); err != nil {
			t.Fatal(err)
		}
		f.client.call(t, http.MethodGet, path, "", nil, 0, &page)
		if page.Items[0].Video.ID != d.id || page.Items[0].HotScore != 300 {
			t.Fatalf("排行榜回库排序不符 %+v", page.Items[0])
		}
		if ttl, err := f.app.redis.TTL(ctx, scope.key).Result(); err != nil || ttl < 9*time.Minute || ttl > 10*time.Minute {
			t.Fatalf("回填榜单有效期 %s，错误 %v", ttl, err)
		}
	}
	if err := f.app.Modules.Recommend.RefreshHotScores(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := f.app.redis.Exists(ctx, "recommend:rankings:{0}", "recommend:rankings:{1}").Result(); err != nil || n != 0 {
		t.Fatalf("刷新热度后仍有 %d 个旧榜单响应，错误 %v", n, err)
	}
	for _, key := range []string{"recommend:rankings:{0}", "recommend:rank:all"} {
		if err := f.app.redis.Set(ctx, key, "{", time.Second).Err(); err != nil {
			t.Fatal(err)
		}
	}
	var fresh recommendRankingPage
	f.client.call(t, http.MethodGet, rankingsURL+"?limit=1", "", nil, 0, &fresh)
	if len(fresh.Items) != 1 || fresh.Items[0].Video.ID != a.id {
		t.Fatalf("榜单缓存损坏时回源结果为 %+v", fresh)
	}
	var empty recommendRankingPage
	f.client.call(t, http.MethodGet, rankingsURL+"?category_id=15", "", nil, 0, &empty)
	if empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("空榜单返回 %+v", empty)
	}
	f.client.call(t, http.MethodGet, rankingsURL+"?category_id=999999", "", nil, 20006, nil)
	f.client.call(t, http.MethodGet, rankingsURL+"?limit=101", "", nil, 10001, nil)
}

func (f *recommendFixture) verifyBehaviors(t *testing.T) {
	t.Helper()
	c, a, viewer := f.client, f.videos[0], f.users[2]
	path := videosURL + "/" + a.bvid
	for _, suffix := range []string{"/play", "/share"} {
		c.call(t, http.MethodPost, path+suffix, "", nil, 0, nil)
	}
	var folders []struct{ ID string }
	c.call(t, http.MethodGet, "/api/v1/favorite-folders", viewer.Access, nil, 0, &folders)
	if len(folders) != 1 {
		t.Fatalf("默认收藏夹为 %+v", folders)
	}
	for range 2 {
		for _, suffix := range []string{"/play", "/like", "/share"} {
			c.call(t, http.MethodPost, path+suffix, viewer.Access, nil, 0, nil)
		}
		c.call(t, http.MethodPost, path+"/coin", viewer.Access, map[string]any{"count": 1, "request_id": "recommend-once"}, 0, nil)
		c.call(t, http.MethodPut, path+"/favorites", viewer.Access, map[string]any{"folder_ids": []string{folders[0].ID}}, 0, nil)
	}
	tag := strconv.FormatInt(f.tags[0], 10)
	f.waitProfile(t, "tag", viewer.User.ID, tag, 17)
	var row []struct {
		Kind   uint8 `db:"behavior_type"`
		Weight int
	}
	if err := f.app.db.SelectContext(t.Context(), &row, "SELECT behavior_type,weight FROM user_video_behavior WHERE user_id = ? AND video_id = ? ORDER BY behavior_type",
		viewer.User.ID, a.id); err != nil {
		t.Fatal(err)
	}
	if len(row) != 5 {
		t.Fatalf("有效行为数为 %d，期望 5", len(row))
	}
	for index, event := range row {
		if event.Kind != uint8(index+1) || event.Weight != mq.BehaviorWeight(event.Kind) {
			t.Fatalf("行为权重不符 %+v", row)
		}
	}
	var replayID int64
	if err := f.app.db.GetContext(t.Context(), &replayID, "SELECT id FROM user_video_behavior WHERE user_id = ? AND video_id = ? AND behavior_type = 2",
		viewer.User.ID, a.id); err != nil {
		t.Fatal(err)
	}
	userID, err := strconv.ParseInt(viewer.User.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	replay := mq.UserBehaviorEvent{ID: replayID, UserID: userID, VideoID: a.id, BehaviorType: mq.BehaviorLike, Weight: 3, CreatedAt: time.Now().UTC()}
	marker := mq.UserBehaviorEvent{ID: f.ids.Next(), UserID: userID, VideoID: a.id, BehaviorType: mq.BehaviorPlay, Weight: 1, CreatedAt: time.Now().UTC()}
	if err := f.app.producer.PublishBatchJSON(t.Context(), mq.UserBehaviorTopic, []any{replay, replay, marker}); err != nil {
		t.Fatal(err)
	}
	f.waitProfile(t, "tag", viewer.User.ID, tag, 18)
	f.waitProfile(t, "tag", viewer.User.ID, strconv.FormatInt(f.tags[1], 10), 18)
	f.waitProfile(t, "cat", viewer.User.ID, "1", 18)
	f.expectCount(t, 6, "SELECT COUNT(*) FROM user_video_behavior WHERE video_id = ? AND user_id = ?", a.id, userID)
	f.expectCount(t, 0, "SELECT COUNT(*) FROM user_video_behavior WHERE video_id = ? AND user_id = 0", a.id)
	// 等播放缓冲和其他互动统计完成消费，再允许清理视频测试记录。
	waitInteraction(t, func() bool {
		var stat struct {
			Play     int `db:"play_count"`
			Share    int `db:"share_count"`
			Like     int `db:"like_count"`
			Coin     int `db:"coin_count"`
			Favorite int `db:"favorite_count"`
		}
		if err := f.app.db.GetContext(t.Context(), &stat, `SELECT play_count,share_count,like_count,coin_count,favorite_count
			FROM video_stat WHERE video_id = ?`, a.id); err != nil {
			t.Fatal(err)
		}
		return stat.Play == 12 && stat.Share == 8 && stat.Like == 4 && stat.Coin == 5 && stat.Favorite == 6
	})
	if ttl, err := f.app.redis.TTL(t.Context(), "recommend:profile:cat:{"+viewer.User.ID+"}").Result(); err != nil || ttl < 29*24*time.Hour {
		t.Fatalf("画像有效期 %s，错误 %v", ttl, err)
	}
}

func (f *recommendFixture) verifyRecall(t *testing.T) {
	t.Helper()
	c, viewer := f.client, f.users[2]
	a, tagOnly, catOnly, overlap, sameAuthor, draft := f.videos[0], f.videos[1], f.videos[2], f.videos[3], f.videos[4], f.videos[5]
	path := recommendURL + "?page_size=4&exclude_ids=" + strconv.FormatInt(a.id, 10) + "," + strconv.FormatInt(a.id, 10)
	var feed recommendPage
	c.call(t, http.MethodGet, path, "", nil, 0, &feed)
	assertRecommendIDs(t, feed.Items, nil, []int64{a.id, tagOnly.id, catOnly.id, draft.id})
	manyExcluded := []int64{a.id}
	tokens := []string{strconv.FormatInt(a.id, 10)}
	for _, row := range f.videos[len(f.videos)-99:] {
		manyExcluded = append(manyExcluded, row.id)
		tokens = append(tokens, strconv.FormatInt(row.id, 10))
	}
	c.call(t, http.MethodGet, recommendURL+"?page_size=30&exclude_ids="+strings.Join(tokens, ","), "", nil, 0, &feed)
	if len(feed.Items) != 30 {
		t.Fatalf("排除最近 100 条后得到 %d 条推荐", len(feed.Items))
	}
	assertRecommendIDs(t, feed.Items, nil, manyExcluded)
	c.call(t, http.MethodGet, path, viewer.Access, nil, 0, &feed)
	if feed.PageSize != 4 || len(feed.Items) != 4 {
		t.Fatalf("推荐分页字段不符 %+v", feed)
	}
	assertRecommendIDs(t, feed.Items, []int64{overlap.id, tagOnly.id, catOnly.id}, []int64{a.id, draft.id})
	authorCounts := make(map[int64]int)
	for _, item := range feed.Items {
		authorCounts[item.Author.ID]++
		if authorCounts[item.Author.ID] > 2 {
			t.Fatalf("作者 %d 在推荐页超过两条", item.Author.ID)
		}
	}
	var related recommendPage
	relatedPath := videosURL + "/" + a.bvid + "/related?limit=8"
	c.call(t, http.MethodGet, relatedPath, viewer.Access, nil, 0, &related)
	assertRecommendIDs(t, related.Items, []int64{tagOnly.id, overlap.id, catOnly.id, sameAuthor.id}, []int64{a.id, draft.id})

	f.exec(t, "INSERT INTO watch_history (id,user_id,video_id,part_id,watched_at) VALUES (?,?,?,?,NOW())",
		f.ids.Next(), viewer.User.ID, overlap.id, overlap.partID)
	c.call(t, http.MethodGet, path, viewer.Access, nil, 0, &feed)
	assertRecommendIDs(t, feed.Items, []int64{tagOnly.id, catOnly.id}, []int64{a.id, overlap.id})

	var disliked struct{ Disliked bool }
	dislikePath := videosURL + "/" + tagOnly.bvid + "/dislike"
	c.call(t, http.MethodPost, dislikePath, "", nil, 10002, nil)
	c.call(t, http.MethodPost, dislikePath, viewer.Access, nil, 0, &disliked)
	key := "recommend:dislike:{" + viewer.User.ID + "}"
	member, err := f.app.redis.SIsMember(t.Context(), key, tagOnly.id).Result()
	if err != nil || !member || !disliked.Disliked {
		t.Fatalf("即时屏蔽状态为 %t、%t，错误 %v", member, disliked.Disliked, err)
	}
	ttl, err := f.app.redis.TTL(t.Context(), key).Result()
	if err != nil || ttl < 6*24*time.Hour || ttl > 7*24*time.Hour {
		t.Fatalf("屏蔽有效期 %s，错误 %v", ttl, err)
	}
	c.call(t, http.MethodGet, path, viewer.Access, nil, 0, &feed)
	assertRecommendIDs(t, feed.Items, nil, []int64{a.id, overlap.id, tagOnly.id})
	c.call(t, http.MethodGet, relatedPath, viewer.Access, nil, 0, &related)
	assertRecommendIDs(t, related.Items, []int64{overlap.id, catOnly.id, sameAuthor.id}, []int64{tagOnly.id})
	f.waitProfile(t, "cat", viewer.User.ID, "2", -5)
	f.waitProfile(t, "tag", viewer.User.ID, strconv.FormatInt(f.tags[0], 10), 13)
	f.expectCount(t, 1, "SELECT COUNT(*) FROM user_video_behavior WHERE video_id = ? AND user_id = ? AND behavior_type = 6 AND weight = -5", tagOnly.id, viewer.User.ID)

	for _, v := range f.videos {
		f.exec(t, "INSERT IGNORE INTO watch_history (id,user_id,video_id,part_id,watched_at) VALUES (?,?,?,?,NOW())",
			f.ids.Next(), viewer.User.ID, v.id, v.partID)
	}
	c.call(t, http.MethodGet, path, viewer.Access, nil, 0, &feed)
	if len(feed.Items) != 4 {
		t.Fatalf("近期全部看过时未补齐推荐 %+v", feed)
	}
	assertRecommendIDs(t, feed.Items, nil, []int64{a.id, tagOnly.id, draft.id})
	for _, bad := range []string{"page_size=31", "exclude_ids=0", "exclude_ids=1,abc", "exclude_ids=" + strings.Repeat("1,", 100) + "1"} {
		c.call(t, http.MethodGet, recommendURL+"?"+bad, viewer.Access, nil, 10001, nil)
	}
	c.call(t, http.MethodGet, videosURL+"/"+draft.bvid+"/related", "", nil, 20005, nil)
	c.call(t, http.MethodPost, videosURL+"/"+draft.bvid+"/dislike", viewer.Access, nil, 20005, nil)
	c.call(t, http.MethodGet, videosURL+"/"+a.bvid+"/related?limit=21", "", nil, 10001, nil)
}

func (f *recommendFixture) verifyBanners(t *testing.T) {
	t.Helper()
	var list []recommend.Banner
	f.client.call(t, http.MethodGet, bannersURL, "", nil, 0, &list)
	if list == nil || len(list) != 0 {
		t.Fatalf("无轮播时返回 %+v", list)
	}
	now := time.Now().UTC()
	for _, scenario := range []struct {
		sort, status int
		starts, ends any
	}{
		{2, 1, nil, nil},
		{1, 1, now.Add(-time.Hour), now.Add(time.Hour)},
		{1, 1, nil, nil},
		{0, 1, now.Add(time.Hour), nil},
		{0, 1, nil, now.Add(-time.Hour)},
		{0, 0, nil, nil},
	} {
		id := f.ids.Next()
		f.banners = append(f.banners, id)
		f.exec(t, "INSERT INTO home_banner (id,title,image_url,link_url,sort_order,status,starts_at,ends_at) VALUES (?,'轮播测试','/banner.png','/rankings',?,?,?,?)",
			id, scenario.sort, scenario.status, scenario.starts, scenario.ends)
	}
	f.client.call(t, http.MethodGet, bannersURL, "", nil, 0, &list)
	ids := make([]int64, 0, len(list))
	for _, row := range list {
		ids = append(ids, row.ID)
		if row.Title != "轮播测试" || row.ImageURL != "/banner.png" || row.LinkURL != "/rankings" {
			t.Fatalf("轮播字段不符 %+v", row)
		}
	}
	if want := []int64{f.banners[1], f.banners[2], f.banners[0]}; !slices.Equal(ids, want) {
		t.Fatalf("轮播顺序为 %v，期望 %v", ids, want)
	}
}

func assertRecommendIDs(t *testing.T, items []video.Summary, prefix, excluded []int64) {
	t.Helper()
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		if slices.Contains(excluded, item.ID) || slices.Contains(ids, item.ID) || item.Status != 3 {
			t.Fatalf("包含重复、未发布或已排除的视频 %+v", item)
		}
		ids = append(ids, item.ID)
	}
	if len(ids) < len(prefix) || !slices.Equal(ids[:len(prefix)], prefix) {
		t.Fatalf("视频顺序为 %v，期望前缀 %v", ids, prefix)
	}
}

func (f *recommendFixture) waitProfile(t *testing.T, kind, userID, member string, expected float64) {
	t.Helper()
	waitInteraction(t, func() bool {
		value, err := f.app.redis.ZScore(t.Context(), "recommend:profile:"+kind+":{"+userID+"}", member).Result()
		return err == nil && value == expected
	})
}

func (f *recommendFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.app.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *recommendFixture) expectCount(t *testing.T, want int, query string, args ...any) {
	t.Helper()
	var got int
	if err := f.app.db.GetContext(t.Context(), &got, query, args...); err != nil || got != want {
		t.Fatalf("查询 %q 得到 %d，期望 %d，错误 %v", query, got, want, err)
	}
}

func (f *recommendFixture) clean(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := f.app.db.ExecContext(ctx, query, args...); err != nil {
			t.Error(err)
		}
	}
	deleteIDs := func(table, field string, ids []int64) {
		t.Helper()
		if len(ids) == 0 {
			return
		}
		query, args, err := sqlx.In("DELETE FROM "+table+" WHERE "+field+" IN (?)", ids)
		if err != nil {
			t.Error(err)
			return
		}
		exec(query, args...)
	}
	ids := make([]int64, 0, len(f.videos))
	fields := make([]string, 0, len(f.videos))
	keys := []string{"rate:auth:register:" + f.client.ip, "recommend:rank:all", "recommend:rankings:{0}"}
	for _, row := range f.videos {
		ids = append(ids, row.id)
		field := strconv.FormatInt(row.id, 10)
		fields = append(fields, field)
		keys = append(keys, "video:detail:{"+row.bvid+"}", "interaction:{play}:seen:"+field+":ip:"+f.client.ip, "interaction:share:"+field+":ip:"+f.client.ip)
	}
	for i := 1; i <= 15; i++ {
		keys = append(keys, fmt.Sprintf("recommend:rank:cat:{%d}", i), fmt.Sprintf("recommend:rankings:{%d}", i))
	}
	for _, table := range []string{"user_video_behavior", "video_stat_event", "interaction_stat_outbox", "watch_history",
		"video_interaction", "coin_ledger", "favorite_item", "video_tag", "video_part", "video_stat"} {
		deleteIDs(table, "video_id", ids)
	}
	deleteIDs("video", "id", ids)
	deleteIDs("tag", "id", f.tags)
	deleteIDs("home_banner", "id", f.banners)
	for _, user := range f.users {
		id := user.User.ID
		exec("DELETE FROM favorite_folder WHERE user_id = ?", id)
		exec("DELETE FROM notification WHERE receiver_id = ? OR sender_id = ?", id, id)
		cleanTestCheckin(t, ctx, f.app, id)
		exec("DELETE FROM user WHERE id = ?", id)
		keys = append(keys, "recommend:profile:cat:{"+id+"}", "recommend:profile:tag:{"+id+"}", "recommend:dislike:{"+id+"}", "user:refresh:"+id, "social:unread:{"+id+"}")
		for _, field := range fields {
			keys = append(keys, "interaction:{play}:seen:"+field+":user:"+id, "interaction:share:"+field+":user:"+id)
		}
	}
	if err := f.app.redis.Del(ctx, keys...).Err(); err != nil {
		t.Error(err)
	}
}
