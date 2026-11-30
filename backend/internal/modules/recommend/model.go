package recommend

type videoInfo struct {
	ID         int64  `db:"id"`
	AuthorID   int64  `db:"author_id"`
	CategoryID *int32 `db:"category_id"`
}

type rankedVideo struct {
	ID    int64   `db:"video_id"`
	Score float64 `db:"hot_score"`
}
