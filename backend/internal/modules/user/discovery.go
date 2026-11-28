package user

import (
	"context"
	"simple_bilibili/backend/internal/pkg/search"
)

type PublicSummary struct {
	ID        int64  `db:"id" json:"id,string"`
	Username  string `db:"username" json:"username"`
	Nickname  string `db:"nickname" json:"nickname"`
	AvatarURL string `db:"avatar_url" json:"avatar_url"`
}

type PublicProfile = publicProfileResponse

func (s *Service) PublicSummariesByIDs(ctx context.Context, ids []int64) (map[int64]PublicSummary, error) {
	result := make(map[int64]PublicSummary, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := s.store.summariesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}

func (s *Service) SearchPublicUsers(ctx context.Context, keyword string, offset int64, limit int) ([]PublicProfile, int64, error) {
	return s.store.searchPublicUsers(ctx, search.ContainsPattern(keyword), offset, limit)
}
