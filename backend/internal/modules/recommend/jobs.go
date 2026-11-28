package recommend

import (
	"context"
	"math"
	"sort"
	"time"
)

func (s *Service) RunRefresh(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.RefreshHotScores(ctx); err != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "刷新视频热度和排行榜", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) RefreshHotScores(ctx context.Context) (err error) {
	start := time.Now()
	defer func() { s.metrics.RecordHotRefresh(time.Since(start), err) }()
	now := start.UTC()
	categories, err := s.videos.Categories(ctx)
	if err != nil {
		return err
	}
	leaders := make(map[int32][]rankedVideo, len(categories)+1)
	leaders[0] = nil
	for _, category := range categories {
		leaders[category.ID] = nil
	}
	var after int64
	for {
		rows, err := s.store.publishedBatch(ctx, after)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		// 每批先读视频 ID，再取统计和计算热度。
		scores, err := s.refreshScoreBatch(ctx, rows, now)
		if err != nil {
			return err
		}
		for i, score := range scores {
			leaders[0] = append(leaders[0], score)
			if id := rows[i].CategoryID; id != nil {
				if ranked, enabled := leaders[*id]; enabled {
					leaders[*id] = append(ranked, score)
				}
			}
		}
		// 只保留各榜单可展示的条目，避免累计全部稿件。
		for id, ranked := range leaders {
			sortRanked(ranked)
			leaders[id] = ranked[:min(len(ranked), rankCapacity(id))]
		}
		after = rows[len(rows)-1].ID
	}
	return s.saveRanks(ctx, leaders, time.Now().UTC())
}

func (s *Service) refreshScoreBatch(ctx context.Context, rows []videoInfo, now time.Time) ([]rankedVideo, error) {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	signals, err := s.store.signals(ctx, ids)
	if err != nil {
		return nil, err
	}
	scores := make([]rankedVideo, 0, len(rows))
	for _, row := range rows {
		stat := signals[row.ID]
		var ageHours float64
		if row.PublishedAt != nil {
			ageHours = max(0, now.Sub(*row.PublishedAt).Hours())
		}
		score := float64(stat.Play) + float64(stat.Danmaku)*2 + float64(stat.Like)*4 + float64(stat.Coin)*6 +
			float64(stat.Favorite)*5 + float64(stat.Share)*4 + float64(stat.Comment)*3
		scores = append(scores, rankedVideo{ID: row.ID, Score: score / math.Pow(ageHours+2, 1.5)})
	}
	return scores, s.store.writeScores(ctx, scores)
}

func sortRanked(rows []rankedVideo) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Score == rows[j].Score {
			return rows[i].ID > rows[j].ID
		}
		return rows[i].Score > rows[j].Score
	})
}
