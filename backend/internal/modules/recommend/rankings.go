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
	result := rankingsResponse{CategoryID: categoryID, UpdatedAt: snapshot.UpdatedAt, Items: make([]rankingItem, 0, limit)}
	for _, id := range snapshot.IDs {
		item, ok := videos[id]
		if !ok || (categoryID != 0 && (item.Category == nil || item.Category.ID != categoryID)) {
			continue
		}
		result.Items = append(result.Items, rankingItem{Rank: len(result.Items) + 1, HotScore: item.Stat.HotScore, Video: item})
		if len(result.Items) == limit {
			break
		}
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
	if err != nil || hit {
		return snapshot, err
	}
	// 分批扫描热度索引，再回查仍公开且属于当前分区的视频。
	ids, err := s.scanRankIDs(ctx, categoryID)
	if err != nil {
		return rankSnapshot{}, err
	}
	snapshot = rankSnapshot{IDs: ids, UpdatedAt: time.Now().UTC()}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return rankSnapshot{}, err
	}
	return snapshot, s.store.redis.Set(ctx, rankKey(categoryID), payload, rankTTL).Err()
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
		}
		return nil
	})
	return err
}
