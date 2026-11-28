package user

import (
	"context"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/tx"
)

const socialColumns = "id, following_count, follower_count, status"

func (s *Store) socialAccount(ctx context.Context, id int64) (SocialAccount, error) {
	var row SocialAccount
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &row, "SELECT "+socialColumns+" FROM user WHERE id = ?", id)
	return row, err
}

func (s *Store) socialAccounts(ctx context.Context, ids []int64) ([]SocialAccount, error) {
	rows := make([]SocialAccount, 0, len(ids))
	for start := 0; start < len(ids); start += 500 {
		query, args, err := sqlx.In("SELECT "+socialColumns+" FROM user WHERE id IN (?)", ids[start:min(start+500, len(ids))])
		if err != nil {
			return nil, err
		}
		var batch []SocialAccount
		if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &batch, s.db.Rebind(query), args...); err != nil {
			return nil, err
		}
		rows = append(rows, batch...)
	}
	return rows, nil
}

func (s *Store) changeFollowCounts(ctx context.Context, source, target int64, delta int) error {
	conn := tx.Executor(ctx, s.db)
	const following = "UPDATE user SET following_count = GREATEST(following_count + ?, 0) WHERE id = ?"
	const followers = "UPDATE user SET follower_count = GREATEST(follower_count + ?, 0) WHERE id = ?"
	first, second := following, followers
	if source > target {
		first, second = followers, following
	}
	// 互相关注的两个请求按相同的用户 ID 顺序更新。
	if _, err := conn.ExecContext(ctx, first, delta, min(source, target)); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, second, delta, max(source, target))
	return err
}

func (s *Store) publicProfilesByIDs(ctx context.Context, ids []int64) ([]PublicProfile, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In("SELECT "+publicProfileColumns+" FROM user WHERE id IN (?)", ids)
	if err != nil {
		return nil, err
	}
	var rows []PublicProfile
	err = sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, s.db.Rebind(query), args...)
	return rows, err
}
