package video

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/middleware"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/response"
)

type publicationInput struct {
	Action string     `json:"action"`
	At     *time.Time `json:"scheduled_publish_at"`
}

type publicationEvent struct {
	VideoID int64     `json:"video_id,string"`
	At      time.Time `json:"scheduled_publish_at"`
}

func normalizeSchedule(at *time.Time) bool {
	now := time.Now()
	*at = at.UTC().Truncate(time.Millisecond)
	return at.After(now) && at.Sub(now) <= 72*time.Hour
}

func (h *Handler) publication(c *gin.Context) {
	code, ok := codeParam(c)
	if !ok {
		return
	}
	var input publicationInput
	if err := c.ShouldBindJSON(&input); err != nil {
		response.Fail(c, errcode.InvalidParams, "")
		return
	}
	switch input.Action {
	case "schedule":
		ok = input.At != nil && normalizeSchedule(input.At)
	case "cancel", "publish":
		ok = input.At == nil
	default:
		ok = false
	}
	if !ok {
		response.Fail(c, errcode.InvalidParams, "")
		return
	}
	data, err := h.service.updatePublication(c.Request.Context(), c.GetInt64(middleware.UserIDKey), code, input)
	h.respond(c, data, err)
}

func summarize(row *video, parts []part, now time.Time) {
	var failed, pending bool
	row.DurationSec = 0
	for _, p := range parts {
		row.DurationSec += int64(p.Duration)
		failed = failed || p.Status == partFailed
		pending = pending || p.Status == partRunning || p.Status == partWaiting
	}
	switch {
	case row.Status == statusDraft:
		// 已取消预约的稿件仍可完成转码，公开发布由作者重新发起。
	case failed:
		row.Status = statusFailed
	case pending:
		row.Status = statusTranscoding
	case row.ScheduledPublishAt != nil && row.ScheduledPublishAt.After(now):
		row.Status = statusScheduled
	default:
		row.Status = statusPublished
		row.ScheduledPublishAt = nil
		if row.PublishedAt == nil {
			published := now.Truncate(time.Second)
			row.PublishedAt = &published
		}
	}
}

func (s *Service) updatePublication(ctx context.Context, authorID int64, code string, input publicationInput) (videoDetail, error) {
	var previous, row video
	err := s.store.inTransaction(ctx, func(ctx context.Context) error {
		var err error
		row, err = s.ownedVideo(ctx, authorID, code)
		if err != nil {
			return err
		}
		if row.PublishedAt != nil || row.Status == statusWithdrawn {
			return errcode.InvalidVideoState
		}
		previous = row
		row.ScheduledPublishAt = input.At
		if input.Action == "cancel" {
			row.Status = statusDraft
		} else {
			// 从草稿继续时，以已保存的分 P 转码结果决定下一状态。
			parts, err := s.store.partsByVideoIDs(ctx, []int64{row.ID})
			if err != nil {
				return err
			}
			if len(parts) == 0 {
				return errcode.InvalidVideoState
			}
			row.Status = statusTranscoding
			summarize(&row, parts, time.Now().UTC())
		}
		if err := s.store.updateVideoState(ctx, row); err != nil {
			return err
		}
		return s.recordPublicationChange(ctx, row, previous)
	})
	if err != nil {
		return videoDetail{}, err
	}
	return s.finishWrite(ctx, previous, row, nil)
}

func (s *Service) recordPublicationChange(ctx context.Context, row, previous video) error {
	if row.Status == statusScheduled {
		at := *row.ScheduledPublishAt
		if previous.Status != statusScheduled || !at.Equal(*previous.ScheduledPublishAt) {
			return s.outbox.EnqueueAt(ctx, s.ids.Next(), mq.VideoPublishTopic, publicationEvent{VideoID: row.ID, At: at}, at)
		}
		return nil
	}
	return s.recordSocialState(ctx, row, previous)
}

func (s *Service) RunPublication(ctx context.Context, cfg config.RocketMQ) error {
	client, err := rocketmq.NewPullConsumer(ctx, cfg, mq.VideoPublishConsumerGroup,
		rocketmq.WithPullConsumeFromWhere(rocketmq.ConsumeFromFirstOffset), rocketmq.WithPullMetrics(s.metrics))
	if err != nil {
		return err
	}
	return client.RunBatch(ctx, mq.VideoPublishTopic, "*", rocketmq.PullBatchConfig{
		BatchSize: 32, PollTimeout: 500 * time.Millisecond, RetryBackoff: time.Second,
	}, func(ctx context.Context, messages []rocketmq.Message) error {
		for _, msg := range messages {
			var event publicationEvent
			if err := msg.DecodeJSON(&event); err != nil || event.VideoID <= 0 || event.At.IsZero() {
				s.logger.WarnContext(ctx, "跳过无效的预约发布消息", "msg_id", msg.MsgID, "error", err)
				continue
			}
			if err := s.publishScheduled(ctx, event); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) publishScheduled(ctx context.Context, event publicationEvent) error {
	var previous, row video
	var changed bool
	err := s.store.inTransaction(ctx, func(ctx context.Context) error {
		var err error
		row, err = s.store.byID(ctx, event.VideoID, false)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.Status != statusScheduled || !event.At.Equal(*row.ScheduledPublishAt) {
			return nil
		}
		now := time.Now().UTC()
		if event.At.After(now) {
			return fmt.Errorf("预约发布时间尚未到达，视频 %d", event.VideoID)
		}
		previous = row
		changed, err = s.store.publishScheduled(ctx, row.ID, event.At, now)
		if err != nil || !changed {
			return err
		}
		published := now.Truncate(time.Second)
		row.Status, row.PublishedAt, row.ScheduledPublishAt = statusPublished, &published, nil
		return s.recordSocialState(ctx, row, previous)
	})
	if err != nil || !changed {
		return err
	}
	s.invalidatePublicLists(ctx, previous, row)
	return s.invalidate(ctx, row.BVID, row.ID)
}
