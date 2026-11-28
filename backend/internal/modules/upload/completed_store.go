package upload

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/tx"
)

func (s *Store) tasksByIDs(ctx context.Context, ids []int64) ([]task, error) {
	query, args, err := sqlx.In("SELECT "+taskColumns+" FROM upload_task WHERE id IN (?)", ids)
	if err != nil {
		return nil, fmt.Errorf("构造上传任务批量查询: %w", err)
	}
	var rows []task
	if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, s.db.Rebind(query), args...); err != nil {
		return nil, fmt.Errorf("批量读取上传任务: %w", err)
	}
	return rows, nil
}
