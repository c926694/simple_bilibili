package video

import (
	"context"
	"strconv"
)

type HotRankEntry struct {
	ID    int64
	Score float64
}

func (s *Service) HotRanking(ctx context.Context, categoryID int32, limit int) ([]HotRankEntry, error) {
	result := make([]HotRankEntry, 0, limit)
	batchSize := int64(limit)
	for offset := int64(0); len(result) < limit; offset += batchSize {
		batch, err := s.store.hotRankEntries(ctx, categoryID, offset, batchSize)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		ids := make([]int64, 0, len(batch))
		scores := make(map[int64]float64, len(batch))
		for _, item := range batch {
			id, err := strconv.ParseInt(item.Member.(string), 10, 64)
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
			scores[id] = item.Score
		}
		rows, err := s.orderedVideos(ctx, ids, false)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if categoryID != 0 && (row.CategoryID == nil || *row.CategoryID != categoryID) {
				continue
			}
			result = append(result, HotRankEntry{ID: row.ID, Score: scores[row.ID]})
			if len(result) == limit {
				break
			}
		}
		if int64(len(batch)) < batchSize {
			break
		}
	}
	return result, nil
}

func (s *Service) syncHotRankVisibility(ctx context.Context, before, after video) error {
	if before.Status == after.Status && equalCategory(before.CategoryID, after.CategoryID) {
		return nil
	}
	if after.ID == 0 {
		after.ID = before.ID
	}
	var score float64
	if after.Status == statusPublished {
		var err error
		score, err = s.store.hotScore(ctx, after.ID)
		if err != nil {
			return err
		}
	}
	return s.store.projectHotRank(ctx, after, before.CategoryID, score, true)
}

func equalCategory(left, right *int32) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}
