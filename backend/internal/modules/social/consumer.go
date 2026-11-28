package social

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/metrics"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/errcode"
)

func (s *Service) Run(ctx context.Context, cfg config.RocketMQ, recorder *metrics.Recorder) error {
	group, ctx := errgroup.WithContext(ctx)
	for _, stream := range []struct {
		topic, group string
		handle       rocketmq.PullBatchHandler
	}{
		{mq.DynamicFanoutTopic, mq.DynamicFanoutConsumerGroup, s.fanoutBatch},
		{mq.NotificationTopic, mq.NotificationConsumerGroup, s.notificationBatch},
	} {
		client, err := rocketmq.NewPullConsumer(ctx, cfg, stream.group,
			rocketmq.WithPullConsumeFromWhere(rocketmq.ConsumeFromFirstOffset), rocketmq.WithPullMetrics(recorder))
		if err != nil {
			return err
		}
		group.Go(func() error {
			return client.RunBatch(ctx, stream.topic, "*", rocketmq.PullBatchConfig{
				BatchSize: 64, PollTimeout: 500 * time.Millisecond, RetryBackoff: time.Second,
			}, stream.handle)
		})
	}
	group.Go(func() error {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			if err := s.flushOutbox(ctx); err != nil && ctx.Err() == nil {
				s.logger.ErrorContext(ctx, "发送社交待投递事件", "error", err)
			}
			select {
			case <-ctx.Done():
				final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				return s.flushOutbox(final)
			case <-ticker.C:
			case <-s.wake:
			}
		}
	})
	return group.Wait()
}

func (s *Service) flushOutbox(ctx context.Context) error {
	for {
		var rows []struct {
			ID      int64
			Topic   string
			Payload []byte
		}
		if err := s.store.db.SelectContext(ctx, &rows, "SELECT id,topic,payload FROM social_outbox ORDER BY id LIMIT 100"); err != nil {
			return err
		}
		for _, row := range rows {
			if row.Topic == cleanupTopic {
				var images []string
				if err := json.Unmarshal(row.Payload, &images); err != nil {
					return err
				}
				if err := s.removeImages(ctx, images); err != nil {
					return err
				}
			} else {
				if _, err := s.producer.PublishJSON(ctx, row.Topic, json.RawMessage(row.Payload), rocketmq.WithKeys(strconv.FormatInt(row.ID, 10))); err != nil {
					return err
				}
			}
			if err := s.store.exec(ctx, "DELETE FROM social_outbox WHERE id = ?", row.ID); err != nil {
				return err
			}
		}
		if len(rows) < 100 {
			return nil
		}
	}
}

func (s *Service) fanoutBatch(ctx context.Context, messages []rocketmq.Message) error {
	for _, msg := range messages {
		var event mq.DynamicFanoutEvent
		if err := msg.DecodeJSON(&event); err != nil || event.AuthorID <= 0 || (event.DynamicID <= 0 && (event.VideoID <= 0 || event.PublishedAt.IsZero())) {
			s.logger.WarnContext(ctx, "跳过无效的动态分发消息", "msg_id", msg.MsgID, "error", err)
			continue
		}
		id := event.DynamicID
		if id == 0 {
			var err error
			id, err = s.ensureVideoDynamic(ctx, event)
			if err != nil {
				return err
			}
			if id == 0 {
				continue
			}
		}
		if err := s.fanout(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) fanout(ctx context.Context, id int64) error {
	row, err := s.store.dynamic(ctx, id)
	if errors.Is(err, errcode.DynamicNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	author, err := s.users.SocialAccount(ctx, row.UserID)
	if errors.Is(err, errcode.UserNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if author.Followers >= int64(s.threshold) {
		return nil
	}
	var cursor *position
	for {
		where, args := seek(" WHERE followee_id = ?", "created_at", "id", []any{row.UserID}, cursor)
		var follows []followRow
		if err := s.store.db.SelectContext(ctx, &follows, "SELECT id, follower_id, created_at FROM user_follow"+
			where+" ORDER BY created_at DESC, id DESC LIMIT 250", args...); err != nil {
			return err
		}
		if len(follows) == 0 {
			return nil
		}
		ids := make([]int64, 0, len(follows))
		for _, follow := range follows {
			ids = append(ids, follow.Follower)
		}
		// 分发与删除并发时，读取信息流会跳过已删除的动态。
		if err := s.store.insertInbox(ctx, row, ids); err != nil {
			return err
		}
		last := follows[len(follows)-1].position
		cursor = &last
		if len(follows) < 250 {
			return nil
		}
	}
}

func (s *Service) notificationBatch(ctx context.Context, messages []rocketmq.Message) error {
	for _, msg := range messages {
		var event mq.NotificationEvent
		if err := msg.DecodeJSON(&event); err != nil || event.ID <= 0 || event.ReceiverID <= 0 ||
			event.NotifyType < 1 || event.NotifyType > 4 || event.TargetType > 2 || event.CreatedAt.IsZero() {
			s.logger.WarnContext(ctx, "跳过无效的站内消息", "msg_id", msg.MsgID, "error", err)
			continue
		}
		if err := s.SaveNotification(ctx, event); err != nil {
			return err
		}
	}
	return nil
}
