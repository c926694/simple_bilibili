package user

import (
	"context"
	"database/sql"
	"errors"

	"simple_bilibili/backend/internal/pkg/errcode"
)

type SocialAccount struct {
	ID        int64 `db:"id"`
	Following int64 `db:"following_count"`
	Followers int64 `db:"follower_count"`
	Status    uint8 `db:"status"`
}

func (s *Service) SocialAccount(ctx context.Context, id int64) (SocialAccount, error) {
	row, err := s.store.socialAccount(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return row, errcode.UserNotFound
	}
	return row, err
}

func (s *Service) SocialAccounts(ctx context.Context, ids []int64) (map[int64]SocialAccount, error) {
	result := make(map[int64]SocialAccount, len(ids))
	rows, err := s.store.socialAccounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}

func (s *Service) ChangeFollowCounts(ctx context.Context, source, target int64, delta int) error {
	return s.store.changeFollowCounts(ctx, source, target, delta)
}

func (s *Service) PublicProfilesByIDs(ctx context.Context, ids []int64) (map[int64]PublicProfile, error) {
	result := make(map[int64]PublicProfile, len(ids))
	rows, err := s.store.publicProfilesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}
