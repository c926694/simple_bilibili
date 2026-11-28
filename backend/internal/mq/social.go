package mq

import "time"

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
