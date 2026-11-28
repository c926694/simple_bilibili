package video

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/pkg/errcode"
)

type PublishedVideo struct {
	ID          int64
	BVID        string
	AuthorID    int64
	DurationSec int64
}

type Summary = videoItem

func (s *Service) CategoryEnabled(ctx context.Context, id int32) (bool, error) {
	return s.store.categoryEnabled(ctx, id)
}

type PartSummary struct {
	ID          int64  `db:"id"`
	VideoID     int64  `db:"video_id"`
	PartIndex   int    `db:"part_index"`
	Title       string `db:"title"`
	DurationSec int    `db:"duration_sec"`
}

func (s *Service) PublishedVideo(ctx context.Context, bvid string) (PublishedVideo, error) {
	if !videoCodePattern.MatchString(bvid) {
		return PublishedVideo{}, errcode.VideoNotFound
	}
	row, err := s.store.byCode(ctx, bvid, false)
	if errors.Is(err, sql.ErrNoRows) {
		return PublishedVideo{}, errcode.VideoNotFound
	}
	if err != nil {
		return PublishedVideo{}, err
	}
	if row.Status != statusPublished {
		return PublishedVideo{}, errcode.VideoNotFound
	}
	return PublishedVideo{ID: row.ID, BVID: row.BVID, AuthorID: row.AuthorID, DurationSec: row.DurationSec}, nil
}

func (s *Service) SummariesByIDs(ctx context.Context, ids []int64) (map[int64]Summary, error) {
	result := make(map[int64]Summary, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	keys := make([]string, 0, len(ids))
	unique := make([]int64, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
			keys = append(keys, summaryCacheKey(id))
		}
	}
	values, err := s.store.redis.MGet(ctx, keys...).Result()
	misses := unique
	if err != nil {
		s.logger.WarnContext(ctx, "读取视频摘要缓存", "error", err)
	} else {
		misses = s.readCachedSummaries(ctx, unique, values, result)
	}
	s.metrics.AddCacheLookups("video_summary", true, len(result))
	s.metrics.AddCacheLookups("video_summary", false, len(misses))
	fresh, err := s.loadSummaries(ctx, misses)
	if err != nil {
		return nil, err
	}
	for _, item := range fresh {
		result[item.ID] = item
	}
	if len(fresh) > 0 {
		s.cacheSummaries(ctx, fresh)
	}
	return result, nil
}

// 热度随摘要保存，公开响应仍使用原有的 JSON 字段。
type cachedSummary struct {
	Video       Summary `json:"video"`
	HotScore    float64 `json:"hot_score"`
	StatVideoID int64   `json:"stat_video_id,omitempty"`
}

func summaryCacheKey(id int64) string {
	return "video:summary:{" + strconv.FormatInt(id, 10) + "}"
}

func (s *Service) readCachedSummaries(ctx context.Context, ids []int64, values []any, result map[int64]Summary) []int64 {
	misses := make([]int64, 0, len(ids))
	for i, id := range ids {
		if data, ok := values[i].(string); ok {
			var cached cachedSummary
			if err := json.Unmarshal([]byte(data), &cached); err != nil {
				s.logger.WarnContext(ctx, "解析视频摘要缓存", "video_id", id, "error", err)
			} else if cached.Video.ID == id && cached.Video.Status == statusPublished {
				cached.Video.Stat.HotScore = cached.HotScore
				cached.Video.Stat.VideoID = cached.StatVideoID
				result[id] = cached.Video
				continue
			}
		}
		misses = append(misses, id)
	}
	return misses
}

func (s *Service) loadSummaries(ctx context.Context, ids []int64) ([]Summary, error) {
	result := make([]Summary, 0, len(ids))
	for start := 0; start < len(ids); start += 500 {
		rows, err := s.store.listByIDs(ctx, ids[start:min(start+500, len(ids))])
		if err != nil {
			return nil, err
		}
		published := rows[:0]
		for _, row := range rows {
			if row.Status == statusPublished {
				published = append(published, row)
			}
		}
		// 作者、分区与统计继续按 ID 分步读取。
		items, err := s.buildItems(ctx, published, false)
		if err != nil {
			return nil, err
		}
		result = append(result, items...)
	}
	return result, nil
}

func (s *Service) cacheSummaries(ctx context.Context, items []Summary) {
	_, err := s.store.redis.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, item := range items {
			data, err := json.Marshal(cachedSummary{Video: item, HotScore: item.Stat.HotScore, StatVideoID: item.Stat.VideoID})
			if err != nil {
				return err
			}
			ttl := (30 + time.Duration(rand.IntN(16))) * time.Second
			pipe.Set(ctx, summaryCacheKey(item.ID), data, ttl)
		}
		return nil
	})
	if err != nil {
		s.logger.WarnContext(ctx, "写入视频摘要缓存", "error", err)
	}
}

func (s *Service) PartSummariesByIDs(ctx context.Context, ids []int64) (map[int64]PartSummary, error) {
	result := make(map[int64]PartSummary, len(ids))
	for start := 0; start < len(ids); start += 500 {
		var rows []PartSummary
		if err := s.store.selectByIDs(ctx, &rows, "SELECT id, video_id, part_index, title, duration_sec FROM video_part WHERE id IN (?)",
			ids[start:min(start+500, len(ids))]); err != nil {
			return nil, err
		}
		for _, part := range rows {
			result[part.ID] = part
		}
	}
	return result, nil
}
