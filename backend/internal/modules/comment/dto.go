package comment

import "time"

type author struct {
	ID        int64  `json:"id,string"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatar_url"`
	IsUP      bool   `json:"is_up"`
}

type replyUser struct {
	ID       int64  `json:"id,string"`
	Nickname string `json:"nickname"`
}

type Item struct {
	ID             int64      `json:"id,string"`
	VideoID        int64      `json:"video_id,string"`
	RootID         int64      `json:"root_id,string"`
	ParentID       int64      `json:"parent_id,string"`
	Content        string     `json:"content"`
	LikeCount      int        `json:"like_count"`
	ReplyCount     int        `json:"reply_count"`
	IsPinned       bool       `json:"is_pinned"`
	IsUPLiked      bool       `json:"is_up_liked"`
	MyReaction     uint8      `json:"my_reaction"`
	CreatedAt      time.Time  `json:"created_at"`
	Author         author     `json:"author"`
	ReplyToUser    *replyUser `json:"reply_to_user"`
	RepliesPreview *[]Item    `json:"replies_preview,omitempty"`
}

type pagination struct {
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
}

func (p pagination) offset() int64 { return int64(p.Page-1) * int64(p.PageSize) }

type replyList struct {
	Items []Item `json:"items"`
	Total int64  `json:"total"`
	pagination
}

type rootList struct {
	replyList
	TotalAll int64 `json:"total_all"`
}

type reactionResponse struct {
	MyReaction uint8 `json:"my_reaction"`
	LikeCount  int   `json:"like_count"`
	IsUPLiked  bool  `json:"is_up_liked"`
}
