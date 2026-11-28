import { useCallback, useEffect, useRef, useState, type ChangeEvent, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { ApiError } from '../../api/client'
import { socialApi } from '../../api/social'
import { uploadApi } from '../../api/upload'
import { BiliHeader } from '../../components/BiliHeader/BiliHeader'
import { DynamicCard } from '../../components/DynamicCard/DynamicCard'
import { UserAvatar } from '../../components/UserAvatar/UserAvatar'
import { useAuth } from '../../context/AuthContext'
import type { DynamicItem, DynamicTypeFilter, FollowRelationItem } from '../../types/social'
import './DynamicsPage.css'

const ALLOWED_IMAGE_TYPES = ['image/jpeg', 'image/png', 'image/webp', 'image/gif']
const MAX_IMAGE_BYTES = 5 * 1024 * 1024
const MAX_IMAGES = 9
const FEED_PAGE_SIZE = 20

interface PendingImage {
  id: string
  file: File
  previewUrl: string
}

const FEED_TABS: { value: DynamicTypeFilter; label: string }[] = [
  { value: 'all', label: '全部' },
  { value: 'video', label: '视频投稿' },
  { value: 'text', label: '图文动态' },
]

function appendUniqueDynamics(prev: DynamicItem[], incoming: DynamicItem[]): DynamicItem[] {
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

export function DynamicsPage() {
  const { user, initializing, openAuthModal } = useAuth()
  const fileInputRef = useRef<HTMLInputElement | null>(null)
  const pendingImagesRef = useRef<PendingImage[]>([])

  const [followingList, setFollowingList] = useState<FollowRelationItem[]>([])
  const [selectedAuthorId, setSelectedAuthorId] = useState<string>('')
  const [typeFilter, setTypeFilter] = useState<DynamicTypeFilter>('all')

  const [items, setItems] = useState<DynamicItem[]>([])
  const [nextCursor, setNextCursor] = useState('')
  const [hasMore, setHasMore] = useState(false)
  const [loading, setLoading] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [feedError, setFeedError] = useState('')
  const [deletingId, setDeletingId] = useState('')

  // 发布图文动态状态
  const [content, setContent] = useState('')
  const [pendingImages, setPendingImages] = useState<PendingImage[]>([])
  const [publishing, setPublishing] = useState(false)
  const [publishNotice, setPublishNotice] = useState<{
    type: 'success' | 'error'
    text: string
  } | null>(null)

  useEffect(() => {
    pendingImagesRef.current = pendingImages
  }, [pendingImages])

  useEffect(() => {
    return () => {
      for (const img of pendingImagesRef.current) {
        URL.revokeObjectURL(img.previewUrl)
      }
    }
  }, [])

  useEffect(() => {
    if (!user) {
      setFollowingList([])
      return
    }
    let cancelled = false
    socialApi
      .listFollowing(user.id, { page_size: 30 })
      .then((res) => {
        if (!cancelled) {
          setFollowingList(res.items)
        }
      })
      .catch(() => {
        if (!cancelled) {
          setFollowingList([])
        }
      })
    return () => {
      cancelled = true
    }
  }, [user?.id])

  const loadFeed = useCallback(async () => {
    if (!user) {
      return
    }
    setLoading(true)
    setFeedError('')
    setNextCursor('')
    setHasMore(false)
    try {
      const res = await socialApi.listDynamicFeed({
        type: typeFilter,
        author_id: selectedAuthorId || undefined,
        page_size: FEED_PAGE_SIZE,
      })
      setItems(res.items)
      setNextCursor(res.next_cursor || '')
      setHasMore(Boolean(res.has_more && res.next_cursor))
    } catch (err) {
      setItems([])
      setFeedError(err instanceof ApiError ? err.message : '加载动态流失败，请稍后重试')
    } finally {
      setLoading(false)
    }
  }, [user, typeFilter, selectedAuthorId])

  useEffect(() => {
    if (user) {
      void loadFeed()
    }
  }, [user, loadFeed])

  const handleLoadMore = async () => {
    if (!user || loadingMore || !hasMore || !nextCursor) {
      return
    }
    setLoadingMore(true)
    setFeedError('')
    try {
      const res = await socialApi.listDynamicFeed({
        type: typeFilter,
        author_id: selectedAuthorId || undefined,
        cursor: nextCursor,
        page_size: FEED_PAGE_SIZE,
      })
      setItems((prev) => appendUniqueDynamics(prev, res.items))
      setNextCursor(res.next_cursor || '')
      setHasMore(Boolean(res.has_more && res.next_cursor))
    } catch (err) {
      setFeedError(err instanceof ApiError ? err.message : '加载更多动态失败，请重试')
    } finally {
      setLoadingMore(false)
    }
  }

  const handlePickImages = (event: ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(event.target.files ?? [])
    event.target.value = ''
    if (files.length === 0) {
      return
    }
    setPublishNotice(null)
    const remaining = MAX_IMAGES - pendingImages.length
    if (remaining <= 0) {
      setPublishNotice({ type: 'error', text: `最多上传 ${MAX_IMAGES} 张配图` })
      return
    }
    const nextBatch: PendingImage[] = []
    for (const file of files.slice(0, remaining)) {
      if (!ALLOWED_IMAGE_TYPES.includes(file.type)) {
        setPublishNotice({ type: 'error', text: '仅支持 JPG、PNG、WebP 或 GIF 图片' })
        continue
      }
      if (file.size > MAX_IMAGE_BYTES) {
        setPublishNotice({ type: 'error', text: '单张配图大小不能超过 5MB' })
        continue
      }
      nextBatch.push({
        id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        file,
        previewUrl: URL.createObjectURL(file),
      })
    }
    if (nextBatch.length > 0) {
      setPendingImages((prev) => [...prev, ...nextBatch])
    }
  }

  const handleRemoveImage = (targetId: string) => {
    setPendingImages((prev) => {
      const target = prev.find((img) => img.id === targetId)
      if (target) {
        URL.revokeObjectURL(target.previewUrl)
      }
      return prev.filter((img) => img.id !== targetId)
    })
  }

  const handlePublish = async (event: FormEvent) => {
    event.preventDefault()
    if (!user || publishing) {
      return
    }
    const trimmed = content.trim()
    if (!trimmed && pendingImages.length === 0) {
      setPublishNotice({ type: 'error', text: '请输入动态内容或选择配图' })
      return
    }
    setPublishing(true)
    setPublishNotice(null)
    try {
      const uploadedUrls: string[] = []
      for (const img of pendingImages) {
        const res = await uploadApi.uploadImageDirect('dynamic', img.file)
        uploadedUrls.push(res.public_url)
      }
      const created = await socialApi.createDynamic({
        content: trimmed,
        image_urls: uploadedUrls,
      })
      for (const img of pendingImages) {
        URL.revokeObjectURL(img.previewUrl)
      }
      setContent('')
      setPendingImages([])
      setPublishNotice({ type: 'success', text: '动态发布成功' })
      if ((typeFilter === 'all' || typeFilter === 'text') && (!selectedAuthorId || selectedAuthorId === user.id)) {
        setItems((prev) => [created, ...prev.filter((item) => item.id !== created.id)])
      }
    } catch (err) {
      setPublishNotice({
        type: 'error',
        text: err instanceof ApiError ? err.message : '发布动态失败，请稍后重试',
      })
    } finally {
      setPublishing(false)
    }
  }

  const handleDeleteDynamic = async (item: DynamicItem) => {
    if (!window.confirm('确认删除这条动态吗？删除后无法恢复。')) {
      return
    }
    setDeletingId(item.id)
    try {
      await socialApi.deleteDynamic(item.id)
      setItems((prev) => prev.filter((entry) => entry.id !== item.id))
    } catch (err) {
      setFeedError(err instanceof ApiError ? err.message : '删除动态失败')
    } finally {
      setDeletingId('')
    }
  }

  return (
    <div className="dynamics-page">
      <BiliHeader />

      {initializing ? (
        <div className="dynamics-guest">正在加载动态广场...</div>
      ) : !user ? (
        <div className="dynamics-guest">
          <h2>登录后查看关注动态</h2>
          <p>关注喜欢的 UP 主，第一时间看到新投稿视频与图文动态。</p>
          <button
            type="button"
            className="dynamics-login-btn"
            onClick={() => openAuthModal('login')}
          >
            立即登录
          </button>
        </div>
      ) : (
        <main className="dynamics-layout">
          <aside className="dynamics-left">
            <section className="dynamics-profile-card">
              <Link to={`/space/${user.id}`} className="dynamics-profile-card__head">
                <UserAvatar src={user.avatar_url} nickname={user.nickname} size={52} />
                <div className="dynamics-profile-card__info">
                  <div className="dynamics-profile-card__name">{user.nickname}</div>
                  <div className="dynamics-profile-card__uid">UID {user.id}</div>
                </div>
              </Link>
              <div className="dynamics-profile-card__stats">
                <Link to={`/space/${user.id}?tab=following`}>
                  <strong>{user.following_count}</strong>
                  <span>关注</span>
                </Link>
                <Link to={`/space/${user.id}?tab=followers`}>
                  <strong>{user.follower_count}</strong>
                  <span>粉丝</span>
                </Link>
                <Link to={`/space/${user.id}?tab=dynamics`}>
                  <strong>空间</strong>
                  <span>动态</span>
                </Link>
              </div>
            </section>

            <section className="dynamics-following-card">
              <div className="dynamics-following-card__head">
                <h2>我的关注</h2>
                <Link to={`/space/${user.id}?tab=following`}>全部</Link>
              </div>
              <div className="dynamics-following-list">
                <button
                  type="button"
                  className={`dynamics-following-item ${selectedAuthorId === '' ? 'dynamics-following-item--active' : ''}`}
                  onClick={() => setSelectedAuthorId('')}
                >
                  <span className="dynamics-following-item__all">全</span>
                  <span className="dynamics-following-item__name">全部动态</span>
                </button>
                <button
                  type="button"
                  className={`dynamics-following-item ${selectedAuthorId === user.id ? 'dynamics-following-item--active' : ''}`}
                  onClick={() => setSelectedAuthorId(user.id)}
                >
                  <UserAvatar src={user.avatar_url} nickname={user.nickname} size={32} />
                  <span className="dynamics-following-item__name">我发布的</span>
                </button>
                {followingList.map((rel) => (
                  <button
                    key={rel.user.id}
                    type="button"
                    className={`dynamics-following-item ${selectedAuthorId === rel.user.id ? 'dynamics-following-item--active' : ''}`}
                    onClick={() => setSelectedAuthorId(rel.user.id)}
                  >
                    <UserAvatar src={rel.user.avatar_url} nickname={rel.user.nickname} size={32} />
                    <span className="dynamics-following-item__name">{rel.user.nickname}</span>
                  </button>
                ))}
              </div>
            </section>
          </aside>

          <section className="dynamics-center">
            <form className="dynamics-composer" onSubmit={handlePublish}>
              <textarea
                className="dynamics-composer__textarea"
                rows={3}
                maxLength={2000}
                value={content}
                onChange={(e) => setContent(e.target.value)}
                placeholder="有什么新鲜事想和大家分享？"
                aria-label="发布图文动态正文"
              />

              {pendingImages.length > 0 && (
                <div className="dynamics-composer__previews">
                  {pendingImages.map((img) => (
                    <div key={img.id} className="dynamics-composer__thumb">
                      <img src={img.previewUrl} alt={img.file.name} />
                      <button
                        type="button"
                        className="dynamics-composer__remove"
                        aria-label={`移除图片 ${img.file.name}`}
                        onClick={() => handleRemoveImage(img.id)}
                      >
                        ×
                      </button>
                    </div>
                  ))}
                </div>
              )}

              <div className="dynamics-composer__footer">
                <div className="dynamics-composer__tools">
                  <input
                    ref={fileInputRef}
                    type="file"
                    accept="image/jpeg,image/png,image/webp,image/gif"
                    multiple
                    onChange={handlePickImages}
                    style={{ display: 'none' }}
                    aria-label="选择动态配图"
                  />
                  <button
                    type="button"
                    className="dynamics-composer__tool-btn"
                    disabled={publishing || pendingImages.length >= MAX_IMAGES}
                    onClick={() => fileInputRef.current?.click()}
                  >
                    图片 ({pendingImages.length}/{MAX_IMAGES})
                  </button>
                  <span className="dynamics-composer__counter">{content.length} / 2000</span>
                </div>

                <button
                  type="submit"
                  className="dynamics-composer__submit"
                  disabled={publishing || (!content.trim() && pendingImages.length === 0)}
                >
                  {publishing ? '发布中...' : '发布'}
                </button>
              </div>

              {publishNotice && (
                <div
                  className={`dynamics-notice dynamics-notice--${publishNotice.type}`}
                  role="status"
                >
                  {publishNotice.text}
                </div>
              )}
            </form>

            <div className="dynamics-tabs-bar">
              {FEED_TABS.map((tab) => (
                <button
                  key={tab.value}
                  type="button"
                  className={`dynamics-tab ${typeFilter === tab.value ? 'dynamics-tab--active' : ''}`}
                  onClick={() => setTypeFilter(tab.value)}
                >
                  {tab.label}
                </button>
              ))}
            </div>

            {loading ? (
              <div className="dynamics-empty">正在加载动态...</div>
            ) : feedError && items.length === 0 ? (
              <div className="dynamics-empty dynamics-empty--error">{feedError}</div>
            ) : items.length === 0 ? (
              <div className="dynamics-empty">
                <p>当前筛选下还没有动态</p>
                <span>去首页发现并关注喜欢的 UP 主，或发布一条图文动态吧</span>
              </div>
            ) : (
              <div className="dynamics-list">
                {items.map((item) => (
                  <DynamicCard
                    key={item.id}
                    item={item}
                    canDelete={item.author.id === user.id}
                    deleting={deletingId === item.id}
                    onDelete={(target) => void handleDeleteDynamic(target)}
                  />
                ))}

                <div className="dynamics-load-more">
                  {feedError && <span className="dynamics-load-more__error">{feedError}</span>}
                  {hasMore && nextCursor ? (
                    <button
                      type="button"
                      className="dynamics-load-more__btn"
                      disabled={loadingMore}
                      onClick={() => void handleLoadMore()}
                    >
                      {loadingMore ? '正在加载更多...' : '加载更多'}
                    </button>
                  ) : (
                    <span className="dynamics-load-more__end">已经到底啦</span>
                  )}
                </div>
              </div>
            )}
          </section>

          <aside className="dynamics-right">
            <section className="dynamics-side-card">
              <h3>快捷入口</h3>
              <div className="dynamics-side-links">
                <Link to="/upload" className="dynamics-side-link">
                  投稿新视频
                </Link>
                <Link to="/messages" className="dynamics-side-link">
                  查看消息中心
                </Link>
                <Link to={`/space/${user.id}`} className="dynamics-side-link">
                  进入个人空间
                </Link>
              </div>
            </section>
          </aside>
        </main>
      )}
    </div>
  )
}
