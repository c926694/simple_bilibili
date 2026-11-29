import { useCallback, useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { ApiError } from '../../api/client'
import { emitUnreadCountChanged, socialApi } from '../../api/social'
import { BiliHeader } from '../../components/BiliHeader/BiliHeader'
import { UserAvatar } from '../../components/UserAvatar/UserAvatar'
import { useAuth } from '../../context/AuthContext'
import type {
  NotificationItem,
  NotificationType,
  NotificationUnreadCount,
} from '../../types/social'
import { formatDateShort } from '../../utils/format'
import { PrivateMessages } from './PrivateMessages'
import './MessagesPage.css'

const PAGE_SIZE = 20

const EMPTY_UNREAD: NotificationUnreadCount = {
  total: 0,
  reply: 0,
  like: 0,
  follow: 0,
  system: 0,
}

const NAV_ITEMS: {
  type: NotificationType
  label: string
  countKey: keyof NotificationUnreadCount
}[] = [
  { type: 0, label: '全部消息', countKey: 'total' },
  { type: 1, label: '回复我的', countKey: 'reply' },
  { type: 2, label: '收到的赞', countKey: 'like' },
  { type: 3, label: '新增粉丝', countKey: 'follow' },
  { type: 4, label: '系统通知', countKey: 'system' },
]

function notifyTypeLabel(type: NotificationItem['notify_type']): string {
  switch (type) {
    case 1:
      return '回复了你'
    case 2:
      return '赞了你的内容'
    case 3:
      return '关注了你'
    default:
      return '系统通知'
  }
}

function appendUniqueNotifications(
  prev: NotificationItem[],
  incoming: NotificationItem[],
): NotificationItem[] {
  const seen = new Set(prev.map((item) => item.id))
  const merged = [...prev]
  for (const item of incoming) {
    if (!seen.has(item.id)) {
      seen.add(item.id)
      merged.push(item)
    }
  }
  return merged
}

export function MessagesPage() {
  const { user, initializing, openAuthModal } = useAuth()
  const [searchParams, setSearchParams] = useSearchParams()
  const privateTab = searchParams.get('tab') === 'private'
  const rawType = Number(searchParams.get('type') || '0')
  const activeType: NotificationType =
    rawType === 1 || rawType === 2 || rawType === 3 || rawType === 4 ? rawType : 0

  const [unread, setUnread] = useState<NotificationUnreadCount>(EMPTY_UNREAD)
  const [items, setItems] = useState<NotificationItem[]>([])
  const [total, setTotal] = useState(0)
  const [nextCursor, setNextCursor] = useState('')
  const [hasMore, setHasMore] = useState(false)
  const [loading, setLoading] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [markingAll, setMarkingAll] = useState(false)
  const [errorMsg, setErrorMsg] = useState('')

  const syncUnread = useCallback((next: NotificationUnreadCount) => {
    setUnread(next)
    emitUnreadCountChanged(next)
  }, [])

  useEffect(() => {
    if (!user) {
      setUnread(EMPTY_UNREAD)
      return
    }
    let cancelled = false
    socialApi
      .getUnreadNotificationCount()
      .then((res) => {
        if (!cancelled) {
          syncUnread(res)
        }
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [user?.id, syncUnread])

  useEffect(() => {
    if (!user) {
      return
    }
    let cancelled = false
    setLoading(true)
    setErrorMsg('')
    setNextCursor('')
    setHasMore(false)
    socialApi
      .listNotifications({ type: activeType, page_size: PAGE_SIZE })
      .then((res) => {
        if (!cancelled) {
          setItems(res.items)
          setTotal(res.total)
          setNextCursor(res.next_cursor || '')
          setHasMore(Boolean(res.has_more && res.next_cursor))
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setItems([])
          setTotal(0)
          setErrorMsg(err instanceof ApiError ? err.message : '加载消息列表失败')
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false)
        }
      })
    return () => {
      cancelled = true
    }
  }, [user?.id, activeType])

  const handleLoadMore = async () => {
    if (!user || loadingMore || !hasMore || !nextCursor) {
      return
    }
    setLoadingMore(true)
    setErrorMsg('')
    try {
      const res = await socialApi.listNotifications({
        type: activeType,
        cursor: nextCursor,
        page_size: PAGE_SIZE,
      })
      setItems((prev) => appendUniqueNotifications(prev, res.items))
      setTotal(res.total)
      setNextCursor(res.next_cursor || '')
      setHasMore(Boolean(res.has_more && res.next_cursor))
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : '加载更多消息失败')
    } finally {
      setLoadingMore(false)
    }
  }

  const handleMarkItemRead = async (item: NotificationItem) => {
    if (item.is_read) {
      return
    }
    try {
      const counts = await socialApi.markNotificationsRead({ id: item.id })
      setItems((prev) =>
        prev.map((entry) => (entry.id === item.id ? { ...entry, is_read: true } : entry)),
      )
      syncUnread(counts)
    } catch {
      // 忽略单条已读失败，允许后续重试
    }
  }

  const handleMarkCurrentRead = async () => {
    if (markingAll) {
      return
    }
    setMarkingAll(true)
    setErrorMsg('')
    try {
      const counts =
        activeType === 0
          ? await socialApi.markNotificationsRead({ all: true })
          : await socialApi.markNotificationsRead({ notify_type: activeType })
      setItems((prev) => prev.map((entry) => ({ ...entry, is_read: true })))
      syncUnread(counts)
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : '标记已读失败')
    } finally {
      setMarkingAll(false)
    }
  }

  const switchType = (type: NotificationType) => {
    if (type === 0) {
      setSearchParams({})
    } else {
      setSearchParams({ type: String(type) })
    }
  }

  const activeNav = NAV_ITEMS.find((nav) => nav.type === activeType) ?? NAV_ITEMS[0]
  const activeUnread = unread[activeNav.countKey]

  return (
    <div className="messages-page">
      <BiliHeader />

      {initializing ? (
        <div className="messages-guest">正在加载消息中心...</div>
      ) : !user ? (
        <div className="messages-guest">
          <h2>登录后查看消息中心</h2>
          <p>在这里统一查看评论回复、收到的赞、新增粉丝以及系统通知。</p>
          <button
            type="button"
            className="messages-login-btn"
            onClick={() => openAuthModal('login')}
          >
            立即登录
          </button>
        </div>
      ) : (
        <main className={`messages-layout${privateTab ? ' messages-layout--private' : ''}`}>
          <aside className="messages-sidebar">
            <h1 className="messages-sidebar__title">消息中心</h1>
            <nav className="messages-nav" aria-label="消息分类">
              <button type="button" className={`messages-nav__item ${privateTab ? 'messages-nav__item--active' : ''}`}
                onClick={() => setSearchParams({ tab: 'private' })}>私信</button>
              {NAV_ITEMS.map((nav) => {
                const count = unread[nav.countKey]
                return (
                  <button
                    key={nav.type}
                    type="button"
                    className={`messages-nav__item ${!privateTab && activeType === nav.type ? 'messages-nav__item--active' : ''}`}
                    onClick={() => switchType(nav.type)}
                  >
                    <span>{nav.label}</span>
                    {count > 0 && (
                      <span className="messages-nav__badge">{count > 99 ? '99+' : count}</span>
                    )}
                  </button>
                )
              })}
            </nav>
          </aside>

          {privateTab ? <PrivateMessages key={user.id} userId={user.id} peerId={searchParams.get('peer') ?? ''}
            onSelect={(peer) => setSearchParams({ tab: 'private', peer })} /> : <section className="messages-main">
            <div className="messages-main__header">
              <div className="messages-main__heading">
                <h2>{activeNav.label}</h2>
                <span>共 {total} 条</span>
              </div>
              <button
                type="button"
                className="messages-read-all-btn"
                disabled={markingAll || activeUnread === 0}
                onClick={() => void handleMarkCurrentRead()}
              >
                {markingAll ? '处理中...' : activeType === 0 ? '全部已读' : '本类全部已读'}
              </button>
            </div>

            {loading ? (
              <div className="messages-empty">正在加载消息...</div>
            ) : errorMsg && items.length === 0 ? (
              <div className="messages-empty messages-empty--error">{errorMsg}</div>
            ) : items.length === 0 ? (
              <div className="messages-empty">当前分类下暂时没有消息</div>
            ) : (
              <div className="messages-list">
                {items.map((item) => (
                  <article
                    key={item.id}
                    className={`message-row ${item.is_read ? '' : 'message-row--unread'}`}
                    onClick={() => void handleMarkItemRead(item)}
                  >
                    <div className="message-row__avatar">
                      {item.sender ? (
                        <Link to={`/space/${item.sender.id}`} onClick={(e) => e.stopPropagation()}>
                          <UserAvatar
                            src={item.sender.avatar_url}
                            nickname={item.sender.nickname}
                            size={44}
                          />
                        </Link>
                      ) : (
                        <span className="message-row__system-icon">系</span>
                      )}
                    </div>

                    <div className="message-row__body">
                      <div className="message-row__top">
                        {item.sender ? (
                          <Link
                            to={`/space/${item.sender.id}`}
                            className="message-row__sender"
                            onClick={(e) => e.stopPropagation()}
                          >
                            {item.sender.nickname}
                          </Link>
                        ) : (
                          <span className="message-row__sender">系统通知</span>
                        )}
                        <span className="message-row__action">{notifyTypeLabel(item.notify_type)}</span>
                        {!item.is_read && <span className="message-row__dot" aria-label="未读" />}
                      </div>

                      <p className="message-row__content">{item.content}</p>
                      <div className="message-row__meta">
                        <span>{formatDateShort(item.created_at)}</span>
                        {!item.is_read && (
                          <button
                            type="button"
                            className="message-row__mark-btn"
                            onClick={(e) => {
                              e.stopPropagation()
                              void handleMarkItemRead(item)
                            }}
                          >
                            标为已读
                          </button>
                        )}
                      </div>
                    </div>

                    {item.video && (
                      <Link
                        to={`/video/${item.video.bv_id}`}
                        className="message-row__video"
                        onClick={() => void handleMarkItemRead(item)}
                      >
                        {item.video.cover_url ? (
                          <img src={item.video.cover_url} alt={item.video.title} />
                        ) : (
                          <span>{item.video.title}</span>
                        )}
                      </Link>
                    )}
                  </article>
                ))}

                <div className="messages-load-more">
                  {errorMsg && <span className="messages-load-more__error">{errorMsg}</span>}
                  {hasMore && nextCursor ? (
                    <button
                      type="button"
                      className="messages-load-more__btn"
                      disabled={loadingMore}
                      onClick={() => void handleLoadMore()}
                    >
                      {loadingMore ? '正在加载更多...' : '加载更多'}
                    </button>
                  ) : (
                    <span className="messages-load-more__end">已展示全部消息</span>
                  )}
                </div>
              </div>
            )}
          </section>}
        </main>
      )}
    </div>
  )
}
