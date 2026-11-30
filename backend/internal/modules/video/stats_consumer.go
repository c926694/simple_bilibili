package video

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/hotrank"
	"simple_bilibili/backend/internal/pkg/snowflake"
)

func (s *Service) RunStatSync(ctx context.Context, cfg config.RocketMQ) error {
	cutover, err := s.store.hotRankingCutover(ctx)
	if err != nil {
		return fmt.Errorf("读取热榜切换时间: %w", err)
	}
	client, err := rocketmq.NewPullConsumer(ctx, cfg, mq.VideoStatSyncConsumerGroup,
		rocketmq.WithPullConsumeFromWhere(rocketmq.ConsumeFromFirstOffset), rocketmq.WithPullMetrics(s.metrics))
	if err != nil {
		return err
	}
	return client.RunBatch(ctx, mq.VideoStatSyncTopic, "*", rocketmq.PullBatchConfig{
		BatchSize: 64, PollTimeout: 500 * time.Millisecond, RetryBackoff: time.Second,
	}, func(ctx context.Context, batch []rocketmq.Message) error {
		return s.consumeStatBatch(ctx, batch, cutover)
	})
}

func (s *Service) consumeStatBatch(ctx context.Context, batch []rocketmq.Message, cutover int64) error {
	for _, msg := range batch {
		var event mq.VideoStatDelta
		if err := msg.DecodeJSON(&event); err != nil || event.EventID <= 0 || event.VideoID <= 0 {
			s.logger.WarnContext(ctx, "跳过无效的视频统计增量", "msg_id", msg.MsgID, "error", err)
			continue
		}
		at := snowflake.UnixMilli(event.EventID)
		var weight float64
		if at >= cutover {
			weight = float64(event.PlayDelta) + float64(event.DanmakuDelta)*2 + float64(event.LikeDelta)*4 +
				float64(event.CoinDelta)*6 + float64(event.FavoriteDelta)*5 + float64(event.ShareDelta)*4 + float64(event.CommentDelta)*3
		}
		bvid, score, err := s.applyStatDelta(ctx, event, weight, time.UnixMilli(at))
		if errors.Is(err, sql.ErrNoRows) {
			s.logger.WarnContext(ctx, "跳过不存在的视频统计增量", "video_id", event.VideoID)
			continue
		}
		if err != nil {
			return err
		}
		// 重投使用已提交的绝对分数，恢复此前可能失败的 Redis 写入。
		if weight != 0 {
			row, err := s.store.hotRankVideo(ctx, event.VideoID)
			if err != nil {
				return err
			}
			if err := s.store.projectHotRank(ctx, row, nil, score, false); err != nil {
				return err
			}
		}
		// 重投即使已经写入统计，也重新失效缓存，补齐此前未完成的刷新。
		if err := s.invalidate(ctx, bvid, event.VideoID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) applyStatDelta(ctx context.Context, event mq.VideoStatDelta, weight float64, at time.Time) (string, float64, error) {
	var bvid string
	var score float64
	err := s.store.inTransaction(ctx, func(ctx context.Context) error {
		var err error
		bvid, err = s.store.videoCodeByID(ctx, event.VideoID)
		if err != nil {
			return err
		}
		if event.PlayDelta == 0 && event.DanmakuDelta == 0 && event.LikeDelta == 0 && event.CoinDelta == 0 &&
			event.FavoriteDelta == 0 && event.ShareDelta == 0 && event.CommentDelta == 0 {
			return nil
		}
		// 增量与处理记录同一事务提交，重复事件不会再次增加计数。
		inserted, err := s.store.insertStatEvent(ctx, event.EventID, event.VideoID)
		if err != nil {
			return err
		}
		if inserted {
			updated, err := s.store.updateStat(ctx, event)
			if err != nil {
				return err
			}
			if !updated {
				return fmt.Errorf("视频 %d 没有统计记录", event.VideoID)
			}
		}
		if weight == 0 {
			return nil
		}
		// 先更新计数再读取排序分，沿用计数更新已取得的行锁。
		score, err = s.store.hotScore(ctx, event.VideoID)
		if err != nil || !inserted {
			return err
		}
		score = hotrank.Apply(score, weight, at)
		return s.store.setHotScore(ctx, event.VideoID, score)
	})
	return bvid, score, err
}
