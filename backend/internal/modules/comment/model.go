package comment

import "time"

type row struct {
	ID            int64     `db:"id"`
	VideoID       int64     `db:"video_id"`
	UserID        int64     `db:"user_id"`
	RootID        int64     `db:"root_id"`
	ParentID      int64     `db:"parent_id"`
	ReplyToUserID int64     `db:"reply_to_user_id"`
	Content       string    `db:"content"`
	LikeCount     int       `db:"like_count"`
	ReplyCount    int       `db:"reply_count"`
	IsPinned      bool      `db:"is_pinned"`
	IsUPLiked     bool      `db:"is_up_liked"`
	CreatedAt     time.Time `db:"created_at"`
}
