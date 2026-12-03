package social

import "time"

type position struct {
	ID        int64     `db:"id"`
	CreatedAt time.Time `db:"created_at"`
}

type followRow struct {
	position
	Follower int64 `db:"follower_id"`
	Followee int64 `db:"followee_id"`
}

type dynamicRow struct {
	position
	UserID  int64  `db:"user_id"`
	Kind    uint8  `db:"dynamic_type"`
	VideoID *int64 `db:"video_id"`
	Content string `db:"content"`
	Images  []byte `db:"image_urls"`
}

type inboxRow struct {
	position
	AuthorID int64  `db:"author_id"`
	Kind     uint8  `db:"dynamic_type"`
	VideoID  *int64 `db:"video_id"`
}

type notificationRow struct {
	position
	SenderID   int64  `db:"sender_id"`
	Kind       uint8  `db:"notify_type"`
	TargetKind uint8  `db:"target_type"`
	TargetID   *int64 `db:"target_id"`
	Content    string `db:"content"`
	Read       bool   `db:"is_read"`
}
