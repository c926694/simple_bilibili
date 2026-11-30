package recommend

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/hotrank"
)

const rankingResponseTTL = 30 * time.Second

func rankCapacity(categoryID int32) int {
	if categoryID == 0 {
		return 100
	}
	return 50
}

func (s *Service) Rankings(ctx context.Context, categoryID int32, limit int) (rankingsResponse, error) {
	key := video.HotRankingResponseKey(categoryID)
	result := s.rankingLoads.DoChan(key, func() (any, error) {
		// 同一分区的请求共用一次完整加载，单个请求取消时仍可服务其他请求。
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return s.cachedRankings(loadCtx, categoryID, key)
	})
	select {
	case <-ctx.Done():
		return rankingsResponse{}, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return rankingsResponse{}, loaded.Err
		}
		page := loaded.Val.(rankingsResponse)
		page.Items = page.Items[:min(limit, len(page.Items))]
		return page, nil
	}
}

func (s *Service) cachedRankings(ctx context.Context, categoryID int32, key string) (rankingsResponse, error) {
	var page rankingsResponse
	data, err := s.store.redis.Get(ctx, key).Bytes()
	if err == nil {
		err = json.Unmarshal(data, &page)
	}
	s.metrics.RecordCacheLookup("rankings", err == nil)
	if err == nil {
		return page, nil
	}
	if !errors.Is(err, redis.Nil) {
		s.logger.WarnContext(ctx, "读取排行榜响应缓存", "category_id", categoryID, "error", err)
	}
	page, err = s.buildRankings(ctx, categoryID)
	if err != nil {
		return rankingsResponse{}, err
	}
	// 空榜直接返回，第一条有效互动进入 Redis 后即可展示。
	if len(page.Items) == 0 {
		return page, nil
	}
	payload, err := json.Marshal(page)
	if err == nil {
		err = s.store.redis.Set(ctx, key, payload, rankingResponseTTL).Err()
	}
	if err != nil {
		s.logger.WarnContext(ctx, "写入排行榜响应缓存", "category_id", categoryID, "error", err)
	}
	return page, nil
}

func (s *Service) buildRankings(ctx context.Context, categoryID int32) (rankingsResponse, error) {
	if categoryID > 0 {
		enabled, err := s.videos.CategoryEnabled(ctx, categoryID)
		if err != nil {
			return rankingsResponse{}, err
		}
		if !enabled {
			return rankingsResponse{}, errcode.CategoryNotFound
		}
	}
	entries, err := s.videos.HotRanking(ctx, categoryID, rankCapacity(categoryID))
	if err != nil {
		return rankingsResponse{}, err
	}
	ids := make([]int64, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	// 按 ZSet 的顺序组装视频摘要，所有热度使用同一个展示时间。
	videos, err := s.videos.SummariesByIDs(ctx, ids)
	if err != nil {
		return rankingsResponse{}, err
	}
	now := time.Now().UTC()
	result := rankingsResponse{CategoryID: categoryID, UpdatedAt: now, Items: make([]rankingItem, 0, len(entries))}
	for _, entry := range entries {
		item, ok := videos[entry.ID]
		if !ok {
			continue
		}
		result.Items = append(result.Items, rankingItem{Rank: len(result.Items) + 1, HotScore: hotrank.Current(entry.Score, now), Video: item})
	}
	return result, nil
}

func (s *Service) rankIDs(ctx context.Context, categoryID int32) ([]int64, error) {
	entries, err := s.videos.HotRanking(ctx, categoryID, rankCapacity(categoryID))
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return ids, nil
}
