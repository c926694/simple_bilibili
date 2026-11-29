import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { ApiError } from '../../api/client'
import { interactionApi } from '../../api/interaction'
import { socialApi } from '../../api/social'
import { userApi } from '../../api/user'
import { videoApi } from '../../api/video'
import { BiliHeader } from '../../components/BiliHeader/BiliHeader'
import { DynamicCard } from '../../components/DynamicCard/DynamicCard'
import { FollowButton } from '../../components/FollowButton/FollowButton'
import { UserAvatar } from '../../components/UserAvatar/UserAvatar'
import { VideoCard } from '../../components/VideoCard/VideoCard'
import { useAuth } from '../../context/AuthContext'
import type { FavoriteFolder } from '../../types/interaction'
import type { DynamicItem, DynamicTypeFilter, FollowRelationItem } from '../../types/social'
import type { PublicUserProfile } from '../../types/user'
import type { VideoSortOption, VideoSummary } from '../../types/video'
import './SpacePage.css'

type SpaceTab = 'videos' | 'dynamics' | 'favorites' | 'following' | 'followers'

const SPACE_VIDEO_PAGE_SIZE = 18
const SPACE_SOCIAL_PAGE_SIZE = 20

const SPACE_SORT_OPTIONS: { value: VideoSortOption; label: string }[] = [
  { value: 'latest', label: '最新发布' },
  { value: 'play', label: '最多播放' },
]

const SPACE_DYNAMIC_TYPES: { value: DynamicTypeFilter; label: string }[] = [
  { value: 'all', label: '全部' },
  { value: 'video', label: '视频投稿' },
  { value: 'text', label: '图文动态' },
]

function parseSpaceTab(raw: string | null): SpaceTab {
  if (raw === 'dynamics' || raw === 'favorites' || raw === 'following' || raw === 'followers') {
    return raw
  }
  return 'videos'
}

function appendUniqueVideos(prev: VideoSummary[], incoming: VideoSummary[]): VideoSummary[] {
  const seen = new Set(prev.map((item) => item.bv_id))
  const merged = [...prev]
  for (const item of incoming) {
    if (!seen.has(item.bv_id)) {
      seen.add(item.bv_id)
      merged.push(item)
    }
  }
  return merged
}

function appendUniqueById<T extends { id: string }>(prev: T[], incoming: T[]): T[] {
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

function appendUniqueRelations(
  prev: FollowRelationItem[],
  incoming: FollowRelationItem[],
): FollowRelationItem[] {
  const seen = new Set(prev.map((item) => item.user.id))
  const merged = [...prev]
  for (const item of incoming) {
    if (!seen.has(item.user.id)) {
      seen.add(item.user.id)
      merged.push(item)
    }
  }
  return merged
}

export function SpacePage() {
  const { id } = useParams<{ id: string }>()
  const [searchParams, setSearchParams] = useSearchParams()
  const { user } = useAuth()

  const activeTab: SpaceTab = parseSpaceTab(searchParams.get('tab'))

  const [profile, setProfile] = useState<PublicUserProfile | null>(null)
  const [videoSort, setVideoSort] = useState<VideoSortOption>('latest')
  const [videos, setVideos] = useState<VideoSummary[]>([])
  const [videoTotal, setVideoTotal] = useState(0)
  const [videoNextCursor, setVideoNextCursor] = useState('')
  const [videoHasMore, setVideoHasMore] = useState(false)
  const [videosLoading, setVideosLoading] = useState(false)
  const [videosLoadingMore, setVideosLoadingMore] = useState(false)
  const [videosLoadMoreError, setVideosLoadMoreError] = useState('')
  const [loading, setLoading] = useState(true)
  const [errorMsg, setErrorMsg] = useState('')

  // 空间动态状态
  const [dynType, setDynType] = useState<DynamicTypeFilter>('all')
  const [dynamics, setDynamics] = useState<DynamicItem[]>([])
  const [dynTotal, setDynTotal] = useState(0)
  const [dynNextCursor, setDynNextCursor] = useState('')
  const [dynHasMore, setDynHasMore] = useState(false)
  const [dynLoading, setDynLoading] = useState(false)
  const [dynLoadingMore, setDynLoadingMore] = useState(false)
  const [dynError, setDynError] = useState('')
  const [deletingDynId, setDeletingDynId] = useState('')

  // 关注与粉丝列表状态
  const [relations, setRelations] = useState<FollowRelationItem[]>([])
  const [relTotal, setRelTotal] = useState(0)
  const [relNextCursor, setRelNextCursor] = useState('')
  const [relHasMore, setRelHasMore] = useState(false)
  const [relLoading, setRelLoading] = useState(false)
  const [relLoadingMore, setRelLoadingMore] = useState(false)
  const [relError, setRelError] = useState('')

  // 收藏夹状态
  const [folders, setFolders] = useState<FavoriteFolder[]>([])
  const [foldersLoading, setFoldersLoading] = useState(false)
  const [selectedFolderId, setSelectedFolderId] = useState<string>('')
  const [folderVideos, setFolderVideos] = useState<VideoSummary[]>([])
  const [folderVideosLoading, setFolderVideosLoading] = useState(false)
  const [folderNotice, setFolderNotice] = useState('')

  const [newTitle, setNewTitle] = useState('')
  const [newPublic, setNewPublic] = useState(true)
  const [editingFolderId, setEditingFolderId] = useState('')
  const [editTitle, setEditTitle] = useState('')
  const [editPublic, setEditPublic] = useState(true)

  useEffect(() => {
    if (!id) {
      setErrorMsg('缺少用户 ID')
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setErrorMsg('')
    userApi
      .getPublicUser(id)
      .then((data) => {
        if (!cancelled) {
          setProfile(data)
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setProfile(null)
          setErrorMsg(err instanceof ApiError ? err.message : '加载用户主页失败')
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
  }, [id])

  const isSelf = Boolean(user && profile && user.id === profile.id)

  useEffect(() => {
    if (!id || !profile) {
      return
    }
    let cancelled = false
    setVideosLoading(true)
    setVideosLoadMoreError('')
    setVideoNextCursor('')
    setVideoHasMore(false)
    videoApi
      .listUserVideos(id, { sort: videoSort, page_size: SPACE_VIDEO_PAGE_SIZE })
      .then((res) => {
        if (!cancelled) {
          setVideos(res.items)
          setVideoTotal(res.total)
          setVideoNextCursor(res.next_cursor || '')
          setVideoHasMore(Boolean(res.has_more && res.next_cursor))
        }
      })
      .catch(() => {
        if (!cancelled) {
          setVideos([])
          setVideoTotal(0)
          setVideoNextCursor('')
          setVideoHasMore(false)
        }
      })
      .finally(() => {
        if (!cancelled) {
          setVideosLoading(false)
        }
      })
    return () => {
      cancelled = true
    }
  }, [id, profile?.id, videoSort])

  // 加载空间动态
  useEffect(() => {
    if (!id || !profile?.id || activeTab !== 'dynamics') {
      return
    }
    let cancelled = false
    setDynLoading(true)
    setDynError('')
    setDynNextCursor('')
    setDynHasMore(false)
    socialApi
      .listUserDynamics(id, { type: dynType, page_size: SPACE_SOCIAL_PAGE_SIZE })
      .then((res) => {
        if (!cancelled) {
          setDynamics(res.items)
          setDynTotal(res.total)
          setDynNextCursor(res.next_cursor || '')
          setDynHasMore(Boolean(res.has_more && res.next_cursor))
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setDynamics([])
          setDynTotal(0)
          setDynError(err instanceof ApiError ? err.message : '加载空间动态失败')
        }
      })
      .finally(() => {
        if (!cancelled) {
          setDynLoading(false)
        }
      })
    return () => {
      cancelled = true
    }
  }, [id, profile?.id, activeTab, dynType])

  // 加载关注 / 粉丝列表
  useEffect(() => {
    if (!id || !profile?.id || (activeTab !== 'following' && activeTab !== 'followers')) {
      return
    }
    let cancelled = false
    setRelLoading(true)
    setRelError('')
    setRelNextCursor('')
    setRelHasMore(false)
    const request =
      activeTab === 'following'
        ? socialApi.listFollowing(id, { page_size: SPACE_SOCIAL_PAGE_SIZE })
        : socialApi.listFollowers(id, { page_size: SPACE_SOCIAL_PAGE_SIZE })
    request
      .then((res) => {
        if (!cancelled) {
          setRelations(res.items)
          setRelTotal(res.total)
          setRelNextCursor(res.next_cursor || '')
          setRelHasMore(Boolean(res.has_more && res.next_cursor))
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setRelations([])
          setRelTotal(0)
          setRelError(err instanceof ApiError ? err.message : '加载关系列表失败')
        }
      })
      .finally(() => {
        if (!cancelled) {
          setRelLoading(false)
        }
      })
    return () => {
      cancelled = true
    }
  }, [id, profile?.id, activeTab])

  const handleLoadMoreDynamics = async () => {
    if (!id || dynLoadingMore || !dynHasMore || !dynNextCursor) {
      return
    }
    setDynLoadingMore(true)
    setDynError('')
    try {
      const res = await socialApi.listUserDynamics(id, {
        type: dynType,
        cursor: dynNextCursor,
        page_size: SPACE_SOCIAL_PAGE_SIZE,
      })
      setDynamics((prev) => appendUniqueById(prev, res.items))
      setDynTotal(res.total)
      setDynNextCursor(res.next_cursor || '')
      setDynHasMore(Boolean(res.has_more && res.next_cursor))
    } catch {
      setDynError('加载更多动态失败，请重试')
    } finally {
      setDynLoadingMore(false)
    }
  }

  const handleDeleteSpaceDynamic = async (item: DynamicItem) => {
    if (!window.confirm('确认删除这条动态吗？删除后无法恢复。')) {
      return
    }
    setDeletingDynId(item.id)
    try {
      await socialApi.deleteDynamic(item.id)
      setDynamics((prev) => prev.filter((entry) => entry.id !== item.id))
      setDynTotal((prev) => Math.max(0, prev - 1))
    } catch (err) {
      setDynError(err instanceof ApiError ? err.message : '删除动态失败')
    } finally {
      setDeletingDynId('')
    }
  }

  const handleLoadMoreRelations = async () => {
    if (
      !id ||
      relLoadingMore ||
      !relHasMore ||
      !relNextCursor ||
      (activeTab !== 'following' && activeTab !== 'followers')
    ) {
      return
    }
    setRelLoadingMore(true)
    setRelError('')
    try {
      const res =
        activeTab === 'following'
          ? await socialApi.listFollowing(id, {
              cursor: relNextCursor,
              page_size: SPACE_SOCIAL_PAGE_SIZE,
            })
          : await socialApi.listFollowers(id, {
              cursor: relNextCursor,
              page_size: SPACE_SOCIAL_PAGE_SIZE,
            })
      setRelations((prev) => appendUniqueRelations(prev, res.items))
      setRelTotal(res.total)
      setRelNextCursor(res.next_cursor || '')
      setRelHasMore(Boolean(res.has_more && res.next_cursor))
    } catch {
      setRelError('加载更多用户失败，请重试')
    } finally {
      setRelLoadingMore(false)
    }
  }

  const handleLoadMoreVideos = async () => {
    if (!id || videosLoadingMore || !videoHasMore || !videoNextCursor) {
      return
    }
    setVideosLoadingMore(true)
    setVideosLoadMoreError('')
    try {
      const res = await videoApi.listUserVideos(id, {
        sort: videoSort,
        cursor: videoNextCursor,
        page_size: SPACE_VIDEO_PAGE_SIZE,
      })
      setVideos((prev) => appendUniqueVideos(prev, res.items))
      setVideoTotal(res.total)
      setVideoNextCursor(res.next_cursor || '')
      setVideoHasMore(Boolean(res.has_more && res.next_cursor))
    } catch {
      setVideosLoadMoreError('加载更多投稿失败，请重试')
    } finally {
      setVideosLoadingMore(false)
    }
  }

  const loadFolders = useCallback(async () => {
    if (!id || !profile) {
      return
    }
    setFoldersLoading(true)
    setFolderNotice('')
    try {
      const list = await interactionApi.listFavoriteFolders(isSelf ? undefined : id)
      setFolders(list)
      setSelectedFolderId((prev) =>
        list.some((item) => item.id === prev) ? prev : (list[0]?.id ?? ''),
      )
    } catch (err) {
      setFolders([])
      setFolderNotice(err instanceof ApiError ? err.message : '加载收藏夹失败')
    } finally {
      setFoldersLoading(false)
    }
  }, [id, profile, isSelf])

  useEffect(() => {
    if (activeTab === 'favorites' && profile) {
      void loadFolders()
    }
  }, [activeTab, profile, loadFolders])

  useEffect(() => {
    if (activeTab !== 'favorites' || !selectedFolderId) {
      setFolderVideos([])
      return
    }
    let cancelled = false
    setFolderVideosLoading(true)
    interactionApi
      .listFavoriteFolderVideos(selectedFolderId, { page: 1, page_size: 24 })
      .then((res) => {
        if (!cancelled) {
          setFolderVideos(res.items)
        }
      })
      .catch(() => {
        if (!cancelled) {
          setFolderVideos([])
        }
      })
      .finally(() => {
        if (!cancelled) {
          setFolderVideosLoading(false)
        }
      })
    return () => {
      cancelled = true
    }
  }, [activeTab, selectedFolderId])

  const switchTab = (tab: SpaceTab) => {
    if (tab === 'videos') {
      setSearchParams({})
    } else {
      setSearchParams({ tab })
    }
  }

  const handleCreateFolder = async (event: FormEvent) => {
    event.preventDefault()
    const trimmed = newTitle.trim()
    if (!trimmed) {
      return
    }
    setFolderNotice('')
    try {
      const created = await interactionApi.createFavoriteFolder(trimmed, newPublic)
      setNewTitle('')
      setFolders((prev) => [...prev, created])
      setSelectedFolderId(created.id)
    } catch (err) {
      setFolderNotice(err instanceof ApiError ? err.message : '创建收藏夹失败')
    }
  }

  const handleSaveEditFolder = async (event: FormEvent) => {
    event.preventDefault()
    if (!editingFolderId || !editTitle.trim()) {
      return
    }
    try {
      const updated = await interactionApi.updateFavoriteFolder(
        editingFolderId,
        editTitle.trim(),
        editPublic,
      )
      setFolders((prev) => prev.map((f) => (f.id === updated.id ? updated : f)))
      setEditingFolderId('')
    } catch (err) {
      setFolderNotice(err instanceof ApiError ? err.message : '修改收藏夹失败')
    }
  }

  const handleDeleteFolder = async (folder: FavoriteFolder) => {
    if (!window.confirm(`确认删除收藏夹「${folder.title}」吗？`)) {
      return
    }
    try {
      await interactionApi.deleteFavoriteFolder(folder.id)
      await loadFolders()
    } catch (err) {
      setFolderNotice(err instanceof ApiError ? err.message : '删除收藏夹失败')
    }
  }

  const activeFolder = folders.find((f) => f.id === selectedFolderId) ?? null

  return (
    <div className="space-page">
      <BiliHeader />

      <main className="space-container">
        {loading ? (
          <div className="space-skeleton" aria-label="正在加载个人空间">
            <div className="bili-skeleton space-skeleton__banner" />
            <div className="bili-skeleton space-skeleton__tabs" />
            <div className="space-body">
              <div className="space-card">
                <div className="bili-skeleton space-skeleton__heading" />
                <div className="space-videos-grid">
                  {Array.from({ length: 6 }).map((_, idx) => (
                    <div key={idx}>
                      <div className="bili-skeleton space-skeleton__thumb" />
                      <div className="bili-skeleton space-skeleton__line" />
                    </div>
                  ))}
                </div>
              </div>
              <div className="bili-skeleton space-skeleton__aside" />
            </div>
          </div>
        ) : errorMsg || !profile ? (
          <div className="space-card space-empty">{errorMsg || '用户不存在'}</div>
        ) : (
          <>
            <section className="space-banner">
              <div className="space-banner__user">
                <UserAvatar
                  src={profile.avatar_url}
                  nickname={profile.nickname}
                  size={74}
                  className="space-banner__avatar"
                />
                <div>
                  <div className="space-banner__name-row">
                    <h1 className="space-banner__name">{profile.nickname}</h1>
                    <span className="space-banner__uid">UID {profile.id}</span>
                  </div>
                  <p className="space-banner__bio">
                    {profile.bio || '这个人很懒，什么都没有写'}
                  </p>
                </div>
              </div>

              {isSelf ? (
                <div className="space-banner__actions">
                  <Link to="/upload?tab=manage" className="space-banner__btn space-banner__btn--ghost">
                    稿件管理
                  </Link>
                  <Link to="/account" className="space-banner__btn">
                    编辑资料
                  </Link>
                </div>
              ) : (
                <div className="space-banner__actions">
                  <Link to={`/messages?tab=private&peer=${profile.id}`} className="space-banner__btn space-banner__btn--ghost">
                    私信
                  </Link>
                  <FollowButton
                    targetUserId={profile.id}
                    fetchStatus
                    onChanged={(result) =>
                      setProfile((prev) =>
                        prev ? { ...prev, follower_count: result.follower_count } : prev,
                      )
                    }
                  />
                </div>
              )}
            </section>

            <section className="space-tabs-bar">
              <div className="space-tabs">
                <button
                  type="button"
                  className={`space-tab ${activeTab === 'videos' ? 'space-tab--active' : ''}`}
                  onClick={() => switchTab('videos')}
                >
                  投稿 ({videoTotal})
                </button>
                <button
                  type="button"
                  className={`space-tab ${activeTab === 'dynamics' ? 'space-tab--active' : ''}`}
                  onClick={() => switchTab('dynamics')}
                >
                  动态
                </button>
                <button
                  type="button"
                  className={`space-tab ${activeTab === 'favorites' ? 'space-tab--active' : ''}`}
                  onClick={() => switchTab('favorites')}
                >
                  收藏
                </button>
                <button
                  type="button"
                  className={`space-tab ${activeTab === 'following' ? 'space-tab--active' : ''}`}
                  onClick={() => switchTab('following')}
                >
                  关注 ({profile.following_count})
                </button>
                <button
                  type="button"
                  className={`space-tab ${activeTab === 'followers' ? 'space-tab--active' : ''}`}
                  onClick={() => switchTab('followers')}
                >
                  粉丝 ({profile.follower_count})
                </button>
              </div>

              <div className="space-stats">
                <button
                  type="button"
                  className="space-stat"
                  onClick={() => switchTab('following')}
                >
                  <span className="space-stat__label">关注数</span>
                  <span className="space-stat__num">{profile.following_count}</span>
                </button>
                <button
                  type="button"
                  className="space-stat"
                  onClick={() => switchTab('followers')}
                >
                  <span className="space-stat__label">粉丝数</span>
                  <span className="space-stat__num">{profile.follower_count}</span>
                </button>
              </div>
            </section>

            {activeTab === 'videos' ? (
              <section className="space-body">
                <div className="space-card">
                  <div className="space-card__header">
                    <h2 className="space-card__title">TA 的视频投稿（{videoTotal}）</h2>
                    <div className="space-sort-tabs">
                      {SPACE_SORT_OPTIONS.map((opt) => (
                        <button
                          key={opt.value}
                          type="button"
                          className={`space-sort-btn ${videoSort === opt.value ? 'space-sort-btn--active' : ''}`}
                          onClick={() => setVideoSort(opt.value)}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </div>
                  {videosLoading ? (
                    <div className="space-empty">正在加载视频列表...</div>
                  ) : videos.length === 0 ? (
                    <div className="space-empty">暂无已发布的投稿视频</div>
                  ) : (
                    <>
                      <div className="space-videos-grid">
                        {videos.map((item) => (
                          <VideoCard key={item.bv_id} video={item} />
                        ))}
                      </div>
                      <div className="space-load-more">
                        {videosLoadMoreError && (
                          <span className="space-load-more__error">{videosLoadMoreError}</span>
                        )}
                        {videoHasMore ? (
                          <button
                            type="button"
                            className="space-load-more__btn"
                            disabled={videosLoadingMore}
                            onClick={() => void handleLoadMoreVideos()}
                          >
                            {videosLoadingMore ? '正在加载更多...' : '加载更多'}
                          </button>
                        ) : (
                          <span className="space-load-more__end">已经到底啦</span>
                        )}
                      </div>
                    </>
                  )}
                </div>

                <aside className="space-card">
                  <h2 className="space-card__title">个人资料</h2>
                  <div className="space-meta-list">
                    <div>UID：{profile.id}</div>
                    <div>已发布投稿：{videoTotal} 个</div>
                    <div>注册时间：{profile.created_at.slice(0, 10)}</div>
                  </div>
                </aside>
              </section>
            ) : activeTab === 'dynamics' ? (
              <section className="space-body">
                <div className="space-card">
                  <div className="space-card__header">
                    <h2 className="space-card__title">
                      {isSelf ? '我的动态' : 'TA 的动态'}（{dynTotal}）
                    </h2>
                    <div className="space-sort-tabs">
                      {SPACE_DYNAMIC_TYPES.map((opt) => (
                        <button
                          key={opt.value}
                          type="button"
                          className={`space-sort-btn ${dynType === opt.value ? 'space-sort-btn--active' : ''}`}
                          onClick={() => setDynType(opt.value)}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </div>
                  {dynLoading ? (
                    <div className="space-empty">正在加载动态...</div>
                  ) : dynError && dynamics.length === 0 ? (
                    <div className="space-empty">{dynError}</div>
                  ) : dynamics.length === 0 ? (
                    <div className="space-empty">暂无动态内容</div>
                  ) : (
                    <>
                      <div className="space-dynamics-list">
                        {dynamics.map((item) => (
                          <DynamicCard
                            key={item.id}
                            item={item}
                            canDelete={isSelf}
                            deleting={deletingDynId === item.id}
                            onDelete={(target) => void handleDeleteSpaceDynamic(target)}
                          />
                        ))}
                      </div>
                      <div className="space-load-more">
                        {dynError && <span className="space-load-more__error">{dynError}</span>}
                        {dynHasMore && dynNextCursor ? (
                          <button
                            type="button"
                            className="space-load-more__btn"
                            disabled={dynLoadingMore}
                            onClick={() => void handleLoadMoreDynamics()}
                          >
                            {dynLoadingMore ? '正在加载更多...' : '加载更多'}
                          </button>
                        ) : (
                          <span className="space-load-more__end">已经到底啦</span>
                        )}
                      </div>
                    </>
                  )}
                </div>

                <aside className="space-card">
                  <h2 className="space-card__title">动态广场</h2>
                  <div className="space-meta-list">
                    <p>前往动态广场发布图文动态或查看全部关注的最新更新。</p>
                    <Link to="/dynamics" className="space-side-cta">
                      进入动态广场
                    </Link>
                  </div>
                </aside>
              </section>
            ) : activeTab === 'following' || activeTab === 'followers' ? (
              <section className="space-social-wrap">
                <div className="space-card">
                  <h2 className="space-card__title">
                    {activeTab === 'following'
                      ? `${isSelf ? '我的关注' : 'TA 的关注'}（${relTotal}）`
                      : `${isSelf ? '我的粉丝' : 'TA 的粉丝'}（${relTotal}）`}
                  </h2>
                  {relLoading ? (
                    <div className="space-empty">正在加载用户列表...</div>
                  ) : relError && relations.length === 0 ? (
                    <div className="space-empty">{relError}</div>
                  ) : relations.length === 0 ? (
                    <div className="space-empty">
                      {activeTab === 'following' ? '还没有关注任何 UP 主' : '还没有粉丝'}
                    </div>
                  ) : (
                    <>
                      <div className="space-rel-list">
                        {relations.map((rel) => (
                          <div key={rel.user.id} className="space-rel-item">
                            <Link to={`/space/${rel.user.id}`} className="space-rel-item__user">
                              <UserAvatar
                                src={rel.user.avatar_url}
                                nickname={rel.user.nickname}
                                size={48}
                              />
                              <div className="space-rel-item__info">
                                <div className="space-rel-item__name">{rel.user.nickname}</div>
                                <div className="space-rel-item__bio">
                                  {rel.user.bio || `粉丝 ${rel.user.follower_count} · 关注 ${rel.user.following_count}`}
                                </div>
                              </div>
                            </Link>
                            <FollowButton
                              targetUserId={rel.user.id}
                              initialFollowing={rel.is_following}
                              initialMutual={rel.is_mutual}
                              size="sm"
                              onChanged={(result) => {
                                setRelations((prev) =>
                                  prev.map((item) =>
                                    item.user.id === rel.user.id
                                      ? {
                                          ...item,
                                          is_following: result.is_following,
                                          is_mutual: result.is_mutual,
                                          user: {
                                            ...item.user,
                                            follower_count: result.follower_count,
                                          },
                                        }
                                      : item,
                                  ),
                                )
                                if (isSelf) {
                                  setProfile((prev) =>
                                    prev
                                      ? { ...prev, following_count: result.following_count }
                                      : prev,
                                  )
                                }
                              }}
                            />
                          </div>
                        ))}
                      </div>
                      <div className="space-load-more">
                        {relError && <span className="space-load-more__error">{relError}</span>}
                        {relHasMore && relNextCursor ? (
                          <button
                            type="button"
                            className="space-load-more__btn"
                            disabled={relLoadingMore}
                            onClick={() => void handleLoadMoreRelations()}
                          >
                            {relLoadingMore ? '正在加载更多...' : '加载更多'}
                          </button>
                        ) : (
                          <span className="space-load-more__end">已经到底啦</span>
                        )}
                      </div>
                    </>
                  )}
                </div>
              </section>
            ) : (
              <section className="space-fav-layout">
                <aside className="space-card space-fav-sidebar">
                  <h2 className="space-card__title">
                    {isSelf ? '我的收藏夹' : 'TA 的公开收藏夹'}
                  </h2>

                  {isSelf && (
                    <form className="space-fav-create" onSubmit={handleCreateFolder}>
                      <input
                        type="text"
                        value={newTitle}
                        maxLength={64}
                        onChange={(e) => setNewTitle(e.target.value)}
                        placeholder="新建收藏夹名称"
                        aria-label="新建收藏夹名称"
                      />
                      <div className="space-fav-create__row">
                        <label>
                          <input
                            type="checkbox"
                            checked={newPublic}
                            onChange={(e) => setNewPublic(e.target.checked)}
                          />
                          公开可见
                        </label>
                        <button type="submit">创建</button>
                      </div>
                    </form>
                  )}

                  {folderNotice && <div className="space-fav-notice">{folderNotice}</div>}

                  {foldersLoading ? (
                    <div className="space-empty">加载中...</div>
                  ) : folders.length === 0 ? (
                    <div className="space-empty">暂无收藏夹</div>
                  ) : (
                    <ul className="space-fav-list">
                      {folders.map((folder) => {
                        const active = folder.id === selectedFolderId
                        const isEditing = editingFolderId === folder.id
                        return (
                          <li key={folder.id} className="space-fav-item-wrap">
                            <button
                              type="button"
                              className={`space-fav-item ${active ? 'space-fav-item--active' : ''}`}
                              onClick={() => setSelectedFolderId(folder.id)}
                            >
                              <span className="space-fav-item__name">
                                {folder.title}
                                {!folder.is_public && <em>私密</em>}
                              </span>
                              <span className="space-fav-item__count">{folder.item_count}</span>
                            </button>

                            {isSelf && (
                              <div className="space-fav-item__ops">
                                <button
                                  type="button"
                                  onClick={() => {
                                    setEditingFolderId(isEditing ? '' : folder.id)
                                    setEditTitle(folder.title)
                                    setEditPublic(folder.is_public)
                                  }}
                                >
                                  {isEditing ? '取消' : '编辑'}
                                </button>
                                {!folder.is_default && (
                                  <button
                                    type="button"
                                    className="space-fav-del"
                                    onClick={() => void handleDeleteFolder(folder)}
                                  >
                                    删除
                                  </button>
                                )}
                              </div>
                            )}

                            {isEditing && (
                              <form className="space-fav-edit" onSubmit={handleSaveEditFolder}>
                                <input
                                  type="text"
                                  value={editTitle}
                                  maxLength={64}
                                  onChange={(e) => setEditTitle(e.target.value)}
                                />
                                <label>
                                  <input
                                    type="checkbox"
                                    checked={editPublic}
                                    onChange={(e) => setEditPublic(e.target.checked)}
                                  />
                                  公开
                                </label>
                                <button type="submit">保存</button>
                              </form>
                            )}
                          </li>
                        )
                      })}
                    </ul>
                  )}
                </aside>

                <div className="space-card">
                  <h2 className="space-card__title">
                    {activeFolder
                      ? `${activeFolder.title}（${activeFolder.item_count}）`
                      : '收藏视频'}
                  </h2>
                  {folderVideosLoading ? (
                    <div className="space-empty">正在加载收藏视频...</div>
                  ) : folderVideos.length === 0 ? (
                    <div className="space-empty">该收藏夹下还没有视频</div>
                  ) : (
                    <div className="space-videos-grid">
                      {folderVideos.map((item) => (
                        <VideoCard key={item.bv_id} video={item} />
                      ))}
                    </div>
                  )}
                </div>
              </section>
            )}
          </>
        )}
      </main>
    </div>
  )
}
