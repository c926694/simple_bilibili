package video

import (
	"context"
	"time"

	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/tx"
)

func (s *Service) recordSocialState(ctx context.Context, current, previous video) error {
	if current.Status == previous.Status {
		return nil
	}
	conn := tx.Executor(ctx, s.store.db)
	var content string
	switch current.Status {
	case statusPublished:
		content = "视频已发布"
		if previous.PublishedAt == nil {
			// 首次发布时间随稿件状态一并提交，消费者按稿件 ID 去重。
			event := mq.DynamicFanoutEvent{VideoID: current.ID, AuthorID: current.AuthorID, PublishedAt: *current.PublishedAt}
			if err := mq.EnqueueSocial(ctx, conn, s.ids.Next(), mq.DynamicFanoutTopic, event); err != nil {
				return err
			}
		}
	case statusFailed:
		content = "视频转码失败"
	default:
		return nil
	}
	return mq.EnqueueNotification(ctx, conn, mq.NotificationEvent{
		ID: s.ids.Next(), ReceiverID: current.AuthorID, NotifyType: 4, TargetType: 1,
		TargetID: &current.ID, Content: content, CreatedAt: time.Now().UTC(),
	})
}
