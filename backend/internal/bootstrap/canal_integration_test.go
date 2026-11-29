package bootstrap

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/pkg/snowflake"
)

func TestCanalVideoCacheIntegration(t *testing.T) {
	if os.Getenv("BILIBILI_CANAL_INTEGRATION") != "1" {
		t.Skip("设置 BILIBILI_CANAL_INTEGRATION=1 以使用真实 Canal 容器")
	}
	for _, key := range []string{"MYSQL_ADDR", "MYSQL_USER", "MYSQL_PASSWORD", "MYSQL_DATABASE", "REDIS_ADDR", "REDIS_DB",
		"MINIO_ENDPOINT", "MINIO_ACCESS_KEY", "MINIO_SECRET_KEY", "ROCKETMQ_NAME_SERVERS"} {
		t.Setenv("BILIBILI_"+key, os.Getenv("BILIBILI_USER_TEST_"+key))
	}
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(cfg.MySQL.Database, "_test") || cfg.Redis.DB == 0 {
		t.Fatal("Canal 测试要求独立的 MySQL 测试数据库和 Redis DB")
	}
	nonce := strings.ToLower(rand.Text())
	cfg.MinIO.Bucket = "bilibili-canal-test-" + nonce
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
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- app.Modules.Video.RunCacheChanges(ctx, app.messaging) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	ids, err := snowflake.New(899)
	if err != nil {
		t.Fatal(err)
	}
	author := ids.Next()
	videoIDs := []int64{ids.Next(), ids.Next()}
	codes := []string{"BV" + nonce[:10], "BV" + nonce[10:20]}
	partID := ids.Next()
	keys := func(i int) []string {
		return []string{"video:detail:{" + codes[i] + "}", fmt.Sprintf("video:summary:{%d}", videoIDs[i])}
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		for i, id := range videoIDs {
			for _, query := range []string{"DELETE FROM video_part WHERE video_id = ?", "DELETE FROM video_stat WHERE video_id = ?", "DELETE FROM video WHERE id = ?"} {
				if _, err := app.db.ExecContext(cleanup, query, id); err != nil {
					t.Error(err)
				}
			}
			if err := app.redis.Del(cleanup, keys(i)...).Err(); err != nil {
				t.Error(err)
			}
		}
		if _, err := app.db.ExecContext(cleanup, "DELETE FROM user WHERE id = ?", author); err != nil {
			t.Error(err)
		}
	})
	execute := func(query string, args ...any) {
		t.Helper()
		if _, err := app.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	execute("INSERT INTO user (id,username,nickname,password_hash) VALUES (?,?,?,?)", author, "canal_"+nonce, "Canal 测试用户", "")
	for i, id := range videoIDs {
		for _, key := range keys(i) {
			if err := app.redis.Set(ctx, key, "等待新增事件", time.Minute).Err(); err != nil {
				t.Fatal(err)
			}
		}
		execute("INSERT INTO video (id,bv_id,author_id,category_id,title,description,status,published_at) VALUES (?,?,?,1,'CDC 测试','',3,NOW())", id, codes[i], author)
		execute("INSERT INTO video_stat (video_id) VALUES (?)", id)
	}
	waitMissing := func(i int) {
		t.Helper()
		waitInteraction(t, func() bool {
			count, err := app.redis.Exists(ctx, keys(i)...).Result()
			if err != nil {
				t.Fatal(err)
			}
			return count == 0
		})
	}
	waitMissing(0)
	waitMissing(1)
	for _, key := range keys(0) {
		if err := app.redis.Set(ctx, key, "等待分 P 新增事件", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
	}
	execute("INSERT INTO video_part (id,video_id,part_index,title,raw_object_key,transcode_status) VALUES (?,?,1,'测试分 P','raw/canal.mp4',2)", partID, videoIDs[0])
	waitMissing(0)
	warm := func(i int) {
		t.Helper()
		if _, err := app.Modules.Video.DetailByCode(ctx, codes[i], 0); err != nil {
			t.Fatal(err)
		}
		if summaries, err := app.Modules.Video.SummariesByIDs(ctx, []int64{videoIDs[i]}); err != nil || len(summaries) != 1 {
			t.Fatalf("加载视频摘要: %v，%v", summaries, err)
		}
		count, err := app.redis.Exists(ctx, keys(i)...).Result()
		if err != nil || count != 2 {
			t.Fatalf("视频 %s 缓存数量为 %d，错误 %v", codes[i], count, err)
		}
	}
	warm(0)
	warm(1)
	assertChange := func(name, query string, args ...any) {
		t.Helper()
		execute(query, args...)
		committed := time.Now()
		waitMissing(0)
		t.Logf("%s 提交后观察到缓存失效的耗时 %s", name, time.Since(committed))
		count, err := app.redis.Exists(ctx, keys(1)...).Result()
		if err != nil || count != 2 {
			t.Fatalf("未修改视频的缓存数量为 %d，错误 %v", count, err)
		}
		warm(0)
	}
	assertChange("封面更新", "UPDATE video SET cover_url = ? WHERE id = ?", "/storage/covers/canal.webp", videoIDs[0])
	assertChange("播放地址更新", "UPDATE video_part SET hls_master_url = ? WHERE id = ?", "/storage/hls/canal/master.m3u8", partID)
	detail, err := app.Modules.Video.DetailByCode(ctx, codes[0], 0)
	if err != nil || detail.CoverURL != "/storage/covers/canal.webp" || len(detail.Parts) != 1 || detail.Parts[0].HLSMaster == nil || *detail.Parts[0].HLSMaster != "/storage/hls/canal/master.m3u8" {
		t.Fatalf("重新读取的视频详情为 %+v，错误 %v", detail, err)
	}
}
