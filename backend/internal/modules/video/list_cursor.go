package video

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/pagination"
	"simple_bilibili/backend/internal/pkg/tx"
)

// 已发布的旧记录若缺少发布时间，按 MySQL 降序规则放在有时间的记录之后。
const unpublishedTimeNS = math.MinInt64
const rankBatchSize = 64

func (f listFilter) unfilteredPublic() bool {
	return !f.Mine && f.CategoryID == 0 && f.AuthorID == 0 && f.Keyword == ""
}

func (s *Service) scanRankedVideos(ctx context.Context, f listFilter) ([]video, int64, error) {
	where, args := filterSQL(f)
	total, err := s.store.countVideos(ctx, where, args)
	if err != nil {
		return nil, 0, err
	}
	found := make([]video, 0, f.Size+1)
	position := f.Cursor
	for len(found) < f.Size+1 {
		stats, err := s.store.rankBatch(ctx, f.Sort, position)
		if err != nil {
			return nil, 0, err
		}
		if len(stats) == 0 {
			break
		}
		ids := make([]int64, 0, len(stats))
		byVideoID := make(map[int64]statistic, len(stats))
		for _, stat := range stats {
			ids = append(ids, stat.VideoID)
			byVideoID[stat.VideoID] = stat
		}
		// 统计索引也包含未发布的视频，查回稿件后再纳入可见条目。
		rows, err := s.orderedVideos(ctx, ids, false)
		if err != nil {
			return nil, 0, err
		}
		for _, row := range rows[:min(len(rows), f.Size+1-len(found))] {
			row.rank = byVideoID[row.ID]
			found = append(found, row)
		}
		if len(stats) < rankBatchSize {
			break
		}
		// 用扫描到的末条统计记录推进；该记录可能没有进入公开列表。
		last := stats[len(stats)-1]
		next := statCursor(f.Sort, f.scope(), last.VideoID, last)
		position = &next
	}
	return found, total, nil
}

func (s *Service) rankedVideos(ctx context.Context, f listFilter) ([]video, int64, error) {
	ids, err := s.store.matchingIDs(ctx, f)
	if err != nil {
		return nil, 0, err
	}
	total := int64(len(ids))
	stats := make(map[int64]statistic, len(ids))
	for start := 0; start < len(ids); start += 1000 {
		rows, err := s.store.statsByIDs(ctx, ids[start:min(start+1000, len(ids))])
		if err != nil {
			return nil, 0, err
		}
		for _, row := range rows {
			stats[row.VideoID] = row
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		order := compareStats(f.Sort, stats[ids[i]], stats[ids[j]])
		if order == 0 {
			return ids[i] > ids[j]
		}
		return order > 0
	})
	if cursor := f.Cursor; cursor != nil {
		// 根据排序值和视频 ID 找到严格位于游标之后的第一条记录。
		boundary := statistic{}
		switch f.Sort {
		case pagination.Play:
			boundary.PlayCount = *cursor.Count
		case pagination.Danmaku:
			boundary.DanmakuCount = *cursor.Count
		case pagination.Hot:
			boundary.HotScore = *cursor.Score
		}
		start := sort.Search(len(ids), func(i int) bool {
			order := compareStats(f.Sort, stats[ids[i]], boundary)
			return order < 0 || (order == 0 && ids[i] < cursor.ID)
		})
		ids = ids[start:]
	}
	rows, err := s.orderedVideos(ctx, ids[:min(len(ids), f.Size+1)], f.Mine)
	for i := range rows {
		rows[i].rank = stats[rows[i].ID]
	}
	return rows, total, err
}

func (s *Service) orderedVideos(ctx context.Context, ids []int64, mine bool) ([]video, error) {
	rows, err := s.store.listByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]video, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	result := make([]video, 0, len(ids))
	for _, id := range ids {
		if row, ok := byID[id]; ok && (mine || row.Status == statusPublished) {
			result = append(result, row)
		}
	}
	return result, nil
}

func compareStats(order string, left, right statistic) int {
	switch order {
	case pagination.Play:
		return cmp.Compare(left.PlayCount, right.PlayCount)
	case pagination.Danmaku:
		return cmp.Compare(left.DanmakuCount, right.DanmakuCount)
	default:
		return cmp.Compare(left.HotScore, right.HotScore)
	}
}

func pageCursor(f listFilter, item video) pagination.VideoCursor {
	if f.Sort != pagination.Latest {
		return statCursor(f.Sort, f.scope(), item.ID, item.rank)
	}
	stamp := int64(unpublishedTimeNS)
	if f.Mine {
		stamp = item.CreatedAt.UnixNano()
	} else if item.PublishedAt != nil {
		stamp = item.PublishedAt.UnixNano()
	}
	return pagination.VideoCursor{Sort: f.Sort, Scope: f.scope(), ID: item.ID, TimeNS: &stamp}
}

func statCursor(order, scope string, id int64, stat statistic) pagination.VideoCursor {
	cursor := pagination.VideoCursor{Sort: order, Scope: scope, ID: id}
	switch order {
	case pagination.Play:
		cursor.Count = &stat.PlayCount
	case pagination.Danmaku:
		cursor.Count = &stat.DanmakuCount
	case pagination.Hot:
		cursor.Score = &stat.HotScore
	}
	return cursor
}

func (s *Store) rankBatch(ctx context.Context, order string, position *pagination.VideoCursor) ([]statistic, error) {
	var metric, index string
	switch order {
	case pagination.Play:
		metric, index = "play_count", "idx_video_stat_play"
	case pagination.Danmaku:
		metric, index = "danmaku_count", "idx_video_stat_danmaku"
	case pagination.Hot:
		metric, index = "hot_score", "idx_video_stat_hot"
	default:
		return nil, fmt.Errorf("无效的视频统计排序 %q", order)
	}
	query := "SELECT video_id, " + metric + " FROM video_stat FORCE INDEX (" + index + ")"
	var args []any
	if position != nil {
		var value any
		if order == pagination.Hot {
			value = *position.Score
		} else {
			value = *position.Count
		}
		query += " WHERE (" + metric + " < ? OR (" + metric + " = ? AND video_id < ?))"
		args = append(args, value, value, position.ID)
	}
	query += " ORDER BY " + metric + " DESC, video_id DESC LIMIT ?"
	var rows []statistic
	if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, query, append(args, rankBatchSize)...); err != nil {
		return nil, fmt.Errorf("读取视频统计索引: %w", err)
	}
	return rows, nil
}
