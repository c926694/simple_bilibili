export interface CommentAuthor {
  id: string
  nickname: string
  avatar_url: string
  is_up: boolean
}

export interface CommentReplyUser {
  id: string
  nickname: string
}

export interface CommentItem {
  id: string
  video_id: string
  root_id: string
  parent_id: string
  content: string
  like_count: number
  reply_count: number
  is_pinned: boolean
  is_up_liked: boolean
  my_reaction: 0 | 1 | 2
  created_at: string
  author: CommentAuthor
  reply_to_user: CommentReplyUser | null
  replies_preview?: CommentItem[]
}

export type CommentSort = 'hot' | 'latest'

export interface CommentListResponse {
  items: CommentItem[]
  total: number
  total_all: number
  page: number
  page_size: number
}

export interface CommentRepliesResponse {
  items: CommentItem[]
  total: number
  page: number
  page_size: number
}

export interface CreateCommentRequest {
  content: string
  parent_id?: string
}

export interface CommentReactionResponse {
  my_reaction: 0 | 1 | 2
  like_count: number
  is_up_liked: boolean
}

export interface CommentPinResponse {
  is_pinned: boolean
}

export interface CommentDeleteResponse {
  deleted_count: number
}
