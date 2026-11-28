package comment

import (
	"context"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/tx"
)

func (s *Service) VideoIDsByCommentIDs(ctx context.Context, ids []int64) (map[int64]int64, error) {
	result := make(map[int64]int64, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	query, args, err := sqlx.In("SELECT id, video_id FROM comment WHERE id IN (?)", ids)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID      int64
		VideoID int64 `db:"video_id"`
	}
	if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.store.db), &rows, s.store.db.Rebind(query), args...); err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row.VideoID
	}
	return result, nil
}
