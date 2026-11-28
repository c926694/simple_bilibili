package social

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/tx"
)

func (s *Store) insertFollow(ctx context.Context, id, viewer, target int64, createdAt time.Time) (int, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx,
		"INSERT IGNORE INTO user_follow (id,follower_id,followee_id,created_at) VALUES (?,?,?,?)", id, viewer, target, createdAt)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	return int(n), err
}

func (s *Store) deleteFollow(ctx context.Context, viewer, target int64) (int, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx, "DELETE FROM user_follow WHERE follower_id = ? AND followee_id = ?", viewer, target)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	return int(n), err
}

func (s *Store) followRelations(ctx context.Context, viewer int64, ids []int64) ([]followRow, error) {
	query, args, err := sqlx.In("SELECT follower_id, followee_id FROM user_follow WHERE (follower_id = ? AND followee_id IN (?)) OR (followee_id = ? AND follower_id IN (?))",
		viewer, ids, viewer, ids)
	if err != nil {
		return nil, err
	}
	var rows []followRow
	err = sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, s.db.Rebind(query), args...)
	return rows, err
}

func (s *Store) followerBatch(ctx context.Context, target int64, after *position, size int) ([]followRow, error) {
	where, args := seek(" WHERE followee_id = ?", "created_at", "id", []any{target}, after)
	var rows []followRow
	err := s.db.SelectContext(ctx, &rows, "SELECT id, follower_id, created_at FROM user_follow"+
		where+" ORDER BY created_at DESC, id DESC LIMIT ?", append(args, size)...)
	return rows, err
}

func (s *Store) listFollows(ctx context.Context, target int64, followers bool, p cursorPage) ([]followRow, int64, error) {
	column, index := "follower_id", "idx_user_follow_following"
	if followers {
		column, index = "followee_id", "idx_user_follow_followers"
	}
	var total int64
	if err := s.db.GetContext(ctx, &total, "SELECT COUNT(*) FROM user_follow WHERE "+column+" = ?", target); err != nil {
		return nil, 0, err
	}
	where, args := seek(" WHERE "+column+" = ?", "created_at", "id", []any{target}, p.After)
	var rows []followRow
	err := s.db.SelectContext(ctx, &rows, "SELECT id, follower_id, followee_id, created_at FROM user_follow FORCE INDEX ("+index+")"+
		where+" ORDER BY created_at DESC, id DESC LIMIT ?", append(args, p.Size+1)...)
	return rows, total, err
}

func (s *Store) followingIDs(ctx context.Context, viewer int64) ([]int64, error) {
	var ids []int64
	err := s.db.SelectContext(ctx, &ids, "SELECT followee_id FROM user_follow WHERE follower_id = ?", viewer)
	return ids, err
}
