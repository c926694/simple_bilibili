import { apiRequest } from './client'
import type {
  DynamicFeedList,
  DynamicItem,
  DynamicTypeFilter,
  FollowActionResult,
  FollowRelationItem,
  FollowStatus,
  NotificationList,
  NotificationType,
  NotificationUnreadCount,
  UserDynamicList,
} from '../types/social'
import type { CursorList } from '../types/video'

function buildQuery(params: Record<string, string | number | undefined>): string {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') {
      query.set(key, String(value))
    }
  }
  const str = query.toString()
  return str ? `?${str}` : ''
}

export const UNREAD_COUNT_CHANGED_EVENT = 'bili:unread-count-changed'

export function emitUnreadCountChanged(counts: NotificationUnreadCount): void {
  window.dispatchEvent(new CustomEvent<NotificationUnreadCount>(UNREAD_COUNT_CHANGED_EVENT, { detail: counts }))
}

export const socialApi = {
  followUser(userId: string): Promise<FollowActionResult> {
    return apiRequest<FollowActionResult>(`/api/v1/users/${encodeURIComponent(userId)}/follow`, {
      method: 'POST',
      auth: true,
    })
  },

  unfollowUser(userId: string): Promise<FollowActionResult> {
    return apiRequest<FollowActionResult>(`/api/v1/users/${encodeURIComponent(userId)}/follow`, {
      method: 'DELETE',
      auth: true,
    })
  },

  getFollowStatus(userId: string): Promise<FollowStatus> {
    return apiRequest<FollowStatus>(`/api/v1/users/${encodeURIComponent(userId)}/follow-status`, {
      method: 'GET',
      auth: true,
    })
  },

  listFollowing(
    userId: string,
    params: { cursor?: string; page_size?: number } = {},
  ): Promise<CursorList<FollowRelationItem>> {
    return apiRequest<CursorList<FollowRelationItem>>(
      `/api/v1/users/${encodeURIComponent(userId)}/following${buildQuery(params)}`,
      {
        method: 'GET',
        auth: true,
      },
    )
  },

  listFollowers(
    userId: string,
    params: { cursor?: string; page_size?: number } = {},
  ): Promise<CursorList<FollowRelationItem>> {
    return apiRequest<CursorList<FollowRelationItem>>(
      `/api/v1/users/${encodeURIComponent(userId)}/followers${buildQuery(params)}`,
      {
        method: 'GET',
        auth: true,
      },
    )
  },

  createDynamic(req: { content?: string; image_urls?: string[] }): Promise<DynamicItem> {
    return apiRequest<DynamicItem>('/api/v1/dynamics', {
      method: 'POST',
      body: req,
      auth: true,
    })
  },

  deleteDynamic(dynamicId: string): Promise<null> {
    return apiRequest<null>(`/api/v1/dynamics/${encodeURIComponent(dynamicId)}`, {
      method: 'DELETE',
      auth: true,
    })
  },

  listDynamicFeed(params: {
    type?: DynamicTypeFilter
    author_id?: string
    cursor?: string
    page_size?: number
  } = {}): Promise<DynamicFeedList> {
    return apiRequest<DynamicFeedList>(`/api/v1/dynamics/feed${buildQuery(params)}`, {
      method: 'GET',
      auth: true,
    })
  },

  listUserDynamics(
    userId: string,
    params: { type?: DynamicTypeFilter; cursor?: string; page_size?: number } = {},
  ): Promise<UserDynamicList> {
    return apiRequest<UserDynamicList>(
      `/api/v1/users/${encodeURIComponent(userId)}/dynamics${buildQuery(params)}`,
      {
        method: 'GET',
        auth: true,
      },
    )
  },

  getUnreadNotificationCount(): Promise<NotificationUnreadCount> {
    return apiRequest<NotificationUnreadCount>('/api/v1/notifications/unread-count', {
      method: 'GET',
      auth: true,
    })
  },

  listNotifications(params: {
    type?: NotificationType
    cursor?: string
    page_size?: number
  } = {}): Promise<NotificationList> {
    const queryParams: Record<string, string | number | undefined> = {
      cursor: params.cursor,
      page_size: params.page_size,
    }
    if (params.type && params.type > 0) {
      queryParams.type = params.type
    }
    return apiRequest<NotificationList>(`/api/v1/notifications${buildQuery(queryParams)}`, {
      method: 'GET',
      auth: true,
    })
  },

  markNotificationsRead(req: {
    id?: string
    notify_type?: 1 | 2 | 3 | 4
    all?: boolean
  }): Promise<NotificationUnreadCount> {
    return apiRequest<NotificationUnreadCount>('/api/v1/notifications/read', {
      method: 'POST',
      body: req,
      auth: true,
    })
  },
}
