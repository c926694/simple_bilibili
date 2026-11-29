package video

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/pagination"
	"simple_bilibili/backend/internal/pkg/search"
	"simple_bilibili/backend/internal/pkg/tx"
)

const videoColumns = "id, bv_id, author_id, category_id, title, COALESCE(description, '') AS description, cover_url, cover_thumb_url, duration_sec, status, published_at, scheduled_publish_at, created_at"
const statColumns = "video_id, play_count, danmaku_count, like_count, coin_count, favorite_count, share_count, comment_count, hot_score"
const partColumns = "id, video_id, part_index, title, duration_sec, raw_object_key, hls_master_url, hls_1080p_url, hls_720p_url, hls_480p_url, hls_360p_url, transcode_status, transcode_job_id, transcode_attempt, transcode_dispatch_at, transcode_lease_until"

func (s *Store) inTransaction(ctx context.Context, run func(context.Context) error) error {
	return tx.WithTx(ctx, s.db, run)
}

func (s *Store) categories(ctx context.Context) ([]categoryListing, error) {
	rows := []categoryListing{}
	err := s.db.SelectContext(ctx, &rows, "SELECT id, name, sort_order FROM category WHERE status = 1 ORDER BY sort_order, id")
	return rows, err
}

func (s *Store) categoryEnabled(ctx context.Context, id int32) (bool, error) {
	var enabled bool
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &enabled, "SELECT EXISTS(SELECT 1 FROM category WHERE id = ? AND status = 1)", id)
	return enabled, err
}

func (s *Store) byCode(ctx context.Context, code string, lock bool) (video, error) {
	query := "SELECT " + videoColumns + " FROM video WHERE bv_id = ?"
	if lock {
		query += " FOR UPDATE"
	}
	var row video
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &row, query, code)
	return row, err
}

func (s *Store) byID(ctx context.Context, id int64, lock bool) (video, error) {
	query := "SELECT " + videoColumns + " FROM video WHERE id = ?"
	if lock {
		query += " FOR UPDATE"
	}
	var row video
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &row, query, id)
	return row, err
}

func filterSQL(f listFilter) (string, []any) {
	where := " FROM video WHERE "
	var args []any
	switch {
	case !f.Mine:
		where += "status = ?"
		args = append(args, statusPublished)
	case f.Status != nil:
		where += "status = ?"
		args = append(args, *f.Status)
	default:
		where += "status <> ?"
		args = append(args, statusWithdrawn)
	}
	if f.AuthorID != 0 {
		where += " AND author_id = ?"
		args = append(args, f.AuthorID)
	}
	if f.CategoryID != 0 {
		where += " AND category_id = ?"
		args = append(args, f.CategoryID)
	}
	if f.Keyword != "" {
		where += " AND title LIKE ? ESCAPE '!'"
		args = append(args, search.ContainsPattern(f.Keyword))
	}
	return where, args
}

func (s *Store) countVideos(ctx context.Context, where string, args []any) (int64, error) {
	var total int64
	if err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &total, "SELECT COUNT(*)"+where, args...); err != nil {
		return 0, fmt.Errorf("统计视频列表: %w", err)
	}
	return total, nil
}

func (s *Store) latest(ctx context.Context, f listFilter) ([]video, int64, error) {
	where, args := filterSQL(f)
	total, err := s.countVideos(ctx, where, args)
	if err != nil {
		return nil, 0, err
	}
	column := "published_at"
	if f.Mine {
		column = "created_at"
	}
	if cursor := f.Cursor; cursor != nil {
		if !f.Mine && *cursor.TimeNS == unpublishedTimeNS {
			where += " AND published_at IS NULL AND id < ?"
			args = append(args, cursor.ID)
		} else {
			at := time.Unix(0, *cursor.TimeNS).UTC()
			where += " AND (" + column + " < ? OR (" + column + " = ? AND id < ?)"
			if !f.Mine {
				where += " OR published_at IS NULL"
			}
			where += ")"
			args = append(args, at, at, cursor.ID)
		}
	}
	rows := []video{}
	query := "SELECT " + videoColumns + where + " ORDER BY " + column + " DESC, id DESC LIMIT ?"
	if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, query, append(args, f.Size+1)...); err != nil {
		return nil, 0, fmt.Errorf("读取视频列表: %w", err)
	}
	return rows, total, nil
}

func (s *Store) matchingIDs(ctx context.Context, f listFilter) ([]int64, error) {
	where, args := filterSQL(f)
	var ids []int64
	err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &ids, "SELECT id"+where, args...)
	return ids, err
}

func (s *Store) listByIDs(ctx context.Context, ids []int64) ([]video, error) {
	rows := []video{}
	err := s.selectByIDs(ctx, &rows, "SELECT "+videoColumns+" FROM video WHERE id IN (?)", ids)
	return rows, err
}

func (s *Store) videoCodesByIDs(ctx context.Context, ids []int64) ([]video, error) {
	var rows []video
	err := s.selectByIDs(ctx, &rows, "SELECT id,bv_id FROM video WHERE id IN (?)", ids)
	return rows, err
}

func (s *Store) categoriesByIDs(ctx context.Context, ids []int64) ([]Category, error) {
	rows := []Category{}
	err := s.selectByIDs(ctx, &rows, "SELECT id, name FROM category WHERE id IN (?)", ids)
	return rows, err
}

func (s *Store) statsByIDs(ctx context.Context, ids []int64) ([]statistic, error) {
	rows := []statistic{}
	err := s.selectByIDs(ctx, &rows, "SELECT "+statColumns+" FROM video_stat WHERE video_id IN (?)", ids)
	return rows, err
}

func (s *Store) partsByVideoIDs(ctx context.Context, ids []int64) ([]part, error) {
	rows := []part{}
	err := s.selectByIDs(ctx, &rows, "SELECT "+partColumns+" FROM video_part WHERE video_id IN (?) ORDER BY video_id, part_index", ids)
	return rows, err
}

func (s *Store) partSummaries(ctx context.Context, ids []int64) ([]PartSummary, error) {
	var rows []PartSummary
	err := s.selectByIDs(ctx, &rows, "SELECT id, video_id, part_index, title, duration_sec FROM video_part WHERE id IN (?)", ids)
	return rows, err
}

func (s *Store) notificationVideos(ctx context.Context, ids []int64) ([]NotificationVideo, error) {
	var rows []NotificationVideo
	err := s.selectByIDs(ctx, &rows, "SELECT id, bv_id, title, cover_url FROM video WHERE id IN (?)", ids)
	return rows, err
}

type videoTagLink struct {
	VideoID int64 `db:"video_id"`
	TagID   int64 `db:"tag_id"`
}

type tagRow struct {
	ID   int64
	Name string
}

func (s *Store) tagLinks(ctx context.Context, videoIDs []int64) ([]videoTagLink, error) {
	var links []videoTagLink
	err := s.selectByIDs(ctx, &links, "SELECT video_id, tag_id FROM video_tag WHERE video_id IN (?) ORDER BY video_id, id", videoIDs)
	return links, err
}

func (s *Store) tagsByIDs(ctx context.Context, ids []int64) ([]tagRow, error) {
	var rows []tagRow
	err := s.selectByIDs(ctx, &rows, "SELECT id, name FROM tag WHERE id IN (?)", ids)
	return rows, err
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

func (s *Store) selectByIDs(ctx context.Context, dst any, query string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	query, args, err := sqlx.In(query, ids)
	if err != nil {
		return fmt.Errorf("构造视频模块批量查询: %w", err)
	}
	if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), dst, s.db.Rebind(query), args...); err != nil {
		return fmt.Errorf("执行视频模块批量查询: %w", err)
	}
	return nil
}
