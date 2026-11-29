package bootstrap

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	miniogo "github.com/minio/minio-go/v7"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/pkg/snowflake"
)

const videosURL = "/api/v1/videos"

type integrationVideo struct {
	ID          string     `json:"id"`
	BVID        string     `json:"bv_id"`
	Title       string     `json:"title"`
	CoverURL    string     `json:"cover_url"`
	Status      int        `json:"status"`
	Duration    int        `json:"duration_sec"`
	PublishedAt *time.Time `json:"published_at"`
	ScheduledAt *time.Time `json:"scheduled_publish_at"`
	Tags        []string   `json:"tags"`
	Author      struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"author"`
	Parts []struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		Index     int    `json:"part_index"`
		Status    int    `json:"transcode_status"`
		HLSMaster string `json:"hls_master_url"`
		HLS1080   string `json:"hls_1080p_url"`
		HLS720    string `json:"hls_720p_url"`
		HLS480    string `json:"hls_480p_url"`
		HLS360    string `json:"hls_360p_url"`
	} `json:"parts"`
}

type integrationVideoPage struct {
	Items      []integrationVideo `json:"items"`
	Total      int64              `json:"total"`
	PageSize   int                `json:"page_size"`
	NextCursor string             `json:"next_cursor"`
	HasMore    bool               `json:"has_more"`
}

func TestVideoIntegration(t *testing.T) {
	if os.Getenv("BILIBILI_VIDEO_INTEGRATION") != "1" {
		t.Skip("设置 BILIBILI_VIDEO_INTEGRATION=1 以使用真实 FFmpeg 与容器")
	}
	for _, key := range []string{"MYSQL_ADDR", "MYSQL_USER", "MYSQL_PASSWORD", "MYSQL_DATABASE", "REDIS_ADDR", "REDIS_USERNAME",
		"REDIS_PASSWORD", "REDIS_DB", "MINIO_ENDPOINT", "MINIO_ACCESS_KEY", "MINIO_SECRET_KEY", "MINIO_SECURE", "ROCKETMQ_NAME_SERVERS", "FFMPEG_BINARY", "FFMPEG_PROBE_BINARY"} {
		if value, ok := os.LookupEnv("BILIBILI_USER_TEST_" + key); ok {
			t.Setenv("BILIBILI_"+key, value)
		}
	}
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(cfg.MySQL.Database, "_test") {
		t.Fatal("视频集成测试要求使用测试数据库")
	}
	nonce := strings.ToLower(rand.Text())
	cfg.App.TrustedProxies = []string{"127.0.0.1/32"}
	cfg.MinIO.Bucket = "bilibili-video-test-" + nonce
	cfg.MinIO.PublicEndpoint = testUploadProxy(t, cfg.MinIO)
	cfg.MinIO.PublicSecure = false
	cfg.FFmpeg.WorkDir = filepath.Join(t.TempDir(), "transcode")
	cfg.FFmpeg.TaskTimeout = 40 * time.Second
	probe, err := exec.LookPath(cfg.FFmpeg.ProbeBinary)
	if err != nil {
		t.Fatal(err)
	}
	cfg.FFmpeg.ProbeBinary = filepath.Join(t.TempDir(), "ffprobe")
	if err := os.Symlink(probe, cfg.FFmpeg.ProbeBinary); err != nil {
		t.Fatal(err)
	}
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
	var userID string
	var codes []string
	c := userIntegration{client: &http.Client{Timeout: 10 * time.Second}, ip: "2001:db8:face::4"}
	tagName := "tag-" + nonce
	t.Cleanup(func() {
		if userID == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cleanTestCheckin(t, ctx, app, userID)
		type cleanupVideo struct {
			ID   int64
			BVID string `db:"bv_id"`
		}
		var rows []cleanupVideo
		if err := app.db.SelectContext(ctx, &rows, "SELECT id, bv_id FROM video WHERE author_id = ?", userID); err != nil {
			t.Error(err)
		}
		for _, row := range rows {
			for _, table := range []string{"video_part", "video_stat", "video_tag"} {
				if _, err := app.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE video_id = ?", row.ID); err != nil {
					t.Error(err)
				}
			}
			if _, err := app.db.ExecContext(ctx, "DELETE FROM video WHERE id = ?", row.ID); err != nil {
				t.Error(err)
			}
			codes = append(codes, row.BVID)
		}
		for _, statement := range []struct {
			query string
			arg   any
		}{
			{"DELETE FROM upload_task WHERE user_id = ?", userID},
			{"DELETE FROM tag WHERE name = ?", tagName},
			{"DELETE FROM user WHERE id = ?", userID},
		} {
			if _, err := app.db.ExecContext(ctx, statement.query, statement.arg); err != nil {
				t.Error(err)
			}
		}
		keys := []string{"user:refresh:" + userID, "rate:auth:register:" + c.ip}
		for _, row := range rows {
			keys = append(keys, fmt.Sprintf("video:summary:{%d}", row.ID))
		}
		for _, category := range []int{0, 1, 2, 13, 99999} {
			keys = append(keys, fmt.Sprintf("video:list:first:{%d}", category))
		}
		for _, code := range codes {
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
		if dirs, err := os.ReadDir(cfg.FFmpeg.WorkDir); err != nil || len(dirs) != 0 {
			t.Errorf("停机后转码目录仍有内容: %v，%v", dirs, err)
		}
	})
	c.url = "http://" + listener.Addr().String()
	c.call(t, http.MethodGet, "/healthz", "", nil, 0, nil)

	username := "video_" + nonce[:16]
	var registered struct {
		userTokens
		User integrationProfile `json:"user"`
	}
	c.call(t, http.MethodPost, authURL+"/register", "", map[string]string{"username": username, "password": "1", "nickname": "稿件 %_!"}, 0, &registered)
	userID = registered.User.ID
	access := registered.Access
	if userID == "" {
		t.Fatal("注册未返回用户 ID")
	}
	var categories []struct {
		ID        int
		Name      string
		SortOrder int `json:"sort_order"`
	}
	c.call(t, http.MethodGet, "/api/v1/categories", "", nil, 0, &categories)
	if len(categories) != 15 || categories[0].Name != "动画" || categories[14].ID != 15 || categories[14].SortOrder != 15 {
		t.Fatalf("分区种子数据不符: %v", categories)
	}

	low := videoSample(t, cfg.FFmpeg.Binary, "320x180", false)
	uploaded := c.uploadVideoSample(t, access, "sample.mp4", low)
	firstPages := []string{videosURL, videosURL + "?category_id=1", videosURL + "?category_id=1&sort=play&page_size=5"}
	listVideo := func(path, bvid string) (integrationVideo, bool) {
		var page integrationVideoPage
		c.call(t, http.MethodGet, path, "", nil, 0, &page)
		for _, item := range page.Items {
			if item.BVID == bvid {
				return item, true
			}
		}
		return integrationVideo{}, false
	}
	for _, path := range firstPages {
		listVideo(path, "")
	}
	title := "测试稿件 %_! " + nonce
	create := map[string]any{"title": title, "description": "用于验证同进程转码", "category_id": 1,
		"tags": []string{tagName, tagName}, "upload_task_id": uploaded}
	c.call(t, http.MethodPost, videosURL, access, map[string]any{
		"title": title, "category_id": 1, "upload_task_id": uploaded, "parts": []map[string]string{{"upload_task_id": uploaded, "title": title}},
	}, 10001, nil)
	var created integrationVideo
	c.call(t, http.MethodPost, videosURL, access, create, 0, &created)
	if created.Status != 1 || len(created.Parts) != 1 || created.Parts[0].Title != title || !strings.HasPrefix(created.BVID, "BV") {
		t.Fatalf("投稿响应不符: %+v", created)
	}
	full := c.waitVideoState(t, created.BVID, "", 3)
	fullID, err := strconv.ParseInt(full.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	waitInteraction(t, func() bool {
		for _, path := range firstPages {
			if _, found := listVideo(path, full.BVID); !found {
				return false
			}
		}
		return true
	})
	listKey := "video:list:first:{1}"
	fields := []string{"latest:20", "play:5"}
	ttls, err := app.redis.HTTL(t.Context(), listKey, fields...).Result()
	if err != nil || len(ttls) != 2 || ttls[0] <= 0 || ttls[0] > 15 || ttls[1] <= 0 || ttls[1] > 15 {
		t.Fatalf("首屏缓存字段有效期为 %v，错误 %v", ttls, err)
	}
	if err := app.redis.HSet(t.Context(), listKey, "latest:20", "{").Err(); err != nil {
		t.Fatal(err)
	}
	if _, found := listVideo(firstPages[1], full.BVID); !found {
		t.Fatal("首屏缓存损坏时回源未返回已发布稿件")
	}
	first := full.Parts[0]
	if first.HLSMaster == "" || first.HLS360 == "" || first.HLS480 != "" || first.HLS720 != "" || first.HLS1080 != "" ||
		full.Duration < 1 || full.PublishedAt == nil ||
		full.Author.ID != userID || full.Author.Username != username || len(full.Tags) != 1 || full.Tags[0] != tagName {
		t.Fatalf("已发布稿件详情不符: %+v", full)
	}
	checkVideoObject(t, cfg.MinIO, objects, full.CoverURL, "image/jpeg")
	master := checkVideoObject(t, cfg.MinIO, objects, first.HLSMaster, "application/vnd.apple.mpegurl")
	if !strings.Contains(master, "RESOLUTION=320x180") || !strings.Contains(master, "360p/index.m3u8") {
		t.Fatalf("自适应主播放列表不符: %s", master)
	}
	playlist := checkVideoObject(t, cfg.MinIO, objects, first.HLS360, "application/vnd.apple.mpegurl")
	if !strings.Contains(playlist, "#EXTM3U") || !strings.Contains(playlist, "#EXT-X-ENDLIST") {
		t.Fatal("HLS 播放列表不完整")
	}
	checkVideoObject(t, cfg.MinIO, objects, strings.TrimSuffix(first.HLS360, "index.m3u8")+"seg_00000.ts", "video/mp2t")
	if err := app.redis.Get(t.Context(), "video:detail:{"+full.BVID+"}").Err(); err != nil {
		t.Fatalf("已发布详情未写入缓存: %v", err)
	}
	c.call(t, http.MethodGet, videosURL+"/"+full.BVID, "", nil, 0, nil)

	instantID := c.uploadVideoSample(t, access, "same.mp4", low)
	delete(create, "upload_task_id")
	create["parts"] = []map[string]string{{"upload_task_id": instantID, "title": "复用选集"}}
	var reused integrationVideo
	create["title"] = "复用 " + nonce
	c.call(t, http.MethodPost, videosURL, access, create, 0, &reused)
	if reused.Status != 3 || reused.Parts[0].HLSMaster != first.HLSMaster || reused.Parts[0].HLS360 != first.HLS360 || reused.Duration != full.Duration {
		t.Fatalf("同文件未复用转码结果: %+v", reused)
	}
	reusedID, err := strconv.ParseInt(reused.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	summaryKey := "video:summary:{" + full.ID + "}"
	if _, err := app.Modules.Video.SummariesByIDs(ctx, []int64{fullID}); err != nil {
		t.Fatal(err)
	}
	if ttl, err := app.redis.TTL(ctx, summaryKey).Result(); err != nil || ttl < 29*time.Second || ttl > 45*time.Second {
		t.Fatalf("视频摘要 TTL 为 %s，错误 %v", ttl, err)
	}
	if err := app.redis.Set(ctx, "video:summary:{"+reused.ID+"}", "{", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := app.db.ExecContext(ctx, "UPDATE video SET title = ? WHERE id = ?", "摘要回源测试标题", fullID); err != nil {
		t.Fatal(err)
	}
	summaries, err := app.Modules.Video.SummariesByIDs(ctx, []int64{fullID, reusedID, fullID, 1})
	if err != nil || len(summaries) != 2 || summaries[fullID].Title != full.Title || summaries[reusedID].Title != reused.Title {
		t.Fatalf("摘要混合命中结果为 %v，错误 %v", summaries, err)
	}
	if _, err := app.db.ExecContext(ctx, "UPDATE video SET title = ? WHERE id = ?", full.Title, fullID); err != nil {
		t.Fatal(err)
	}
	for _, path := range firstPages {
		if _, found := listVideo(path, reused.BVID); !found {
			t.Fatalf("首屏 %s 未包含复用发布的稿件", path)
		}
	}
	var found struct {
		Videos integrationVideoPage
		Users  struct{ Items []integrationProfile }
	}
	c.call(t, http.MethodGet, videosURL+"/search?keyword="+url.QueryEscape("%_!"), "", nil, 0, &found)
	if found.Videos.Total != 1 || found.Videos.Items[0].BVID != full.BVID || len(found.Users.Items) != 1 ||
		found.Users.Items[0].ID != userID || found.Users.Items[0].CreatedAt == "" {
		t.Fatalf("搜索未按字面匹配关键词: %+v", found)
	}
	var authored integrationVideoPage
	c.call(t, http.MethodGet, "/api/v1/users/"+userID+"/videos?sort=play&page_size=1", "", nil, 0, &authored)
	if authored.Total != 2 || len(authored.Items) != 1 {
		t.Fatalf("作者视频分页不符: %+v", authored)
	}

	high := videoSample(t, cfg.FFmpeg.Binary, "1280x720", true)
	highID := c.uploadVideoSample(t, access, "second.mp4", high)
	if err := os.Remove(cfg.FFmpeg.ProbeBinary); err != nil {
		t.Fatal(err)
	}
	var edit integrationVideo
	c.call(t, http.MethodPut, videosURL+"/"+full.BVID, access, map[string]any{"title": "已编辑 " + nonce,
		"parts": []map[string]string{{"upload_task_id": highID, "title": "追加到首位"}, {"part_id": first.ID, "title": "移到次位"}}}, 0, &edit)
	if edit.Status != 1 || len(edit.Parts) != 2 || edit.Parts[1].ID != first.ID {
		t.Fatalf("追加并调整分 P 不符: %+v", edit)
	}
	c.call(t, http.MethodGet, videosURL+"/"+full.BVID, "", nil, 20005, nil)
	waitTranscodeAttempt(t, app, edit.Parts[0].ID, 1)
	if err := os.Symlink(probe, cfg.FFmpeg.ProbeBinary); err != nil {
		t.Fatal(err)
	}
	full = c.waitVideoState(t, full.BVID, "", 3)
	highPart := full.Parts[0]
	if full.Title != "已编辑 "+nonce || highPart.HLSMaster == "" || highPart.HLS720 == "" || highPart.HLS480 == "" ||
		highPart.HLS360 == "" || highPart.HLS1080 != "" || full.Parts[1].HLS360 != first.HLS360 {
		t.Fatalf("追加分 P 后的稿件不符: %+v", full)
	}
	newCategory := videosURL + "?category_id=2"
	for _, path := range append(slices.Clone(firstPages), newCategory) {
		listVideo(path, full.BVID)
	}
	if _, err := app.Modules.Video.SummariesByIDs(ctx, []int64{fullID}); err != nil {
		t.Fatal(err)
	}
	editedTitle := "更新分区 **** " + nonce
	c.call(t, http.MethodPut, videosURL+"/"+full.BVID, access, map[string]any{
		"title": "更新分区 出售假证 " + nonce, "category_id": 2,
		"parts": []map[string]string{{"id": first.ID, "title": "只保留原视频"}},
	}, 0, &edit)
	if len(edit.Parts) != 1 || edit.Parts[0].Index != 1 || edit.Status != 3 {
		t.Fatalf("删除分 P 后的稿件不符: %+v", edit)
	}
	summaries, err = app.Modules.Video.SummariesByIDs(ctx, []int64{fullID})
	if err != nil || summaries[fullID].Title != editedTitle {
		t.Fatalf("编辑后的摘要为 %v，错误 %v", summaries[fullID], err)
	}
	for _, path := range firstPages[1:] {
		if _, found := listVideo(path, full.BVID); found {
			t.Fatalf("编辑分区后旧首屏 %s 仍包含稿件", path)
		}
	}
	for _, path := range []string{videosURL, newCategory} {
		if item, found := listVideo(path, full.BVID); !found || item.Title != editedTitle {
			t.Fatalf("编辑后首屏 %s 未返回新标题", path)
		}
	}

	badID := c.uploadVideoSample(t, access, "broken.mp4", []byte("不可解码的源视频数据"))
	create["title"] = "失败测试 " + nonce
	create["parts"] = []map[string]string{{"upload_task_id": badID, "title": "损坏源文件"}}
	var broken integrationVideo
	c.call(t, http.MethodPost, videosURL, access, create, 0, &broken)
	broken = c.waitVideoState(t, broken.BVID, access, 4)
	codes = append(codes, broken.BVID)
	c.call(t, http.MethodGet, videosURL+"/"+broken.BVID, "", nil, 20005, nil)
	if len(broken.Parts) != 1 || broken.Parts[0].Status != 3 {
		t.Fatalf("损坏视频未标记失败: %+v", broken)
	}
	var oldJob, newJob int64
	if err := app.db.GetContext(t.Context(), &oldJob, "SELECT transcode_job_id FROM video_part WHERE id = ?", broken.Parts[0].ID); err != nil {
		t.Fatal(err)
	}
	c.call(t, http.MethodPost, videosURL+"/"+broken.BVID+"/parts/"+broken.Parts[0].ID+"/retry-transcode", access, nil, 0, &edit)
	if edit.Status != 1 {
		t.Fatalf("重试后稿件没有进入转码状态: %+v", edit)
	}
	broken = c.waitVideoState(t, broken.BVID, access, 4)
	if err := app.db.GetContext(t.Context(), &newJob, "SELECT transcode_job_id FROM video_part WHERE id = ?", broken.Parts[0].ID); err != nil {
		t.Fatal(err)
	}
	if newJob == oldJob || broken.Parts[0].Status != 3 {
		t.Fatal("失败分 P 未使用新任务重新处理")
	}

	c.call(t, http.MethodDelete, videosURL+"/"+full.BVID, access, nil, 0, nil)
	if summaries, err := app.Modules.Video.SummariesByIDs(ctx, []int64{fullID}); err != nil || len(summaries) != 0 {
		t.Fatalf("下架后返回摘要 %v，错误 %v", summaries, err)
	}
	for _, path := range []string{videosURL, newCategory} {
		if _, found := listVideo(path, full.BVID); found {
			t.Fatalf("下架后首屏 %s 仍包含稿件", path)
		}
	}
	c.call(t, http.MethodGet, videosURL+"/"+full.BVID, "", nil, 20005, nil)
	var mine integrationVideoPage
	c.call(t, http.MethodGet, videosURL+"/mine", access, nil, 0, &mine)
	if mine.Total != 2 {
		t.Fatalf("本人列表仍含已下架稿件: %+v", mine)
	}
	for _, item := range mine.Items {
		if len(item.Tags) != 1 || item.Tags[0] != tagName || len(item.Parts) != 1 {
			t.Fatalf("本人稿件列表未返回编辑所需字段: %+v", item)
		}
	}
	c.call(t, http.MethodGet, videosURL+"/mine?status=5", access, nil, 0, &mine)
	if mine.Total != 1 || mine.Items[0].BVID != full.BVID {
		t.Fatalf("按状态查询稿件不符: %+v", mine)
	}
	verifyVideoCursors(t, c, app, access, userID, username, reused.BVID)
	// 验证投稿封面从 tmp/ 转正、更换封面清理旧封面以及定时清理过期上传任务。
	verifyCoverPromotionAndUploadCleanup(t, cfg, app, objects, c, access, userID, low)
	t.Run("预约发布、改期与取消", func(t *testing.T) {
		verifyScheduledPublication(t, c, app, access, cfg, probe, c.uploadVideoSample(t, access, "scheduled.mp4", low))
	})
}

func verifyScheduledPublication(t *testing.T, c userIntegration, app *App, access string, cfg config.Config, probe, task string) {
	t.Helper()
	submit := func(title, task string, at time.Time) integrationVideo {
		t.Helper()
		var row integrationVideo
		c.call(t, http.MethodPost, videosURL, access, map[string]any{
			"title": title, "category_id": 1, "upload_task_id": task, "scheduled_publish_at": at,
		}, 0, &row)
		return row
	}
	action := func(row integrationVideo, kind string, at *time.Time, expected int) {
		t.Helper()
		var result integrationVideo
		c.call(t, http.MethodPut, videosURL+"/"+row.BVID+"/publication", access,
			map[string]any{"action": kind, "scheduled_publish_at": at}, 0, &result)
		if result.Status != expected || (at != nil && (result.ScheduledAt == nil || !result.ScheduledAt.Equal(*at))) {
			t.Fatalf("更新预约返回 %+v", result)
		}
	}
	waitDispatched := func(row integrationVideo) {
		t.Helper()
		waitInteraction(t, func() bool {
			var pending int
			if err := app.db.GetContext(t.Context(), &pending,
				"SELECT COUNT(*) FROM social_outbox WHERE topic = 'video_publish_topic' AND payload->>'$.video_id' = ?", row.ID); err != nil {
				t.Fatal(err)
			}
			return pending == 0
		})
	}
	checkPublished := func(row integrationVideo, at time.Time) {
		t.Helper()
		if row.PublishedAt == nil || row.PublishedAt.Add(time.Second).Before(at) || row.ScheduledAt != nil {
			t.Fatalf("实际发布时间与预约不符: %+v，预约 %s", row, at)
		}
		waitInteraction(t, func() bool {
			var count int
			if err := app.db.GetContext(t.Context(), &count, "SELECT COUNT(*) FROM dynamic_post WHERE video_id = ?", row.ID); err != nil {
				t.Fatal(err)
			}
			if count > 1 {
				t.Fatalf("视频 %s 生成了 %d 条动态", row.BVID, count)
			}
			return count == 1
		})
		var page integrationVideoPage
		c.call(t, http.MethodGet, videosURL+"?page_size=50&category_id=1", "", nil, 0, &page)
		if !slices.ContainsFunc(page.Items, func(item integrationVideo) bool { return item.BVID == row.BVID }) {
			t.Fatalf("公开列表缺少已发布稿件 %s", row.BVID)
		}
	}
	at := time.Now().UTC().Truncate(time.Millisecond).Add(5 * time.Second)
	changedAt := at.Add(5 * time.Second)
	scheduled := submit("预约改期", task, at)
	cancelled := submit("取消预约", task, at)
	for _, row := range []integrationVideo{scheduled, cancelled} {
		if row.Status != 6 || row.PublishedAt != nil {
			t.Fatalf("复用转码产物的预约稿件状态为 %+v", row)
		}
		c.call(t, http.MethodGet, videosURL+"/"+row.BVID, "", nil, 20005, nil)
		waitDispatched(row)
	}
	action(scheduled, "schedule", &changedAt, 6)
	action(cancelled, "cancel", nil, 0)
	time.Sleep(time.Until(at.Add(1500 * time.Millisecond)))
	c.call(t, http.MethodGet, videosURL+"/"+scheduled.BVID, "", nil, 20005, nil)
	c.call(t, http.MethodGet, videosURL+"/"+cancelled.BVID, "", nil, 20005, nil)
	checkPublished(c.waitVideoState(t, scheduled.BVID, "", 3), changedAt)
	action(cancelled, "publish", nil, 3)
	checkPublished(c.waitVideoState(t, cancelled.BVID, "", 3), at)

	lateTask := c.uploadVideoSample(t, access, "late.mp4", videoSample(t, cfg.FFmpeg.Binary, "640x360", true))
	if err := os.Remove(cfg.FFmpeg.ProbeBinary); err != nil {
		t.Fatal(err)
	}
	lateAt := time.Now().UTC().Add(3 * time.Second)
	late := submit("转码晚于预约", lateTask, lateAt)
	if late.Status != 1 || len(late.Parts) != 1 {
		t.Fatalf("待转码预约稿件状态为 %+v", late)
	}
	waitTranscodeAttempt(t, app, late.Parts[0].ID, 1)
	time.Sleep(time.Until(lateAt))
	c.call(t, http.MethodGet, videosURL+"/"+late.BVID, "", nil, 20005, nil)
	if err := os.Symlink(probe, cfg.FFmpeg.ProbeBinary); err != nil {
		t.Fatal(err)
	}
	checkPublished(c.waitVideoState(t, late.BVID, "", 3), lateAt)
}

func verifyVideoCursors(t *testing.T, c userIntegration, app *App, access, userID, keyword, reused string) {
	t.Helper()
	ids, err := snowflake.New(1023)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	clock := base.Add(-time.Hour)
	tx, err := app.db.BeginTxx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	series := []struct {
		published, created int
		plays, danmaku     int64
		score              float64
	}{
		{3, 2, 9007199254740998, 3, 9.50},
		{2, 3, 9007199254740993, 10, 10.01},
		{2, 2, 9007199254740993, 1, 10.009},
		{1, 0, 9007199254740992, 10, 10.01},
		{0, 1, 10, 12, 10.15},
	}
	insert := func(label string, category, status int, published *time.Time, created time.Time, plays, danmaku int64, score float64) string {
		t.Helper()
		id := ids.Next()
		code := "BV" + strconv.FormatInt(id, 36)
		if _, err := tx.ExecContext(t.Context(), "INSERT INTO video (id,bv_id,author_id,category_id,title,status,published_at,created_at) VALUES (?,?,?,?,?,?,?,?)",
			id, code, userID, category, label, status, published, created); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(t.Context(), "INSERT INTO video_stat (video_id,play_count,danmaku_count,hot_score) VALUES (?,?,?,?)",
			id, plays, danmaku, score); err != nil {
			t.Fatal(err)
		}
		return code
	}
	codes := make([]string, 0, len(series))
	for i, v := range series {
		published := base.Add(time.Duration(v.published) * time.Second)
		created := clock.Add(time.Duration(v.created) * time.Second)
		codes = append(codes, insert(fmt.Sprintf("%s 游标 %d", keyword, i), 15, 3, &published, created, v.plays, v.danmaku, v.score))
	}
	// 统计扫描的第一批全部是下架稿件，仍应读到后续的已发布记录。
	for range 70 {
		insert("下架测试稿件", 15, 5, &base, clock, 9100000000000000, 1000, 1000)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	order := map[string][]int{
		"latest": {0, 2, 1, 3, 4}, "play": {0, 2, 1, 3, 4}, "danmaku": {4, 3, 1, 0, 2}, "hot": {4, 3, 1, 2, 0},
	}
	endpoints := []struct {
		name, path, access string
		filter             url.Values
	}{
		{"全站", videosURL, "", nil},
		{"指定作者", "/api/v1/users/" + userID + "/videos", "", url.Values{"category_id": {"15"}}},
		{"本人", videosURL + "/mine", access, url.Values{"status": {"3"}, "category_id": {"15"}}},
		{"搜索", videosURL + "/search", "", url.Values{"keyword": {keyword}, "category_id": {"15"}}},
	}
	for _, endpoint := range endpoints {
		for _, sort := range []string{"latest", "play", "danmaku", "hot"} {
			t.Run(endpoint.name+"/"+sort, func(t *testing.T) {
				ranking := order[sort]
				if endpoint.name == "本人" && sort == "latest" {
					ranking = []int{1, 2, 0, 4, 3}
				}
				want := make([]string, 0, len(codes)+1)
				for _, index := range ranking {
					want = append(want, codes[index])
				}
				if endpoint.name == "全站" {
					want = append(want, reused)
				}
				verifyCursorPages(t, c, endpoint.path, endpoint.access, endpoint.filter, sort, want, userID)
			})
		}
	}

	var public, mine integrationVideoPage
	c.call(t, http.MethodGet, videosURL+"?page_size=1", "", nil, 0, &public)
	c.call(t, http.MethodGet, videosURL+"/mine?page_size=1", access, nil, 0, &mine)
	if public.NextCursor == "" || mine.NextCursor == "" {
		t.Fatal("首条记录应提供游标")
	}
	c.call(t, http.MethodGet, videosURL+"?cursor=%25%25%25", "", nil, 10001, nil)
	c.call(t, http.MethodGet, videosURL+"?sort=play&cursor="+url.QueryEscape(public.NextCursor), "", nil, 10001, nil)
	c.call(t, http.MethodGet, videosURL+"/mine?cursor="+url.QueryEscape(public.NextCursor), access, nil, 10001, nil)
	c.call(t, http.MethodGet, videosURL+"?cursor="+url.QueryEscape(mine.NextCursor), "", nil, 10001, nil)

	var empty integrationVideoPage
	c.call(t, http.MethodGet, videosURL+"?category_id=99999", "", nil, 0, &empty)
	if empty.Items == nil || len(empty.Items) != 0 || empty.Total != 0 || empty.PageSize != 20 || empty.HasMore || empty.NextCursor != "" {
		t.Fatalf("空视频页字段不符: %+v", empty)
	}

	// 保留已发布但没有发布时间的旧记录，并在末尾按 ID 分页。
	legacy := make([]string, 0, 4)
	for i := range 4 {
		id := ids.Next()
		code := "BV" + strconv.FormatInt(id, 36)
		var published *time.Time
		if i == 0 {
			published = &base
		}
		if _, err := app.db.ExecContext(t.Context(), "INSERT INTO video (id,bv_id,author_id,category_id,title,status,published_at) VALUES (?,?,?,?,?,3,?)",
			id, code, userID, 13, "旧稿件游标", published); err != nil {
			t.Fatal(err)
		}
		legacy = append(legacy, code)
	}
	verifyCursorPages(t, c, videosURL, "", url.Values{"category_id": {"13"}}, "latest",
		[]string{legacy[0], legacy[3], legacy[2], legacy[1]}, userID)
}

func verifyCursorPages(t *testing.T, c userIntegration, path, access string, filter url.Values, sort string, want []string, userID string) {
	t.Helper()
	params := url.Values{"page_size": {"2"}, "sort": {sort}}
	for key, value := range filter {
		params[key] = value
	}
	for offset, cursor := 0, ""; offset < len(want); {
		params.Set("cursor", cursor)
		fullPath := path + "?" + params.Encode()
		var page integrationVideoPage
		if strings.HasSuffix(path, "/search") {
			var result struct {
				Videos integrationVideoPage
				Users  struct {
					Items []integrationProfile
					Total int
				}
			}
			c.call(t, http.MethodGet, fullPath, access, nil, 0, &result)
			if result.Users.Total != 1 || len(result.Users.Items) != 1 || result.Users.Items[0].ID != userID {
				t.Fatalf("翻视频页时用户搜索结果改变: %+v", result.Users)
			}
			page = result.Videos
		} else {
			c.call(t, http.MethodGet, fullPath, access, nil, 0, &page)
		}
		end := min(offset+2, len(want))
		got := make([]string, 0, len(page.Items))
		for _, item := range page.Items {
			got = append(got, item.BVID)
		}
		if page.Total != int64(len(want)) || page.PageSize != 2 || !slices.Equal(got, want[offset:end]) {
			t.Fatalf("分页结果为 %+v，当前页期望 %v，总数期望 %d", page, want[offset:end], len(want))
		}
		more := end < len(want)
		if page.HasMore != more || (page.NextCursor != "") != more || (more && page.NextCursor == cursor) {
			t.Fatalf("分页游标未正确推进: %+v", page)
		}
		offset, cursor = end, page.NextCursor
	}
}

func waitTranscodeAttempt(t *testing.T, app *App, partID string, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var attempt int
		if err := app.db.GetContext(ctx, &attempt, "SELECT transcode_attempt FROM video_part WHERE id = ?", partID); err != nil {
			t.Fatal(err)
		}
		if attempt == want {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("分 P 重试次数为 %d，期望 %d", attempt, want)
		case <-ticker.C:
		}
	}
}

func videoSample(t *testing.T, binary, size string, audio bool) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sample.mp4")
	args := []string{"-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=" + size + ":rate=12"}
	if audio {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100", "-c:a", "aac")
	}
	args = append(args, "-t", "2", "-c:v", "libx264", "-threads", "2", "-pix_fmt", "yuv420p", path)
	if output, err := exec.CommandContext(t.Context(), binary, args...).CombinedOutput(); err != nil {
		t.Fatalf("生成测试视频: %v，%s", err, output)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (c userIntegration) uploadVideoSample(t *testing.T, access, name string, data []byte) string {
	t.Helper()
	var upload videoTask
	c.call(t, http.MethodPost, uploadsURL+"/video/init", access, map[string]any{"file_name": name, "file_hash": fmt.Sprintf("%x", sha256.Sum256(data)), "file_size": len(data)}, 0, &upload)
	if !upload.Instant {
		path := uploadsURL + "/video/" + upload.ID
		var parts signedParts
		c.call(t, http.MethodPost, path+"/part-urls", access, map[string]any{"part_numbers": []int{1}}, 0, &parts)
		if len(parts.URLs) != 1 {
			t.Fatal("测试视频应只需要一个上传分片")
		}
		c.putPresigned(t, parts.URLs[0].URL, nil, data)
		c.call(t, http.MethodPost, path+"/complete", access, nil, 0, nil)
	}
	return upload.ID
}

func (c userIntegration) waitVideoState(t *testing.T, bvid, access string, status int) integrationVideo {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		resp, err := c.request(ctx, http.MethodGet, videosURL+"/"+bvid, access, nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Code == 0 {
			var result integrationVideo
			if err := json.Unmarshal(resp.Data, &result); err != nil {
				t.Fatal(err)
			}
			if result.Status == status {
				return result
			}
		} else if resp.Code != 20005 {
			t.Fatalf("读取转码状态返回 %d，%s", resp.Code, resp.Msg)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("稿件 %s 未进入状态 %d", bvid, status)
		case <-ticker.C:
		}
	}
}

func checkVideoObject(t *testing.T, cfg config.MinIO, objects *miniogo.Client, publicURL, contentType string) string {
	t.Helper()
	key, ok := strings.CutPrefix(publicURL, "/storage/")
	if !ok {
		t.Fatalf("媒体访问路径不符: %q", publicURL)
	}
	info, err := objects.StatObject(t.Context(), cfg.Bucket, key, miniogo.StatObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if info.Size <= 0 || info.ContentType != contentType {
		t.Fatalf("对象属性不符: %+v", info)
	}
	object, err := objects.GetObject(t.Context(), cfg.Bucket, key, miniogo.GetObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer object.Close()
	var body bytes.Buffer
	if _, err := io.Copy(&body, object); err != nil {
		t.Fatal(err)
	}
	return body.String()
}

func verifyCoverPromotionAndUploadCleanup(t *testing.T, cfg config.Config, app *App, objects *miniogo.Client, c userIntegration, access, userID string, sample []byte) {
	t.Helper()
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var cover1 signedImage
	c.call(t, http.MethodPost, uploadsURL+"/image-presign", access, map[string]any{
		"biz_type": "cover", "content_type": "image/png", "file_size": pngBuf.Len(),
	}, 0, &cover1)
	c.putPresigned(t, cover1.UploadURL, cover1.Headers, pngBuf.Bytes())

	taskID := c.uploadVideoSample(t, access, "cover-test.mp4", sample)
	var created integrationVideo
	c.call(t, http.MethodPost, videosURL, access, map[string]any{
		"title":          "封面转正验证",
		"category_id":    1,
		"cover_url":      cover1.PublicURL,
		"upload_task_id": taskID,
	}, 0, &created)
	wantCover1 := strings.Replace(cover1.PublicURL, "/storage/tmp/", "/storage/", 1)
	if created.CoverURL != wantCover1 {
		t.Fatalf("封面未转正: got %q, want %q", created.CoverURL, wantCover1)
	}
	if _, err := objects.StatObject(t.Context(), cfg.MinIO.Bucket, cover1.ObjectKey, miniogo.StatObjectOptions{}); miniogo.ToErrorResponse(err).Code != "NoSuchKey" {
		t.Fatalf("临时封面对象未删除: %v", err)
	}
	checkVideoObject(t, cfg.MinIO, objects, created.CoverURL, "image/png")

	var cover2 signedImage
	c.call(t, http.MethodPost, uploadsURL+"/image-presign", access, map[string]any{
		"biz_type": "cover", "content_type": "image/png", "file_size": pngBuf.Len(),
	}, 0, &cover2)
	c.putPresigned(t, cover2.UploadURL, cover2.Headers, pngBuf.Bytes())
	var edited integrationVideo
	c.call(t, http.MethodPut, videosURL+"/"+created.BVID, access, map[string]any{
		"cover_url": cover2.PublicURL,
	}, 0, &edited)
	wantCover2 := strings.Replace(cover2.PublicURL, "/storage/tmp/", "/storage/", 1)
	if edited.CoverURL != wantCover2 {
		t.Fatalf("编辑封面未转正: got %q, want %q", edited.CoverURL, wantCover2)
	}
	if _, err := objects.StatObject(t.Context(), cfg.MinIO.Bucket, strings.TrimPrefix(wantCover1, "/storage/"), miniogo.StatObjectOptions{}); miniogo.ToErrorResponse(err).Code != "NoSuchKey" {
		t.Fatalf("更换封面后旧封面未删除: %v", err)
	}

	// 准备三个过期任务：1) 超期未完成 2) 超期未投稿原文件 3) 已有稿件引用的超期任务（不可删除）。
	var staleUploading videoTask
	c.call(t, http.MethodPost, uploadsURL+"/video/init", access, map[string]any{
		"file_name": "stale-uploading.mp4", "file_hash": fmt.Sprintf("%x", sha256.Sum256([]byte("stale-uploading-data"))), "file_size": 1024,
	}, 0, &staleUploading)

	orphanBytes := []byte("orphan-raw-video-content")
	orphanID := c.uploadVideoSample(t, access, "orphan.mp4", orphanBytes)
	var orphanKey string
	if err := app.db.GetContext(t.Context(), &orphanKey, "SELECT object_key FROM upload_task WHERE id = ?", orphanID); err != nil {
		t.Fatal(err)
	}

	oldTime := time.Now().UTC().Add(-48 * time.Hour)
	for _, tid := range []string{staleUploading.ID, orphanID, taskID} {
		if _, err := app.db.ExecContext(t.Context(), "UPDATE upload_task SET updated_at = ? WHERE id = ?", oldTime, tid); err != nil {
			t.Fatal(err)
		}
	}

	if err := app.Modules.Upload.CleanupOnce(t.Context(), app.Modules.Video.ReferencedRawKeys); err != nil {
		t.Fatalf("执行定时清理失败: %v", err)
	}

	var staleStatus, orphanStatus, referencedStatus int
	if err := app.db.GetContext(t.Context(), &staleStatus, "SELECT status FROM upload_task WHERE id = ?", staleUploading.ID); err != nil {
		t.Fatal(err)
	}
	if err := app.db.GetContext(t.Context(), &orphanStatus, "SELECT status FROM upload_task WHERE id = ?", orphanID); err != nil {
		t.Fatal(err)
	}
	if err := app.db.GetContext(t.Context(), &referencedStatus, "SELECT status FROM upload_task WHERE id = ?", taskID); err != nil {
		t.Fatal(err)
	}
	if staleStatus != 2 || orphanStatus != 2 || referencedStatus != 1 {
		t.Fatalf("清理后任务状态不符: stale=%d orphan=%d referenced=%d", staleStatus, orphanStatus, referencedStatus)
	}
	if _, err := objects.StatObject(t.Context(), cfg.MinIO.Bucket, orphanKey, miniogo.StatObjectOptions{}); miniogo.ToErrorResponse(err).Code != "NoSuchKey" {
		t.Fatalf("未投稿的过期原视频未被删除: %v", err)
	}
	var referencedKey string
	if err := app.db.GetContext(t.Context(), &referencedKey, "SELECT object_key FROM upload_task WHERE id = ?", taskID); err != nil {
		t.Fatal(err)
	}
	if _, err := objects.StatObject(t.Context(), cfg.MinIO.Bucket, referencedKey, miniogo.StatObjectOptions{}); err != nil {
		t.Fatalf("已被稿件引用的原始视频不应被删除: %v", err)
	}
}
