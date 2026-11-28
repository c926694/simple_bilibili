package mq

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jmoiron/sqlx"
)

type DynamicFanoutEvent struct {
	DynamicID   int64     `json:"dynamic_id,string"`
	VideoID     int64     `json:"video_id,string"`
	AuthorID    int64     `json:"author_id,string"`
	PublishedAt time.Time `json:"published_at"`
}

type NotificationEvent struct {
	ID         int64     `json:"id,string"`
	ReceiverID int64     `json:"receiver_id,string"`
	SenderID   int64     `json:"sender_id,string"`
	NotifyType uint8     `json:"notify_type"`
	TargetType uint8     `json:"target_type"`
	TargetID   *int64    `json:"target_id,string"`
	Content    string    `json:"content"`
	CreatedAt  time.Time `json:"created_at"`
}

func EnqueueSocial(ctx context.Context, conn sqlx.ExtContext, id int64, topic string, event any) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "INSERT INTO social_outbox (id,topic,payload) VALUES (?,?,?)", id, topic, payload)
	return err
}

func EnqueueNotification(ctx context.Context, conn sqlx.ExtContext, event NotificationEvent) error {
	if event.SenderID == event.ReceiverID {
		return nil
	}
	return EnqueueSocial(ctx, conn, event.ID, NotificationTopic, event)
}
