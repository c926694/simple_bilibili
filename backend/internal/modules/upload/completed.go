package upload

import (
	"context"

	"simple_bilibili/backend/internal/pkg/errcode"
)

type CompletedTask struct {
	ObjectKey string `db:"object_key"`
	FileName  string `db:"file_name"`
	FileSize  int64  `db:"file_size"`
	FileHash  string `db:"file_hash"`
}

func (s *Service) GetCompletedTasks(ctx context.Context, userID int64, ids []int64) (map[int64]CompletedTask, error) {
	result := make(map[int64]CompletedTask, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := s.store.tasksByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.UserID != userID {
			return nil, errcode.Forbidden
		}
		if row.Status != statusCompleted {
			return nil, errcode.InvalidUploadState
		}
		result[row.ID] = CompletedTask{row.ObjectKey, row.FileName, row.FileSize, row.FileHash}
	}
	for _, id := range ids {
		if _, ok := result[id]; !ok {
			return nil, errcode.UploadNotFound
		}
	}
	return result, nil
}
