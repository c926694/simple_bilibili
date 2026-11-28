package recommend

import (
	"context"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/tx"
)

const videoInfoColumns = "id, author_id, category_id, published_at"

type Store struct {
	db    *sqlx.DB
	redis *redis.Client
}

func NewStore(db *sqlx.DB, cache *redis.Client) *Store {
	return &Store{db: db, redis: cache}
}

func (s *Store) selectIn(ctx context.Context, result any, query string, params ...any) error {
	query, args, err := sqlx.In(query, params...)
	if err != nil {
		return err
	}
	return s.db.SelectContext(ctx, result, s.db.Rebind(query), args...)
}

func (s *Store) videos(ctx context.Context, ids []int64, publishedOnly bool) (map[int64]videoInfo, error) {
	result := make(map[int64]videoInfo, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	query := "SELECT " + videoInfoColumns + " FROM video WHERE id IN (?)"
	if publishedOnly {
		query += " AND status = 3"
	}
	var rows []videoInfo
	if err := s.selectIn(ctx, &rows, query, ids); err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}

func (s *Store) tagsByVideo(ctx context.Context, ids []int64) (map[int64][]int64, error) {
	result := make(map[int64][]int64, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	var rows []struct {
		VideoID int64 `db:"video_id"`
		TagID   int64 `db:"tag_id"`
	}
	if err := s.selectIn(ctx, &rows, "SELECT video_id, tag_id FROM video_tag WHERE video_id IN (?)", ids); err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.VideoID] = append(result[row.VideoID], row.TagID)
	}
	return result, nil
}

func (s *Store) recentWithTags(ctx context.Context, tagIDs []int64, limit int) ([]int64, error) {
	if len(tagIDs) == 0 {
		return nil, nil
	}
	var ids []int64
	err := s.selectIn(ctx, &ids, `SELECT DISTINCT video_id FROM video_tag FORCE INDEX (idx_video_tag_reverse)
		WHERE tag_id IN (?) ORDER BY video_id DESC LIMIT ?`, tagIDs, limit)
	return ids, err
}

func (s *Store) latest(ctx context.Context, categoryID int32, authorID int64, limit int) ([]int64, error) {
	index := "idx_video_status_published"
	where := " WHERE status = 3"
	var args []any
	if categoryID != 0 {
		index = "idx_video_category_status_published"
		where += " AND category_id = ?"
		args = append(args, categoryID)
	}
	if authorID != 0 {
		index = "idx_video_author_status_published"
		where += " AND author_id = ?"
		args = append(args, authorID)
	}
	var ids []int64
	query := "SELECT id FROM video FORCE INDEX (" + index + ")" + where + " ORDER BY published_at DESC, id DESC LIMIT ?"
	err := s.db.SelectContext(ctx, &ids, query, append(args, limit)...)
	return ids, err
}

func (s *Store) recentWatch(ctx context.Context, userID int64, ids []int64, since time.Time) (map[int64]bool, error) {
	result := make(map[int64]bool)
	if len(ids) == 0 {
		return result, nil
	}
	var rows []int64
	err := s.selectIn(ctx, &rows, "SELECT video_id FROM watch_history WHERE user_id = ? AND video_id IN (?) AND watched_at >= ?", userID, ids, since)
	if err != nil {
		return nil, err
	}
	for _, id := range rows {
		result[id] = true
	}
	return result, nil
}

func (s *Store) scores(ctx context.Context, ids []int64) (map[int64]float64, error) {
	result := make(map[int64]float64, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	var rows []rankedVideo
	if err := s.selectIn(ctx, &rows, "SELECT video_id, hot_score FROM video_stat WHERE video_id IN (?)", ids); err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row.Score
	}
	return result, nil
}

func (s *Store) rankBatch(ctx context.Context, after *rankedVideo) ([]rankedVideo, error) {
	query := "SELECT video_id, hot_score FROM video_stat FORCE INDEX (idx_video_stat_hot)"
	var args []any
	if after != nil {
		query += " WHERE (hot_score < ? OR (hot_score = ? AND video_id < ?))"
		args = append(args, after.Score, after.Score, after.ID)
	}
	var rows []rankedVideo
	err := s.db.SelectContext(ctx, &rows, query+" ORDER BY hot_score DESC, video_id DESC LIMIT 128", args...)
	return rows, err
}

func (s *Store) publishedBatch(ctx context.Context, after int64) ([]videoInfo, error) {
	var rows []videoInfo
	err := s.db.SelectContext(ctx, &rows, "SELECT "+videoInfoColumns+" FROM video WHERE status = 3 AND id > ? ORDER BY id LIMIT 500", after)
	return rows, err
}

func (s *Store) signals(ctx context.Context, ids []int64) (map[int64]statSignals, error) {
	var rows []statSignals
	if err := s.selectIn(ctx, &rows, `SELECT video_id, play_count, danmaku_count, like_count, coin_count, favorite_count, share_count, comment_count
		FROM video_stat WHERE video_id IN (?)`, ids); err != nil {
		return nil, err
	}
	result := make(map[int64]statSignals, len(rows))
	for _, row := range rows {
		result[row.VideoID] = row
	}
	return result, nil
}

func (s *Store) writeScores(ctx context.Context, scores []rankedVideo) error {
	var query strings.Builder
	query.WriteString("UPDATE video_stat SET hot_score = CASE video_id")
	ids := make([]int64, 0, len(scores))
	args := make([]any, 0, len(scores)*2+1)
	for _, row := range scores {
		query.WriteString(" WHEN ? THEN ?")
		args = append(args, row.ID, row.Score)
		ids = append(ids, row.ID)
	}
	query.WriteString(" END WHERE video_id IN (?)")
	sql, args, err := sqlx.In(query.String(), append(args, ids)...)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, s.db.Rebind(sql), args...)
	return err
}

func (s *Store) inTransaction(ctx context.Context, run func(context.Context) error) error {
	return tx.WithTx(ctx, s.db, run)
}

func (s *Store) insertBehaviors(ctx context.Context, batch []mq.UserBehaviorEvent) ([]mq.UserBehaviorEvent, error) {
	added := make([]mq.UserBehaviorEvent, 0, len(batch))
	conn := tx.Executor(ctx, s.db)
	for _, event := range batch {
		// MySQL 的批量受影响行数无法指出哪些行为重复，需要逐条读取结果。
		result, err := conn.ExecContext(ctx, `INSERT IGNORE INTO user_video_behavior
			(id, user_id, video_id, behavior_type, weight, created_at) VALUES (?,?,?,?,?,?)`,
			event.ID, event.UserID, event.VideoID, event.BehaviorType, event.Weight, event.CreatedAt)
		if err != nil {
			return nil, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n == 1 {
			added = append(added, event)
		}
	}
	return added, nil
}

func (s *Store) banners(ctx context.Context) ([]Banner, error) {
	rows := []Banner{}
	err := s.db.SelectContext(ctx, &rows, `SELECT id, title, image_url, link_url, sort_order FROM home_banner
		WHERE status = 1 AND (starts_at IS NULL OR starts_at <= NOW()) AND (ends_at IS NULL OR ends_at >= NOW())
		ORDER BY sort_order, id`)
	return rows, err
}
