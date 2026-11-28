package user

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/tx"
)

type SocialAccount struct {
	ID        int64 `db:"id"`
	Following int64 `db:"following_count"`
	Followers int64 `db:"follower_count"`
	Status    uint8 `db:"status"`
}

const socialColumns = "id, following_count, follower_count, status"

func (s *Service) SocialAccount(ctx context.Context, id int64) (SocialAccount, error) {
	var row SocialAccount
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.store.db), &row, "SELECT "+socialColumns+" FROM user WHERE id = ?", id)
	if errors.Is(err, sql.ErrNoRows) {
		return row, errcode.UserNotFound
	}
	return row, err
}

func (s *Service) SocialAccounts(ctx context.Context, ids []int64) (map[int64]SocialAccount, error) {
	result := make(map[int64]SocialAccount, len(ids))
	for i := 0; i < len(ids); i += 500 {
		query, args, err := sqlx.In("SELECT "+socialColumns+" FROM user WHERE id IN (?)", ids[i:min(i+500, len(ids))])
		if err != nil {
			return nil, err
		}
		var rows []SocialAccount
		if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.store.db), &rows, s.store.db.Rebind(query), args...); err != nil {
			return nil, err
		}
		for _, row := range rows {
			result[row.ID] = row
		}
	}
	return result, nil
}

func (s *Service) ChangeFollowCounts(ctx context.Context, source, target int64, delta int) error {
	conn := tx.Executor(ctx, s.store.db)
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

func (s *Service) PublicProfilesByIDs(ctx context.Context, ids []int64) (map[int64]PublicProfile, error) {
	result := make(map[int64]PublicProfile, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	q, args, err := sqlx.In("SELECT "+publicProfileColumns+" FROM user WHERE id IN (?)", ids)
	if err != nil {
		return nil, err
	}
	var rows []PublicProfile
	if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.store.db), &rows, s.store.db.Rebind(q), args...); err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}
