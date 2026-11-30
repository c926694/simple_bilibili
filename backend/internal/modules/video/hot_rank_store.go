package video

import (
	"context"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

func hotRankKey(categoryID int32) string {
	return "video:hot:decay:" + strconv.FormatInt(int64(categoryID), 10)
}

func HotRankingResponseKey(categoryID int32) string {
	return "recommend:rankings:decay:{" + strconv.FormatInt(int64(categoryID), 10) + "}"
}

func (s *Store) hotRankVideo(ctx context.Context, id int64) (video, error) {
	var row video
	err := s.db.GetContext(ctx, &row, "SELECT id, category_id, status FROM video WHERE id = ?", id)
	return row, err
}

func (s *Store) hotRankEntries(ctx context.Context, categoryID int32, offset, size int64) ([]redis.Z, error) {
	return s.redis.ZRevRangeWithScores(ctx, hotRankKey(categoryID), offset, offset+size-1).Result()
}

func (s *Store) projectHotRank(ctx context.Context, row video, previousCategory *int32, score float64, invalidate bool) error {
	// 同分时 Redis 按成员字符串降序排列，补齐位数后符合 ID 数值降序。
	member := fmt.Sprintf("%019d", row.ID)
	_, err := s.redis.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		write := func(categoryID int32) {
			if row.Status == statusPublished && score > 0 {
				pipe.ZAdd(ctx, hotRankKey(categoryID), redis.Z{Score: score, Member: member})
			} else {
				pipe.ZRem(ctx, hotRankKey(categoryID), member)
			}
		}
		write(0)
		responseKeys := []string{HotRankingResponseKey(0)}
		if row.CategoryID != nil {
			write(*row.CategoryID)
			responseKeys = append(responseKeys, HotRankingResponseKey(*row.CategoryID))
		}
		if previousCategory != nil && (row.CategoryID == nil || *previousCategory != *row.CategoryID) {
			pipe.ZRem(ctx, hotRankKey(*previousCategory), member)
			responseKeys = append(responseKeys, HotRankingResponseKey(*previousCategory))
		}
		if invalidate {
			pipe.Del(ctx, responseKeys...)
		}
		return nil
	})
	return err
}
