package recommend

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/mq"
)

func (s *Service) RunBehavior(ctx context.Context, cfg config.RocketMQ) error {
	consumer, err := rocketmq.NewPullConsumer(ctx, cfg, mq.UserBehaviorConsumerGroup,
		rocketmq.WithPullConsumeFromWhere(rocketmq.ConsumeFromFirstOffset), rocketmq.WithPullMetrics(s.metrics))
	if err != nil {
		return err
	}
	return consumer.RunBatch(ctx, mq.UserBehaviorTopic, "*", rocketmq.PullBatchConfig{
		BatchSize: 128, PollTimeout: 500 * time.Millisecond, RetryBackoff: time.Second,
	}, s.consumeBehaviors)
}

func (s *Service) consumeBehaviors(ctx context.Context, messages []rocketmq.Message) error {
	batch := make([]mq.UserBehaviorEvent, 0, len(messages))
	videoIDs := make(map[int64]struct{}, len(messages))
	for _, message := range messages {
		var event mq.UserBehaviorEvent
		if err := message.DecodeJSON(&event); err != nil || event.ID <= 0 || event.UserID <= 0 || event.VideoID <= 0 ||
			event.CreatedAt.IsZero() || event.Weight == 0 || event.Weight != mq.BehaviorWeight(event.BehaviorType) {
			s.logger.WarnContext(ctx, "跳过无效的推荐行为", "msg_id", message.MsgID, "error", err)
			continue
		}
		batch = append(batch, event)
		videoIDs[event.VideoID] = struct{}{}
	}
	if len(batch) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(videoIDs))
	for id := range videoIDs {
		ids = append(ids, id)
	}
	// 分别查稿件和标签，数据库提交后才发送 Redis 命令。
	videos, err := s.store.videos(ctx, ids, false)
	if err != nil {
		return err
	}
	tags, err := s.store.tagsByVideo(ctx, ids)
	if err != nil {
		return err
	}
	var added []mq.UserBehaviorEvent
	err = s.store.inTransaction(ctx, func(ctx context.Context) error {
		var err error
		added, err = s.store.insertBehaviors(ctx, batch)
		return err
	})
	if err != nil || len(added) == 0 {
		return err
	}
	if _, err := s.store.redis.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		refreshTTL := make(map[string]struct{})
		for _, event := range added {
			if category := videos[event.VideoID].CategoryID; category != nil {
				key := profileKey("cat", event.UserID)
				pipe.ZIncrBy(ctx, key, float64(event.Weight), strconv.FormatInt(int64(*category), 10))
				refreshTTL[key] = struct{}{}
			}
			if videoTags := tags[event.VideoID]; len(videoTags) > 0 {
				key := profileKey("tag", event.UserID)
				for _, tag := range videoTags {
					pipe.ZIncrBy(ctx, key, float64(event.Weight), strconv.FormatInt(tag, 10))
				}
				refreshTTL[key] = struct{}{}
			}
			if event.BehaviorType == mq.BehaviorDislike {
				setDislike(ctx, pipe, event.UserID, event.VideoID)
			}
		}
		for key := range refreshTTL {
			pipe.Expire(ctx, key, profileTTL)
		}
		return nil
	}); err != nil {
		s.logger.WarnContext(ctx, "推荐行为已保存，更新 Redis 画像失败", "count", len(added), "error", err)
		return fmt.Errorf("累加推荐画像: %w", err)
	}
	return nil
}
