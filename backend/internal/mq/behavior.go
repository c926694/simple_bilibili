package mq

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/pkg/snowflake"
)

const (
	BehaviorPlay uint8 = iota + 1
	BehaviorLike
	BehaviorFavorite
	BehaviorCoin
	BehaviorShare
	BehaviorDislike
)

func BehaviorWeight(kind uint8) int {
	switch kind {
	case BehaviorPlay:
		return 1
	case BehaviorLike:
		return 3
	case BehaviorFavorite, BehaviorShare:
		return 4
	case BehaviorCoin:
		return 5
	case BehaviorDislike:
		return -5
	}
	return 0
}

type UserBehaviorEvent struct {
	ID           int64     `json:"id,string"`
	UserID       int64     `json:"user_id,string"`
	VideoID      int64     `json:"video_id,string"`
	BehaviorType uint8     `json:"behavior_type"`
	Weight       int       `json:"weight"`
	CreatedAt    time.Time `json:"created_at"`
}

type BehaviorPublisher struct {
	producer *rocketmq.Producer
	ids      *snowflake.Generator
	logger   *slog.Logger
	queue    chan behaviorDelivery
}

type behaviorDelivery struct {
	event   UserBehaviorEvent
	traceID string
}

func NewBehaviorPublisher(producer *rocketmq.Producer, ids *snowflake.Generator, logger *slog.Logger) *BehaviorPublisher {
	return &BehaviorPublisher{producer: producer, ids: ids, logger: logger, queue: make(chan behaviorDelivery, 4096)}
}

func (p *BehaviorPublisher) Report(ctx context.Context, userID, videoID int64, kind uint8) {
	event := UserBehaviorEvent{ID: p.ids.Next(), UserID: userID, VideoID: videoID,
		BehaviorType: kind, Weight: BehaviorWeight(kind), CreatedAt: time.Now().UTC()}
	select {
	case p.queue <- behaviorDelivery{event, rocketmq.TraceIDFromContext(ctx)}:
	default:
		p.logger.WarnContext(ctx, "推荐行为发送队列已满", "id", event.ID, "video_id", videoID, "behavior_type", kind)
	}
}

func (p *BehaviorPublisher) Run(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case event := <-p.queue:
			p.send(context.WithoutCancel(ctx), event)
		}
	}
	// 停机时给已接收的行为留出有限的发送时间。
	drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for drain.Err() == nil {
		select {
		case event := <-p.queue:
			p.send(drain, event)
		default:
			return
		}
	}
	if pending := len(p.queue); pending > 0 {
		p.logger.WarnContext(ctx, "停机时仍有推荐行为待发送", "count", pending)
	}
}

func (p *BehaviorPublisher) send(ctx context.Context, delivery behaviorDelivery) {
	ctx = rocketmq.WithTraceID(ctx, delivery.traceID)
	event := delivery.event
	send, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := p.producer.PublishJSON(send, UserBehaviorTopic, event, rocketmq.WithKeys(strconv.FormatInt(event.ID, 10))); err != nil {
		p.logger.WarnContext(ctx, "发送推荐行为", "id", event.ID, "error", err)
	}
}
