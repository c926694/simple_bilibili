package video

import (
	"context"
	"database/sql"
	"errors"

	"simple_bilibili/backend/internal/pkg/errcode"
)

type CommentVideo struct {
	ID        int64
	AuthorID  int64
	Published bool
}

func (s *Service) CommentVideoByID(ctx context.Context, id int64, lock bool) (CommentVideo, error) {
	row, err := s.store.byID(ctx, id, lock)
	if errors.Is(err, sql.ErrNoRows) {
		return CommentVideo{}, errcode.VideoNotFound
	}
	if err != nil {
		return CommentVideo{}, err
	}
	return CommentVideo{ID: row.ID, AuthorID: row.AuthorID, Published: row.Status == statusPublished}, nil
}
