package recommend

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/pkg/errcode"
)

const rankTTL = 10 * time.Minute
const rankingResponseTTL = 30 * time.Second

func rankingResponseKey(categoryID int32) string {
	return "recommend:rankings:{" + strconv.FormatInt(int64(categoryID), 10) + "}"
}

func rankKey(categoryID int32) string {
	if categoryID == 0 {
		return "recommend:rank:all"
	}
	return "recommend:rank:cat:{" + strconv.FormatInt(int64(categoryID), 10) + "}"
}

func rankCapacity(categoryID int32) int {
	if categoryID == 0 {
		return 100
	}
	return 50
}

func (s *Service) Rankings(ctx context.Context, categoryID int32, limit int) (rankingsResponse, error) {
	key := rankingResponseKey(categoryID)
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
	// 榜单顺序来自缓存或热度索引，摘要仍按 ID 批量组装。
	snapshot, err := s.rank(ctx, categoryID)
	if err != nil {
		return rankingsResponse{}, err
	}
	videos, err := s.videos.SummariesByIDs(ctx, snapshot.IDs)
	if err != nil {
		return rankingsResponse{}, err
	}
	// 热度任务批量更新分数，完整榜单回源时直接读取本轮分数。
	scores, err := s.store.scores(ctx, snapshot.IDs)
	if err != nil {
		return rankingsResponse{}, err
	}
	result := rankingsResponse{CategoryID: categoryID, UpdatedAt: snapshot.UpdatedAt, Items: make([]rankingItem, 0, len(snapshot.IDs))}
	for _, id := range snapshot.IDs {
		item, ok := videos[id]
		if !ok || (categoryID != 0 && (item.Category == nil || item.Category.ID != categoryID)) {
			continue
		}
		result.Items = append(result.Items, rankingItem{Rank: len(result.Items) + 1, HotScore: scores[id], Video: item})
	}
	return result, nil
}

func (s *Service) cachedRank(ctx context.Context, categoryID int32) (rankSnapshot, bool, error) {
	var snapshot rankSnapshot
	data, err := s.store.redis.Get(ctx, rankKey(categoryID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return snapshot, false, nil
	}
	if err != nil {
		return snapshot, false, err
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return snapshot, false, err
	}
	return snapshot, true, nil
}

func (s *Service) rank(ctx context.Context, categoryID int32) (rankSnapshot, error) {
	snapshot, hit, err := s.cachedRank(ctx, categoryID)
	if hit {
		return snapshot, nil
	}
	if err != nil {
		s.logger.WarnContext(ctx, "读取排行榜顺序缓存", "category_id", categoryID, "error", err)
	}
	// 分批扫描热度索引，再回查仍公开且属于当前分区的视频。
	ids, err := s.scanRankIDs(ctx, categoryID)
	if err != nil {
		return rankSnapshot{}, err
	}
	snapshot = rankSnapshot{IDs: ids, UpdatedAt: time.Now().UTC()}
	payload, err := json.Marshal(snapshot)
	if err == nil {
		err = s.store.redis.Set(ctx, rankKey(categoryID), payload, rankTTL).Err()
	}
	if err != nil {
		s.logger.WarnContext(ctx, "写入排行榜顺序缓存", "category_id", categoryID, "error", err)
	}
	return snapshot, nil
}

func (s *Service) scanRankIDs(ctx context.Context, categoryID int32) ([]int64, error) {
	capacity := rankCapacity(categoryID)
	result := make([]int64, 0, capacity)
	var after *rankedVideo
	for len(result) < capacity {
		rows, err := s.store.rankBatch(ctx, after)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		videos, err := s.store.videos(ctx, ids, true)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if row, ok := videos[id]; ok && (categoryID == 0 || (row.CategoryID != nil && *row.CategoryID == categoryID)) {
				result = append(result, id)
				if len(result) == capacity {
					break
				}
			}
		}
		after = &rows[len(rows)-1]
	}
	return result, nil
}

func (s *Service) saveRanks(ctx context.Context, leaders map[int32][]rankedVideo, updated time.Time) error {
	_, err := s.store.redis.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for categoryID, sorted := range leaders {
			ids := make([]int64, 0, len(sorted))
			for _, row := range sorted {
				ids = append(ids, row.ID)
			}
			payload, err := json.Marshal(rankSnapshot{IDs: ids, UpdatedAt: updated})
			if err != nil {
				return err
			}
			pipe.Set(ctx, rankKey(categoryID), payload, rankTTL)
			pipe.Del(ctx, rankingResponseKey(categoryID))
		}
		return nil
	})
	return err
}
