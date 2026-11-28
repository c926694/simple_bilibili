package comment

import (
	"context"
	"strconv"
	"time"

	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/mq"
)

func (s *Service) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if err := s.flush(ctx); err != nil && ctx.Err() == nil {
			s.logger.ErrorContext(ctx, "发送评论统计待投递记录", "error", err)
		}
		select {
		case <-ctx.Done():
			finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			return s.flush(finish)
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

func (s *Service) flush(ctx context.Context) error {
	for {
		events, err := s.store.pending(ctx)
		if err != nil {
			return err
		}
		for _, event := range events {
			// Broker 确认后才删除记录，重投沿用同一事件 ID。
			if _, err := s.publisher.PublishJSON(ctx, mq.VideoStatSyncTopic, event,
				rocketmq.WithKeys(strconv.FormatInt(event.EventID, 10))); err != nil {
				return err
			}
			if err := s.store.confirm(ctx, event.EventID); err != nil {
				return err
			}
		}
		if len(events) < 100 {
			return nil
		}
	}
}
