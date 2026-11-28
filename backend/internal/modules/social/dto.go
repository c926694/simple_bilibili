package social

import (
	"simple_bilibili/backend/internal/modules/user"
	"simple_bilibili/backend/internal/modules/video"
	"time"
)

type FollowState struct {
	Following  bool `json:"is_following"`
	FollowedBy bool `json:"is_followed_by"`
	Mutual     bool `json:"is_mutual"`
}

type followResult struct {
	Following      bool  `json:"is_following"`
	Mutual         bool  `json:"is_mutual"`
	Followers      int64 `json:"follower_count"`
	FollowingCount int64 `json:"following_count"`
}

type followItem struct {
	User user.PublicProfile `json:"user"`
	FollowState
	FollowedAt time.Time `json:"followed_at"`
}

type pageResult[T any] struct {
	Items      []T    `json:"items"`
	Total      *int64 `json:"total,omitempty"`
	PageSize   int    `json:"page_size"`
	NextCursor string `json:"next_cursor"`
	HasMore    bool   `json:"has_more"`
}

type videoCard struct {
	ID          int64       `json:"id,string"`
	BVID        string      `json:"bv_id"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	CoverURL    string      `json:"cover_url"`
	DurationSec int64       `json:"duration_sec"`
	PublishedAt *time.Time  `json:"published_at"`
	Stat        video.Stats `json:"stat"`
}

type DynamicItem struct {
	ID        int64              `json:"id,string"`
	Type      uint8              `json:"dynamic_type"`
	Content   string             `json:"content"`
	ImageURLs []string           `json:"image_urls"`
	CreatedAt time.Time          `json:"created_at"`
	Author    user.PublicSummary `json:"author"`
	Video     *videoCard         `json:"video"`
}

type notificationVideo struct {
	BVID     string `json:"bv_id"`
	Title    string `json:"title"`
	CoverURL string `json:"cover_url"`
}

type NotificationItem struct {
	ID         int64               `json:"id,string"`
	Type       uint8               `json:"notify_type"`
	TargetType uint8               `json:"target_type"`
	TargetID   *int64              `json:"target_id,string"`
	Content    string              `json:"content"`
	Read       bool                `json:"is_read"`
	CreatedAt  time.Time           `json:"created_at"`
	Sender     *user.PublicSummary `json:"sender"`
	Video      *notificationVideo  `json:"video"`
}

type unreadCount struct {
	Total  int64 `json:"total"`
	Reply  int64 `json:"reply"`
	Like   int64 `json:"like"`
	Follow int64 `json:"follow"`
	System int64 `json:"system"`
}
