package social

import (
	"context"
	"log/slog"

	"simple_bilibili/backend/internal/infra/minio"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/modules/comment"
	"simple_bilibili/backend/internal/modules/user"
	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/pkg/snowflake"
)

type Service struct {
	store     *Store
	users     *user.Service
	videos    *video.Service
	comments  *comment.Service
	objects   *minio.Client
	producer  *rocketmq.Producer
	ids       *snowflake.Generator
	logger    *slog.Logger
	threshold int
	wake      chan struct{}
}

func NewService(users *user.Service, videos *video.Service, comments *comment.Service, store *Store, objects *minio.Client, producer *rocketmq.Producer,
	ids *snowflake.Generator, logger *slog.Logger, threshold int) *Service {
	return &Service{users: users, videos: videos, comments: comments, store: store, objects: objects, producer: producer, ids: ids, logger: logger, threshold: threshold, wake: make(chan struct{}, 1)}
}

func (s *Service) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

type cursorPage struct {
	Size  int
	Scope string
	After *position
}

func (p cursorPage) more(items int) bool { return items > p.Size }

func (s *Service) summaries(ctx context.Context, ids []int64) (map[int64]user.PublicSummary, error) {
	result := make(map[int64]user.PublicSummary, len(ids))
	for i := 0; i < len(ids); i += 500 {
		rows, err := s.users.PublicSummariesByIDs(ctx, ids[i:min(i+500, len(ids))])
		if err != nil {
			return nil, err
		}
		for id, item := range rows {
			result[id] = item
		}
	}
	return result, nil
}
