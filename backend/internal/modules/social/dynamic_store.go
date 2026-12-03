package social

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/tx"
)

const dynamicColumns = "id, user_id, dynamic_type, video_id, COALESCE(content,'') AS content, image_urls, created_at"

func (s *Store) deleteDynamic(ctx context.Context, id int64) (bool, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx, "DELETE FROM dynamic_post WHERE id = ?", id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *Store) deleteInboxEntries(ctx context.Context, id int64) error {
	return s.exec(ctx, "DELETE FROM dynamic_inbox WHERE dynamic_id = ?", id)
}

func (s *Store) countTextPosts(ctx context.Context, owner int64) (int64, error) {
	var total int64
	err := s.db.GetContext(ctx, &total, "SELECT COUNT(*) FROM dynamic_post WHERE user_id = ? AND dynamic_type = 2", owner)
	return total, err
}

func (s *Store) postedVideoIDs(ctx context.Context, owner int64) ([]int64, error) {
	var ids []int64
	err := s.db.SelectContext(ctx, &ids, "SELECT video_id FROM dynamic_post WHERE user_id = ? AND dynamic_type = 1 AND video_id IS NOT NULL", owner)
	return ids, err
}

func (s *Store) recordVideoPublication(ctx context.Context, videoID int64) (bool, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx, "INSERT IGNORE INTO social_video_publication (video_id) VALUES (?)", videoID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *Store) dynamicIDByVideo(ctx context.Context, videoID int64) (int64, error) {
	var id int64
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &id, "SELECT id FROM dynamic_post WHERE video_id = ?", videoID)
	return id, err
}

func (s *Store) insertDynamic(ctx context.Context, row dynamicRow) error {
	_, err := tx.Executor(ctx, s.db).ExecContext(ctx, `INSERT INTO dynamic_post (id,user_id,dynamic_type,video_id,content,image_urls,created_at)
 VALUES (?,?,?,?,?,?,?)`, row.ID, row.UserID, row.Kind, row.VideoID, row.Content, row.Images, row.CreatedAt)
	return err
}

func (s *Store) dynamic(ctx context.Context, id int64) (dynamicRow, error) {
	var row dynamicRow
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &row, "SELECT "+dynamicColumns+" FROM dynamic_post WHERE id = ?", id)
	if errors.Is(err, sql.ErrNoRows) {
		return row, errcode.DynamicNotFound
	}
	return row, err
}

func (s *Store) insertInbox(ctx context.Context, row dynamicRow, receivers []int64) error {
	if len(receivers) == 0 {
		return nil
	}
	query := "INSERT IGNORE INTO dynamic_inbox (receiver_id,dynamic_id,author_id,dynamic_type,video_id,published_at) VALUES " +
		strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?),", len(receivers)), ",")
	args := make([]any, 0, len(receivers)*6)
	for _, id := range receivers {
		args = append(args, id, row.ID, row.UserID, row.Kind, row.VideoID, row.CreatedAt)
	}
	return s.exec(ctx, query, args...)
}

func (s *Store) postBatch(ctx context.Context, authors []int64, kind uint8, after *position) ([]dynamicRow, error) {
	if len(authors) == 0 {
		return nil, nil
	}
	where, args := seek(" WHERE user_id IN (?)", "created_at", "id", []any{authors}, after)
	if kind != 0 {
		where += " AND dynamic_type = ?"
		args = append(args, kind)
	}
	query, args, err := sqlx.In("SELECT "+dynamicColumns+" FROM dynamic_post FORCE INDEX (idx_dynamic_post_user_time)"+
		where+" ORDER BY created_at DESC, id DESC LIMIT 64", args...)
	if err != nil {
		return nil, err
	}
	var rows []dynamicRow
	err = s.db.SelectContext(ctx, &rows, s.db.Rebind(query), args...)
	return rows, err
}

func (s *Store) inboxBatch(ctx context.Context, viewer, author int64, kind uint8, after *position) ([]inboxRow, error) {
	where, args := seek(" WHERE receiver_id = ?", "published_at", "dynamic_id", []any{viewer}, after)
	if author != 0 {
		where += " AND author_id = ?"
		args = append(args, author)
	}
	if kind != 0 {
		where += " AND dynamic_type = ?"
		args = append(args, kind)
	}
	var entries []inboxRow
	err := s.db.SelectContext(ctx, &entries,
		"SELECT dynamic_id AS id, published_at AS created_at, author_id, dynamic_type, video_id FROM dynamic_inbox"+
			where+" ORDER BY published_at DESC, dynamic_id DESC LIMIT 64", args...)
	return entries, err
}

func (s *Store) dynamicsByIDs(ctx context.Context, ids []int64) ([]dynamicRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In("SELECT "+dynamicColumns+" FROM dynamic_post WHERE id IN (?)", ids)
	if err != nil {
		return nil, err
	}
	var rows []dynamicRow
	err = sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, s.db.Rebind(query), args...)
	return rows, err
}
