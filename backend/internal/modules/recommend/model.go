package recommend

import "time"

type videoInfo struct {
	ID          int64      `db:"id"`
	AuthorID    int64      `db:"author_id"`
	CategoryID  *int32     `db:"category_id"`
	PublishedAt *time.Time `db:"published_at"`
}

type rankedVideo struct {
	ID    int64   `db:"video_id"`
	Score float64 `db:"hot_score"`
}

type statSignals struct {
	VideoID  int64 `db:"video_id"`
	Play     int64 `db:"play_count"`
	Danmaku  int64 `db:"danmaku_count"`
	Like     int64 `db:"like_count"`
	Coin     int64 `db:"coin_count"`
	Favorite int64 `db:"favorite_count"`
	Share    int64 `db:"share_count"`
	Comment  int64 `db:"comment_count"`
}

type rankSnapshot struct {
	IDs       []int64   `json:"ids"`
	UpdatedAt time.Time `json:"updated_at"`
}
