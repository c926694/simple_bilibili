import type { PublicUserProfile } from './user'
import type { CursorList, VideoAuthor, VideoStat } from './video'

export interface FollowActionResult {
  is_following: boolean
  is_mutual: boolean
  follower_count: number
  following_count: number
}

export interface FollowStatus {
  is_following: boolean
  is_followed_by: boolean
  is_mutual: boolean
}

export interface FollowRelationItem {
  user: PublicUserProfile
  is_following: boolean
  is_followed_by: boolean
  is_mutual: boolean
  followed_at: string
}

export type DynamicTypeFilter = 'all' | 'video' | 'text'

export interface DynamicVideoRef {
  id: string
  bv_id: string
  title: string
  description: string
  cover_url: string
  duration_sec: number
  published_at?: string | null
  stat: VideoStat
}

export interface DynamicItem {
  id: string
  dynamic_type: 1 | 2
  content: string
  image_urls: string[]
  created_at: string
  author: Pick<VideoAuthor, 'id' | 'username' | 'nickname' | 'avatar_url'>
  video: DynamicVideoRef | null
}

export interface DynamicFeedList {
  items: DynamicItem[]
  page_size: number
  next_cursor: string
  has_more: boolean
}

export type UserDynamicList = CursorList<DynamicItem>

export type NotificationType = 0 | 1 | 2 | 3 | 4

export interface NotificationUnreadCount {
  total: number
  reply: number
  like: number
  follow: number
  system: number
}

export interface NotificationVideoRef {
  bv_id: string
  title: string
  cover_url: string
}

export interface NotificationItem {
  id: string
  notify_type: 1 | 2 | 3 | 4
  target_type: number
  target_id: string | null
  content: string
  is_read: boolean
  created_at: string
  sender: Pick<VideoAuthor, 'id' | 'username' | 'nickname' | 'avatar_url'> | null
  video: NotificationVideoRef | null
}

export type NotificationList = CursorList<NotificationItem>
