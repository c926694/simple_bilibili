package video

import (
	"time"

	"simple_bilibili/backend/internal/modules/user"
	"simple_bilibili/backend/internal/pkg/pagination"
)

type Detail struct {
	ID             int64
	AuthorID       int64
	AuthorNickname string
	Title          string
}

type categoryListing struct {
	Category
	SortOrder int `db:"sort_order" json:"sort_order"`
}

type partInput struct {
	ID           int64  `json:"id,string"`
	PartID       int64  `json:"part_id,string"`
	UploadTaskID int64  `json:"upload_task_id,string"`
	Title        string `json:"title"`
}

type draftInput struct {
	UploadTaskID       *int64       `json:"upload_task_id,string"`
	Title              *string      `json:"title"`
	Description        *string      `json:"description"`
	CategoryID         *int32       `json:"category_id"`
	CoverURL           *string      `json:"cover_url"`
	Tags               *[]string    `json:"tags"`
	Parts              *[]partInput `json:"parts"`
	ScheduledPublishAt *time.Time   `json:"scheduled_publish_at"`
}

type listFilter struct {
	CategoryID int32
	AuthorID   int64
	Status     *uint8
	Mine       bool
	Keyword    string
	Sort       string
	Size       int
	Cursor     *pagination.VideoCursor
}

func (f listFilter) scope() string {
	if f.Mine {
		return pagination.Mine
	}
	return pagination.Public
}

type videoItem struct {
	ID                 int64               `json:"id,string"`
	BVID               string              `json:"bv_id"`
	Title              string              `json:"title"`
	Description        string              `json:"description"`
	CoverURL           string              `json:"cover_url"`
	CoverThumbURL      string              `json:"cover_thumb_url"`
	DurationSec        int64               `json:"duration_sec"`
	Status             uint8               `json:"status"`
	PublishedAt        *time.Time          `json:"published_at"`
	ScheduledPublishAt *time.Time          `json:"scheduled_publish_at,omitempty"`
	CreatedAt          time.Time           `json:"created_at"`
	Category           *Category           `json:"category"`
	Author             *user.PublicSummary `json:"author"`
	Stat               statistic           `json:"stat"`
	Parts              *[]part             `json:"parts,omitempty"`
	Tags               *[]string           `json:"tags,omitempty"`
}

type videoDetail struct {
	videoItem
	Tags  []string `json:"tags"`
	Parts []part   `json:"parts"`
}

type videoPage struct {
	Items      []videoItem `json:"items"`
	Total      int64       `json:"total"`
	PageSize   int         `json:"page_size"`
	NextCursor string      `json:"next_cursor"`
	HasMore    bool        `json:"has_more"`
}

type userPage struct {
	Items []user.PublicProfile `json:"items"`
	Total int64                `json:"total"`
}

type searchResult struct {
	Videos videoPage `json:"videos"`
	Users  userPage  `json:"users"`
}
