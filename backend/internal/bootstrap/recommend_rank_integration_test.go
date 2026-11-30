package bootstrap

import (
	"encoding/base64"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"testing"
	"time"

	rawsnowflake "github.com/bwmarrin/snowflake"
	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/snowflake"
)

func (f *recommendFixture) verifyRankings(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	a, c, d, old, lifecycle := f.videos[0], f.videos[2], f.videos[3], f.videos[4], f.videos[6]
	rank := func(category, limit int, first int64, length int) recommendRankingPage {
		t.Helper()
		var page recommendRankingPage
		f.client.call(t, http.MethodGet, fmt.Sprintf("%s?category_id=%d&limit=%d", rankingsURL, category, limit), "", nil, 0, &page)
		if page.CategoryID != category || page.Items == nil || len(page.Items) != length || page.UpdatedAt.IsZero() {
			t.Fatalf("分区 %d 榜单条数为 %d，期望 %d，更新时间 %s", category, len(page.Items), length, page.UpdatedAt)
		}
		if length != 0 && page.Items[0].Video.ID != first {
			t.Fatalf("分区 %d 榜首为 %d，期望 %d", category, page.Items[0].Video.ID, first)
		}
		for i, item := range page.Items {
			if item.Rank != i+1 || item.Video.Author == nil || (category > 0 && (item.Video.Category == nil || int(item.Video.Category.ID) != category)) {
				t.Fatalf("榜单卡片字段不符 %+v", item)
			}
		}
		return page
	}
	member := func(id int64) string { return fmt.Sprintf("%019d", id) }
	rankKey := func(category int) string { return fmt.Sprintf("video:hot:decay:%d", category) }
	waitScore := func(category int, id int64) float64 {
		t.Helper()
		var score float64
		waitInteraction(t, func() bool {
			var err error
			score, err = f.app.redis.ZScore(ctx, rankKey(category), member(id)).Result()
			if err != nil && err != redis.Nil {
				t.Fatal(err)
			}
			return err == nil && score > 0
		})
		return score
	}
	publish := func(event mq.VideoStatDelta) {
		t.Helper()
		if _, err := f.app.producer.PublishJSON(ctx, mq.VideoStatSyncTopic, event); err != nil {
			t.Fatal(err)
		}
	}
	var cutover int64
	if err := f.app.db.GetContext(ctx, &cutover, "SELECT UNIX_TIMESTAMP(applied_at) FROM schema_migrations WHERE version = '0012_decayed_hot_ranking.up.sql'"); err != nil {
		t.Fatal(err)
	}
	ids, err := snowflake.New(999)
	if err != nil {
		t.Fatal(err)
	}
	template := ids.Next()
	shift := rawsnowflake.NodeBits + rawsnowflake.StepBits
	var sequence int64
	at := time.Now().Truncate(time.Millisecond)
	eventID := func(stamp time.Time) int64 {
		sequence++
		base := template + ((stamp.UnixMilli() - snowflake.UnixMilli(template)) << shift)
		return (base &^ (int64(1)<<rawsnowflake.StepBits - 1)) | sequence
	}

	rank(0, 100, 0, 0)
	// 切换前的积压事件仍更新计数。
	publish(mq.VideoStatDelta{EventID: eventID(time.Unix(cutover-1, 0)), VideoID: old.id, PlayDelta: 2})
	waitInteraction(t, func() bool {
		var count int
		err := f.app.db.GetContext(ctx, &count, "SELECT play_count FROM video_stat WHERE video_id = ?", old.id)
		if err != nil {
			t.Fatal(err)
		}
		return count == 3
	})
	f.expectCount(t, 1, "SELECT COUNT(*) FROM video_stat WHERE video_id = ? AND hot_score = 0", old.id)
	rank(0, 100, 0, 0)

	// 先让分区键类型冲突，检查重投能补齐已经提交的分数。
	if err := f.app.redis.Set(ctx, rankKey(lifecycle.category), "测试写入失败", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	retry := mq.VideoStatDelta{EventID: eventID(at), VideoID: lifecycle.id, PlayDelta: 2}
	publish(retry)
	committed := waitScore(0, lifecycle.id)
	if err := f.app.redis.Del(ctx, rankKey(lifecycle.category)).Err(); err != nil {
		t.Fatal(err)
	}
	if recovered := waitScore(lifecycle.category, lifecycle.id); recovered != committed {
		t.Fatalf("重试分数为 %g，期望 %g", recovered, committed)
	}
	publish(retry)

	var batch []any
	for _, row := range f.videos[7:] {
		batch = append(batch, mq.VideoStatDelta{EventID: eventID(at), VideoID: row.id, LikeDelta: 1})
	}
	batch = append(batch,
		mq.VideoStatDelta{EventID: eventID(at), VideoID: a.id, CommentDelta: 15},
		mq.VideoStatDelta{EventID: eventID(at), VideoID: c.id, PlayDelta: 2},
		mq.VideoStatDelta{EventID: eventID(at), VideoID: d.id, CommentDelta: 15},
	)
	if err := f.app.producer.PublishBatchJSON(ctx, mq.VideoStatSyncTopic, batch); err != nil {
		t.Fatal(err)
	}
	waitScore(1, d.id)
	f.expectCount(t, 1, "SELECT COUNT(*) FROM video_stat_event WHERE id = ?", retry.EventID)
	f.expectCount(t, 1, "SELECT COUNT(*) FROM video_stat WHERE video_id = ? AND play_count = 2 AND hot_score = ?", lifecycle.id, committed)

	first := rank(0, 1, d.id, 1)
	all := rank(0, 100, d.id, 100)
	if all.Items[1].Video.ID != a.id || all.Items[0].HotScore != all.Items[1].HotScore || math.Abs(all.Items[0].HotScore-45) > 0.05 {
		t.Fatalf("同分排序或展示热度不符 %+v", all.Items[:2])
	}
	if !all.UpdatedAt.Equal(first.UpdatedAt) {
		t.Fatal("同一分区的不同 limit 没有共用完整榜单缓存")
	}
	var page integrationVideoPage
	listPath := videosURL + "?category_id=1&sort=hot&page_size=1"
	f.client.call(t, http.MethodGet, listPath, "", nil, 0, &page)
	if len(page.Items) != 1 || page.Items[0].ID != fmt.Sprint(d.id) || !page.HasMore || page.NextCursor == "" {
		t.Fatalf("热门首页为 %+v", page)
	}
	f.client.call(t, http.MethodGet, listPath+"&cursor="+url.QueryEscape(page.NextCursor), "", nil, 0, &page)
	if len(page.Items) != 1 || page.Items[0].ID != fmt.Sprint(a.id) {
		t.Fatalf("热门下一页为 %+v", page)
	}
	oldCursor := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"sort":"hot","scope":"public","id":%d,"score":45}`, a.id)))
	f.client.call(t, http.MethodGet, listPath+"&cursor="+oldCursor, "", nil, 10001, nil)

	ttl, err := f.app.redis.TTL(ctx, video.HotRankingResponseKey(0)).Result()
	if err != nil || ttl <= 0 || ttl > 30*time.Second {
		t.Fatalf("榜单缓存有效期 %s，错误 %v", ttl, err)
	}
	rank(1, 100, d.id, 3)
	rank(3, 100, f.videos[len(f.videos)-1].id, 50)
	rank(14, 100, lifecycle.id, 1)

	path := videosURL + "/" + lifecycle.bvid
	f.client.call(t, http.MethodPut, path, f.users[1].Access, map[string]any{"category_id": 15}, 0, nil)
	rank(14, 100, 0, 0)
	rank(15, 100, lifecycle.id, 1)
	if _, err := f.app.redis.ZScore(ctx, rankKey(14), member(lifecycle.id)).Result(); err != redis.Nil {
		t.Fatalf("旧分区仍包含已迁移视频，读取返回 %v", err)
	}
	f.client.call(t, http.MethodDelete, path, f.users[1].Access, nil, 0, nil)
	rank(15, 100, 0, 0)
	if _, err := f.app.redis.ZScore(ctx, rankKey(0), member(lifecycle.id)).Result(); err != redis.Nil {
		t.Fatalf("全站榜仍包含已下架视频，读取返回 %v", err)
	}
	// 带有既有互动分的稿件重新公开时继续使用原分数。
	f.exec(t, "UPDATE video SET status = 0, published_at = NULL WHERE id = ?", lifecycle.id)
	f.client.call(t, http.MethodPut, path+"/publication", f.users[1].Access, map[string]string{"action": "publish"}, 0, nil)
	rank(15, 100, lifecycle.id, 1)
	f.client.call(t, http.MethodDelete, path, f.users[1].Access, nil, 0, nil)

	publish(mq.VideoStatDelta{EventID: eventID(at), VideoID: d.id, CommentDelta: -15})
	waitInteraction(t, func() bool {
		_, err := f.app.redis.ZScore(ctx, rankKey(0), member(d.id)).Result()
		if err != nil && err != redis.Nil {
			t.Fatal(err)
		}
		return err == redis.Nil
	})
	f.expectCount(t, 1, "SELECT COUNT(*) FROM video_stat WHERE video_id = ? AND comment_count = 0 AND hot_score = 0", d.id)
	publish(mq.VideoStatDelta{EventID: eventID(at), VideoID: d.id, PlayDelta: 1})
	waitScore(1, d.id)
	f.client.call(t, http.MethodGet, rankingsURL+"?category_id=999999", "", nil, 20006, nil)
	f.client.call(t, http.MethodGet, rankingsURL+"?limit=101", "", nil, 10001, nil)
}
