package recommend

import (
	"time"

	"simple_bilibili/backend/internal/modules/video"
)

type Banner struct {
	ID        int64  `db:"id" json:"id,string"`
	Title     string `db:"title" json:"title"`
	ImageURL  string `db:"image_url" json:"image_url"`
	LinkURL   string `db:"link_url" json:"link_url"`
	SortOrder int    `db:"sort_order" json:"sort_order"`
}

type rankingItem struct {
	Rank     int           `json:"rank"`
	HotScore float64       `json:"hot_score"`
	Video    video.Summary `json:"video"`
}

type rankingsResponse struct {
	Items      []rankingItem `json:"items"`
	CategoryID int32         `json:"category_id"`
	UpdatedAt  time.Time     `json:"updated_at"`
}

type feedResponse struct {
	Items    []video.Summary `json:"items"`
	PageSize int             `json:"page_size"`
}
