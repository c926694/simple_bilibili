package video

import (
	"context"
	"strconv"
	"time"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/mq"
)

type videoCacheChange struct {
	Table string `json:"table"`
	Type  string `json:"type"`
	Data  []struct {
		ID      string `json:"id"`
		BVID    string `json:"bv_id"`
		VideoID string `json:"video_id"`
	} `json:"data"`
}

func (s *Service) RunCacheChanges(ctx context.Context, cfg config.RocketMQ) error {
	client, err := rocketmq.NewPullConsumer(ctx, cfg, mq.VideoCacheChangeConsumerGroup,
		rocketmq.WithPullConsumeFromWhere(rocketmq.ConsumeFromFirstOffset), rocketmq.WithPullMetrics(s.metrics))
	if err != nil {
		return err
	}
	return client.RunBatch(ctx, mq.VideoCacheChangeTopic, "*", rocketmq.PullBatchConfig{
		BatchSize: 64, PollTimeout: 500 * time.Millisecond, RetryBackoff: time.Second,
	}, s.invalidateVideoChanges)
}

func (s *Service) invalidateVideoChanges(ctx context.Context, messages []rocketmq.Message) error {
	codes := make(map[int64]string)
	for _, msg := range messages {
		var event videoCacheChange
		if err := msg.DecodeJSON(&event); err != nil {
			s.logger.WarnContext(ctx, "跳过无效的视频变更消息", "msg_id", msg.MsgID, "error", err)
			continue
		}
		if event.Type != "INSERT" && event.Type != "UPDATE" && event.Type != "DELETE" {
			continue
		}
		for _, row := range event.Data {
			switch event.Table {
			case "video":
				if id, err := strconv.ParseInt(row.ID, 10, 64); err == nil && id > 0 {
					codes[id] = row.BVID
				}
			case "video_part":
				if id, err := strconv.ParseInt(row.VideoID, 10, 64); err == nil && id > 0 {
					if _, found := codes[id]; !found {
						codes[id] = ""
					}
				}
			}
		}
	}
	if len(codes) == 0 {
		return nil
	}
	// 分 P 变更只有视频 ID，批量查询详情缓存需要的 BV 号。
	missing := make([]int64, 0, len(codes))
	for id, code := range codes {
		if code == "" {
			missing = append(missing, id)
		}
	}
	rows, err := s.store.videoCodesByIDs(ctx, missing)
	if err != nil {
		return err
	}
	for _, row := range rows {
		codes[row.ID] = row.BVID
	}
	keys := make([]string, 0, len(codes)*2)
	for id, code := range codes {
		keys = append(keys, summaryCacheKey(id))
		if code != "" {
			keys = append(keys, detailCacheKey(code))
		}
	}
	return s.store.redis.Del(ctx, keys...).Err()
}
