package recommend

import (
	"context"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"strconv"
	"time"

	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/pkg/hotrank"
)

const recentWatchWindow = 7 * 24 * time.Hour

type interest struct {
	ID     int64
	Weight float64
}

type candidate struct {
	videoInfo
	score float64
}

func (s *Service) Feed(ctx context.Context, userID int64, size int, excluded map[int64]bool) (feedResponse, error) {
	var categories, tags []interest
	if userID != 0 {
		var err error
		categories, err = s.interests(ctx, "cat", userID, 3)
		if err != nil {
			return feedResponse{}, err
		}
		tags, err = s.interests(ctx, "tag", userID, 5)
		if err != nil {
			return feedResponse{}, err
		}
	}
	// 兴趣、热门和最新稿件共用候选集合，避免跨来源重复。
	ids, err := s.feedIDs(ctx, categories, tags)
	if err != nil {
		return feedResponse{}, err
	}
	categoryWeights, tagWeights := interestWeights(categories), interestWeights(tags)
	rows, err := s.scoreCandidates(ctx, ids, userID, excluded, func(row videoInfo, tags []int64) float64 {
		var categoryWeight, matched float64
		if row.CategoryID != nil {
			categoryWeight = categoryWeights[int64(*row.CategoryID)]
		}
		for _, id := range tags {
			matched += tagWeights[id]
		}
		return categoryWeight*1.5 + min(matched, 2) + rand.Float64()*0.3
	})
	if err != nil {
		return feedResponse{}, err
	}
	if userID != 0 {
		// 优先保留未观看的稿件，数量不足时使用近期看过的稿件补齐。
		rows, err = s.preferUnwatched(ctx, userID, rows, size)
		if err != nil {
			return feedResponse{}, err
		}
	}
	// 每位作者优先展示两条，多余条目只在需要补齐时使用。
	items, err := s.summaries(ctx, diversify(rows, size))
	return feedResponse{Items: items, PageSize: size}, err
}

func (s *Service) Related(ctx context.Context, bvid string, userID int64, limit int) ([]video.Summary, error) {
	target, err := s.videos.PublishedVideo(ctx, bvid)
	if err != nil {
		return nil, err
	}
	ids := []int64{target.ID}
	videos, err := s.store.videos(ctx, ids, false)
	if err != nil {
		return nil, err
	}
	tags, err := s.store.tagsByVideo(ctx, ids)
	if err != nil {
		return nil, err
	}
	info := videos[target.ID]
	// 分别按标签、分区和作者召回，再计算同一稿件的所有命中分数。
	pool, err := s.relatedIDs(ctx, info, tags[target.ID])
	if err != nil {
		return nil, err
	}
	matching := make(map[int64]bool, len(tags[target.ID]))
	for _, id := range tags[target.ID] {
		matching[id] = true
	}
	rows, err := s.scoreCandidates(ctx, pool, userID, map[int64]bool{target.ID: true}, func(row videoInfo, tags []int64) float64 {
		var score float64
		for _, tagID := range tags {
			if matching[tagID] {
				score += 3
			}
		}
		if info.CategoryID != nil && row.CategoryID != nil && *info.CategoryID == *row.CategoryID {
			score += 2
		}
		if row.AuthorID == target.AuthorID {
			score += 1.5
		}
		return score
	})
	if err != nil {
		return nil, err
	}
	selected := make([]int64, 0, min(limit, len(rows)))
	for _, row := range rows[:min(limit, len(rows))] {
		selected = append(selected, row.ID)
	}
	return s.summaries(ctx, selected)
}

func (s *Service) interests(ctx context.Context, kind string, userID int64, limit int64) ([]interest, error) {
	rows, err := s.store.redis.ZRevRangeWithScores(ctx, profileKey(kind, userID), 0, limit-1).Result()
	if err != nil {
		return nil, err
	}
	result := make([]interest, 0, len(rows))
	for _, row := range rows {
		if row.Score <= 0 {
			break
		}
		id, err := strconv.ParseInt(row.Member.(string), 10, 64)
		if err != nil {
			return nil, err
		}
		result = append(result, interest{ID: id, Weight: row.Score / rows[0].Score})
	}
	return result, nil
}

func interestWeights(rows []interest) map[int64]float64 {
	weights := make(map[int64]float64, len(rows))
	for _, row := range rows {
		weights[row.ID] = row.Weight
	}
	return weights
}

func (s *Service) feedIDs(ctx context.Context, categories, tags []interest) ([]int64, error) {
	global, err := s.rankIDs(ctx, 0)
	if err != nil {
		return nil, err
	}
	// 即使首页已展示最新的 100 条，也继续提供下一批候选。
	latest, err := s.store.latest(ctx, 0, 0, maxExcludedIDs+maxFeedSize)
	if err != nil {
		return nil, err
	}
	ids := append(global, latest...)
	for _, category := range categories {
		ranked, err := s.rankIDs(ctx, int32(category.ID))
		if err != nil {
			return nil, err
		}
		if len(ranked) == 0 {
			ranked, err = s.store.latest(ctx, int32(category.ID), 0, 50)
			if err != nil {
				return nil, err
			}
		}
		ids = append(ids, ranked...)
	}
	tagIDs := make([]int64, 0, len(tags))
	for _, tag := range tags {
		tagIDs = append(tagIDs, tag.ID)
	}
	tagged, err := s.store.recentWithTags(ctx, tagIDs, 120)
	if err != nil {
		return nil, err
	}
	return append(ids, tagged...), nil
}

func (s *Service) relatedIDs(ctx context.Context, target videoInfo, tags []int64) ([]int64, error) {
	tagged, err := s.store.recentWithTags(ctx, tags, 100)
	if err != nil {
		return nil, err
	}
	author, err := s.store.latest(ctx, 0, target.AuthorID, 50)
	if err != nil {
		return nil, err
	}
	ids := append(tagged, author...)
	if target.CategoryID != nil {
		ranked, err := s.rankIDs(ctx, *target.CategoryID)
		if err != nil {
			return nil, err
		}
		ids = append(ids, ranked...)
	}
	return ids, nil
}

func (s *Service) scoreCandidates(ctx context.Context, ids []int64, userID int64, excluded map[int64]bool,
	score func(videoInfo, []int64) float64) ([]candidate, error) {
	unique := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if !excluded[id] {
			unique[id] = struct{}{}
		}
	}
	ids = slices.Collect(maps.Keys(unique))
	if userID != 0 && len(ids) > 0 {
		members := make([]any, len(ids))
		for i, id := range ids {
			members[i] = id
		}
		blocked, err := s.store.redis.SMIsMember(ctx, dislikeKey(userID), members...).Result()
		if err != nil {
			return nil, err
		}
		allowed := ids[:0]
		for i, id := range ids {
			if !blocked[i] {
				allowed = append(allowed, id)
			}
		}
		ids = allowed
	}
	// 按候选 ID 批量读取公开状态、热度和标签。
	videos, err := s.store.videos(ctx, ids, true)
	if err != nil {
		return nil, err
	}
	ids = slices.Collect(maps.Keys(videos))
	hot, err := s.store.scores(ctx, ids)
	if err != nil {
		return nil, err
	}
	tags, err := s.store.tagsByVideo(ctx, ids)
	if err != nil {
		return nil, err
	}
	rows := make([]candidate, 0, len(videos))
	now := time.Now()
	for id, row := range videos {
		rows = append(rows, candidate{videoInfo: row, score: score(row, tags[id]) + math.Log1p(hotrank.Current(hot[id], now))})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].score == rows[j].score {
			return rows[i].ID > rows[j].ID
		}
		return rows[i].score > rows[j].score
	})
	return rows, nil
}

func (s *Service) preferUnwatched(ctx context.Context, userID int64, rows []candidate, size int) ([]candidate, error) {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	watched, err := s.store.recentWatch(ctx, userID, ids, time.Now().UTC().Add(-recentWatchWindow))
	if err != nil {
		return nil, err
	}
	fresh := make([]candidate, 0, len(rows))
	var recent []candidate
	for _, row := range rows {
		if watched[row.ID] {
			recent = append(recent, row)
		} else {
			fresh = append(fresh, row)
		}
	}
	if len(fresh) >= size {
		return fresh, nil
	}
	return append(fresh, recent...), nil
}

func diversify(rows []candidate, size int) []int64 {
	authors := make(map[int64]int)
	chosen := make([]int64, 0, size)
	var rest []int64
	for _, row := range rows {
		if authors[row.AuthorID] >= 2 {
			rest = append(rest, row.ID)
			continue
		}
		authors[row.AuthorID]++
		chosen = append(chosen, row.ID)
		if len(chosen) == size {
			return chosen
		}
	}
	return append(chosen, rest[:min(len(rest), size-len(chosen))]...)
}

func (s *Service) summaries(ctx context.Context, ids []int64) ([]video.Summary, error) {
	byID, err := s.videos.SummariesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	items := make([]video.Summary, 0, len(ids))
	for _, id := range ids {
		if row, ok := byID[id]; ok {
			items = append(items, row)
		}
	}
	return items, nil
}
