import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { recommendApi } from '../../api/recommend'
import { videoApi } from '../../api/video'
import { BiliHeader } from '../../components/BiliHeader/BiliHeader'
import { VideoCard } from '../../components/VideoCard/VideoCard'
import { useAuth } from '../../context/AuthContext'
import type { HomeBanner } from '../../types/recommend'
import type { Category, VideoSortOption, VideoSummary } from '../../types/video'
import './HomePage.css'

interface SideChannelItem {
  label: string
  to: string
  icon: 'rank' | 'dynamic' | 'message' | 'upload' | 'history' | 'hot'
}

interface CarouselSlide {
  id: string
  title: string
  imageUrl: string
  href: string
  external: boolean
}

const SIDE_CHANNELS: SideChannelItem[] = [
  { label: '排行榜', to: '/rankings', icon: 'rank' },
  { label: '动态', to: '/dynamics', icon: 'dynamic' },
  { label: '消息中心', to: '/messages', icon: 'message' },
  { label: '创作中心', to: '/upload', icon: 'upload' },
  { label: '观看历史', to: '/history', icon: 'history' },
  { label: '全站热门', to: '/?sort=hot', icon: 'hot' },
]

const SORT_OPTIONS: { value: VideoSortOption; label: string }[] = [
  { value: 'latest', label: '最新发布' },
  { value: 'hot', label: '全站热门' },
  { value: 'play', label: '最多播放' },
  { value: 'danmaku', label: '最多弹幕' },
]

const PAGE_SIZE = 15
const RECOMMEND_PAGE_SIZE = 6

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

function sanitizeBannerHref(raw: string): { href: string; external: boolean } {
  const trimmed = raw.trim()
  if (trimmed.startsWith('/') && !trimmed.startsWith('//')) {
    return { href: trimmed, external: false }
  }
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return { href: parsed.toString(), external: true }
    }
  } catch {
    // 非法 URL 统一回退到首页，避免注入非常规协议链接。
  }
  return { href: '/', external: false }
}

function renderSideIcon(icon: SideChannelItem['icon']) {
  switch (icon) {
    case 'rank':
      return (
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <path
            d="M4 19h16M7 16v-5M12 16V6M17 16v-8"
            stroke="currentColor"
            strokeWidth="1.8"
            strokeLinecap="round"
          />
        </svg>
      )
    case 'dynamic':
      return (
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <path d="M12 5a7 7 0 107 7" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
          <circle cx="17" cy="7" r="2" fill="currentColor" />
        </svg>
      )
    case 'message':
      return (
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <rect x="3" y="5" width="18" height="14" rx="2.5" stroke="currentColor" strokeWidth="1.8" />
          <path d="M5 8l7 5 7-5" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
        </svg>
      )
    case 'upload':
      return (
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <rect x="3" y="5" width="18" height="14" rx="2.5" stroke="currentColor" strokeWidth="1.8" />
          <path d="M10 9.5L15 12l-5 2.5v-5z" fill="currentColor" />
        </svg>
      )
    case 'history':
      return (
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="8" stroke="currentColor" strokeWidth="1.8" />
          <path d="M12 8v4l3 1.8" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
        </svg>
      )
    case 'hot':
      return (
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <path
            d="M12.5 3.5c.7 3-1.6 4.5-1.6 6.8 0 1.3.9 2.2 2.1 2.2 1.6 0 2.7-1.5 2.7-3.4 2 1.6 2.8 4 2.8 6a6.5 6.5 0 11-13 0c0-3.1 1.8-5.7 4.4-7.6-.2 1.5.4 2.5 1.2 3-.4-2.6.4-5 1.4-7z"
            stroke="currentColor"
            strokeWidth="1.6"
            strokeLinejoin="round"
          />
        </svg>
      )
  }
}

export function HomePage() {
  const { user, openAuthModal } = useAuth()
  const [searchParams, setSearchParams] = useSearchParams()

  const activeCategoryId = searchParams.get('category')
    ? Number(searchParams.get('category'))
    : undefined
  const activeSort = (searchParams.get('sort') as VideoSortOption) || 'latest'

  const [categories, setCategories] = useState<Category[]>([])
  const [banners, setBanners] = useState<HomeBanner[]>([])
  const [bannerIndex, setBannerIndex] = useState(0)
  const [carouselPaused, setCarouselPaused] = useState(false)
  const [recommended, setRecommended] = useState<VideoSummary[]>([])
  const [recommendLoading, setRecommendLoading] = useState(false)
  const [recommendNotice, setRecommendNotice] = useState('')
  const seenRecommendIdsRef = useRef<string[]>([])

  const [videos, setVideos] = useState<VideoSummary[]>([])
  const [total, setTotal] = useState(0)
  const [nextCursor, setNextCursor] = useState('')
  const [hasMore, setHasMore] = useState(false)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [errorMsg, setErrorMsg] = useState('')
  const [loadMoreError, setLoadMoreError] = useState('')

  useEffect(() => {
    videoApi
      .listCategories()
      .then(setCategories)
      .catch(() => {})
    recommendApi
      .listHomeBanners()
      .then((list) => {
        setBanners(list)
        setBannerIndex(0)
      })
      .catch(() => {})
  }, [])

  // 后台未配置运营轮播时，自动以当前有封面的视频构成首屏轮播图。
  const carouselSlides = useMemo<CarouselSlide[]>(() => {
    if (banners.length > 0) {
      return banners.map((item) => {
        const target = sanitizeBannerHref(item.link_url || '/')
        return {
          id: `banner-${item.id}`,
          title: item.title,
          imageUrl: item.image_url,
          href: target.href,
          external: target.external,
        }
      })
    }
    const source = videos.length > 0 ? videos : recommended
    return source
      .filter((item) => Boolean(item.cover_url))
      .slice(0, 6)
      .map((item) => ({
        id: `video-${item.bv_id}`,
        title: item.title,
        imageUrl: item.cover_url,
        href: `/video/${item.bv_id}`,
        external: false,
      }))
  }, [banners, videos, recommended])

  useEffect(() => {
    if (carouselSlides.length > 0 && bannerIndex >= carouselSlides.length) {
      setBannerIndex(0)
    }
  }, [carouselSlides.length, bannerIndex])

  useEffect(() => {
    if (carouselSlides.length <= 1 || carouselPaused) {
      return
    }
    const timer = window.setInterval(() => {
      setBannerIndex((prev) => (prev + 1) % carouselSlides.length)
    }, 5000)
    return () => window.clearInterval(timer)
  }, [carouselSlides.length, carouselPaused])

  const loadRecommendations = useCallback(async (resetSeen: boolean) => {
    setRecommendLoading(true)
    setRecommendNotice('')
    try {
      const excludeIds = resetSeen ? [] : seenRecommendIdsRef.current
      let res = await recommendApi.getRecommendationFeed({
        page_size: RECOMMEND_PAGE_SIZE,
        exclude_ids: excludeIds,
      })
      // 当本轮排除过多导致无新结果时，清空去重历史重新轮播推荐。
      if (res.items.length === 0 && excludeIds.length > 0) {
        seenRecommendIdsRef.current = []
        res = await recommendApi.getRecommendationFeed({ page_size: RECOMMEND_PAGE_SIZE })
      }
      setRecommended(res.items)
      const nextSeen = Array.from(
        new Set([...(resetSeen ? [] : seenRecommendIdsRef.current), ...res.items.map((item) => item.id)]),
      ).slice(-100)
      seenRecommendIdsRef.current = nextSeen
    } catch {
      setRecommended([])
    } finally {
      setRecommendLoading(false)
    }
  }, [])

  useEffect(() => {
    if (!activeCategoryId) {
      void loadRecommendations(true)
    }
  }, [activeCategoryId, user?.id, loadRecommendations])

  const handleDislikeVideo = async (video: VideoSummary) => {
    if (!user) {
      openAuthModal('login')
      return
    }
    setRecommended((prev) => prev.filter((item) => item.bv_id !== video.bv_id))
    seenRecommendIdsRef.current = Array.from(
      new Set([...seenRecommendIdsRef.current, video.id]),
    ).slice(-100)
    try {
      await recommendApi.dislikeVideo(video.bv_id)
      setRecommendNotice('已减少此类内容推荐')
    } catch {
      setRecommendNotice('提交负反馈失败，请稍后重试')
    }
  }

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    setErrorMsg('')
    setLoadMoreError('')
    setNextCursor('')
    setHasMore(false)
    videoApi
      .listVideos({
        category_id: activeCategoryId,
        sort: activeSort,
        page_size: PAGE_SIZE,
      })
      .then((res) => {
        if (!cancelled) {
          setVideos(res.items)
          setTotal(res.total)
          setNextCursor(res.next_cursor || '')
          setHasMore(Boolean(res.has_more && res.next_cursor))
        }
      })
      .catch(() => {
        if (!cancelled) {
          setErrorMsg('加载视频列表失败，请稍后刷新重试')
          setVideos([])
          setTotal(0)
          setNextCursor('')
          setHasMore(false)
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
  }, [activeCategoryId, activeSort])

  const handleLoadMore = async () => {
    if (loadingMore || !hasMore || !nextCursor) {
      return
    }
    setLoadingMore(true)
    setLoadMoreError('')
    try {
      const res = await videoApi.listVideos({
        category_id: activeCategoryId,
        sort: activeSort,
        cursor: nextCursor,
        page_size: PAGE_SIZE,
      })
      setVideos((prev) => appendUniqueVideos(prev, res.items))
      setTotal(res.total)
      setNextCursor(res.next_cursor || '')
      setHasMore(Boolean(res.has_more && res.next_cursor))
    } catch {
      setLoadMoreError('加载更多视频失败，请重试')
    } finally {
      setLoadingMore(false)
    }
  }

  const updateQuery = (patch: Record<string, string | undefined>) => {
    const next = new URLSearchParams(searchParams)
    next.delete('page')
    for (const [k, v] of Object.entries(patch)) {
      if (!v) {
        next.delete(k)
      } else {
        next.set(k, v)
      }
    }
    setSearchParams(next)
  }

  const activeCategory = categories.find((c) => c.id === activeCategoryId)
  const activeSlide =
    carouselSlides.length > 0 ? carouselSlides[bannerIndex % carouselSlides.length] : null
  const heroVideos = recommended.slice(0, RECOMMEND_PAGE_SIZE)

  const handlePrevSlide = () => {
    if (carouselSlides.length <= 1) {
      return
    }
    setBannerIndex((prev) => (prev - 1 + carouselSlides.length) % carouselSlides.length)
  }

  const handleNextSlide = () => {
    if (carouselSlides.length <= 1) {
      return
    }
    setBannerIndex((prev) => (prev + 1) % carouselSlides.length)
  }

  const handleScrollTop = () => {
    window.scrollTo({ top: 0, behavior: 'smooth' })
  }

  return (
    <div className="home-page">
      <BiliHeader withBanner />

      <main className="home-container">
        <section className="channel-bar" aria-label="频道分区导航">
          <div className="channel-bar__icons">
            <Link to="/dynamics" className="channel-icon-item">
              <span className="channel-icon-circle channel-icon-circle--dynamic">
                <svg width="22" height="22" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                  <path
                    d="M12 4a8 8 0 108 8"
                    stroke="currentColor"
                    strokeWidth="2.2"
                    strokeLinecap="round"
                  />
                  <circle cx="17.5" cy="6.5" r="2.5" fill="currentColor" />
                </svg>
              </span>
              <span>动态</span>
            </Link>
            <Link to="/rankings" className="channel-icon-item">
              <span className="channel-icon-circle channel-icon-circle--hot">
                <svg width="22" height="22" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                  <path
                    d="M12.5 3.5c.8 3.2-1.8 4.9-1.8 7.3 0 1.4 1 2.4 2.3 2.4 1.8 0 3-1.6 3-3.7 2.2 1.8 3 4.3 3 6.5a7 7 0 11-14 0c0-3.4 2-6.1 4.8-8.2-.2 1.6.4 2.7 1.3 3.2-.5-2.8.4-5.4 1.4-7.5z"
                    fill="currentColor"
                  />
                </svg>
              </span>
              <span>热门</span>
            </Link>
          </div>

          <div className="channel-bar__tags">
            <button
              type="button"
              className={`channel-tag ${!activeCategoryId ? 'channel-tag--active' : ''}`}
              onClick={() => updateQuery({ category: undefined })}
            >
              全部
            </button>
            {categories.map((cat) => (
              <button
                key={cat.id}
                type="button"
                className={`channel-tag ${activeCategoryId === cat.id ? 'channel-tag--active' : ''}`}
                onClick={() => updateQuery({ category: String(cat.id) })}
              >
                {cat.name}
              </button>
            ))}
          </div>

          <div className="channel-bar__right">
            {SIDE_CHANNELS.map((item) => (
              <Link key={item.label} to={item.to} className="channel-side-link">
                <span className="channel-side-link__icon">{renderSideIcon(item.icon)}</span>
                <span>{item.label}</span>
              </Link>
            ))}
          </div>
        </section>

        {!activeCategoryId && (
          <section className="home-hero-stage" aria-label="首页轮播与个性化推荐">
            {recommendNotice && (
              <div className="home-recommend-toast" role="status">
                <span>{recommendNotice}</span>
                <button
                  type="button"
                  className="home-recommend-toast__close"
                  aria-label="关闭提示"
                  onClick={() => setRecommendNotice('')}
                >
                  ×
                </button>
              </div>
            )}

            <div className="home-hero-grid">
              {activeSlide ? (
                <div
                  className="hero-carousel hero-carousel--banner"
                  onMouseEnter={() => setCarouselPaused(true)}
                  onMouseLeave={() => setCarouselPaused(false)}
                >
                  {activeSlide.external ? (
                    <a
                      href={activeSlide.href}
                      target="_blank"
                      rel="noreferrer"
                      className="hero-banner-link"
                    >
                      <img
                        src={activeSlide.imageUrl}
                        alt={activeSlide.title}
                        className="hero-banner-img"
                      />
                    </a>
                  ) : (
                    <Link to={activeSlide.href} className="hero-banner-link">
                      <img
                        src={activeSlide.imageUrl}
                        alt={activeSlide.title}
                        className="hero-banner-img"
                      />
                    </Link>
                  )}

                  <div className="hero-banner-footer">
                    {activeSlide.external ? (
                      <a
                        href={activeSlide.href}
                        target="_blank"
                        rel="noreferrer"
                        className="hero-banner-title"
                        title={activeSlide.title}
                      >
                        {activeSlide.title}
                      </a>
                    ) : (
                      <Link
                        to={activeSlide.href}
                        className="hero-banner-title"
                        title={activeSlide.title}
                      >
                        {activeSlide.title}
                      </Link>
                    )}

                    <div className="hero-banner-controls">
                      <div className="hero-banner-dots">
                        {carouselSlides.map((slide, idx) => (
                          <button
                            key={slide.id}
                            type="button"
                            className={`hero-banner-dot ${idx === bannerIndex % carouselSlides.length ? 'hero-banner-dot--active' : ''}`}
                            aria-label={`切换到轮播 ${idx + 1}`}
                            onClick={() => setBannerIndex(idx)}
                          />
                        ))}
                      </div>
                      {carouselSlides.length > 1 && (
                        <div className="hero-banner-arrows">
                          <button
                            type="button"
                            aria-label="上一张轮播"
                            onClick={handlePrevSlide}
                          >
                            ‹
                          </button>
                          <button
                            type="button"
                            aria-label="下一张轮播"
                            onClick={handleNextSlide}
                          >
                            ›
                          </button>
                        </div>
                      )}
                    </div>
                  </div>
                </div>
              ) : (
                <div className="hero-carousel">
                  <div className="hero-carousel__visual">
                    <span className="hero-carousel__badge">
                      {user ? `欢迎回来 · ${user.nickname}` : 'simple_bilibili · 视频社区'}
                    </span>
                    <div>
                      <h1 className="hero-carousel__title">
                        {user ? `你好，${user.nickname}` : '支持多清晰度 HLS 与分片直传'}
                      </h1>
                      <p className="hero-carousel__desc">
                        {user
                          ? `当前账号 UID ${user.id}，可用硬币余额 ${user.coin_balance} 枚。你可以随时前往创作中心上传视频，或体验一键三连与实时弹幕互动。`
                          : '登录即可体验大视频分片直传、秒传续传、多清晰度播放、实时弹幕与一键三连互动。'}
                      </p>
                    </div>
                  </div>

                  <div className="hero-carousel__footer">
                    <span>
                      {user ? `已登录账号：${user.username}` : '注册即赠 10 枚硬币 · 每日登录自动签到 +1'}
                    </span>
                    <div className="hero-carousel__actions">
                      {user ? (
                        <>
                          <Link to="/upload" className="hero-cta hero-cta--primary">
                            立即投稿
                          </Link>
                          <Link to="/upload?tab=manage" className="hero-cta hero-cta--ghost">
                            稿件管理
                          </Link>
                        </>
                      ) : (
                        <>
                          <button
                            type="button"
                            className="hero-cta hero-cta--primary"
                            onClick={() => openAuthModal('login')}
                          >
                            立即登录
                          </button>
                          <button
                            type="button"
                            className="hero-cta hero-cta--ghost"
                            onClick={() => openAuthModal('register')}
                          >
                            注册账号
                          </button>
                        </>
                      )}
                    </div>
                  </div>
                </div>
              )}

              {recommendLoading && heroVideos.length === 0 ? (
                Array.from({ length: RECOMMEND_PAGE_SIZE }).map((_, idx) => (
                  <div key={idx} className="video-slot video-slot--skeleton" aria-hidden="true">
                    <div className="video-slot__cover bili-skeleton" />
                    <div className="video-slot__line bili-skeleton" />
                    <div className="video-slot__line video-slot__line--short bili-skeleton" />
                  </div>
                ))
              ) : heroVideos.length > 0 ? (
                heroVideos.map((item) => (
                  <VideoCard
                    key={item.bv_id}
                    video={item}
                    onDislike={(target) => void handleDislikeVideo(target)}
                  />
                ))
              ) : !loading && videos.length === 0 ? (
                <div className="home-empty-card">
                  <div className="home-empty-card__title">还没有已发布的视频</div>
                  <p className="home-empty-card__desc">
                    上传一段视频，体验分片直传与 FFmpeg 自动转码 HLS 播放吧。
                  </p>
                  <button
                    type="button"
                    className="home-empty-card__btn"
                    onClick={() => (user ? (window.location.href = '/upload') : openAuthModal('login'))}
                  >
                    {user ? '去投稿第一个视频' : '登录后投稿'}
                  </button>
                </div>
              ) : null}
            </div>

            <div className="home-side-tools">
              <button
                type="button"
                className={`home-roll-btn ${recommendLoading ? 'home-roll-btn--loading' : ''}`}
                disabled={recommendLoading}
                onClick={() => void loadRecommendations(false)}
              >
                <svg
                  className="home-roll-btn__icon"
                  width="14"
                  height="14"
                  viewBox="0 0 24 24"
                  fill="none"
                  aria-hidden="true"
                >
                  <path
                    d="M20 12a8 8 0 11-2.34-5.66M20 4v5h-5"
                    stroke="currentColor"
                    strokeWidth="2"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  />
                </svg>
                <span className="home-roll-btn__text">换一换</span>
              </button>

              <button
                type="button"
                className="home-top-btn"
                title="回到顶部"
                aria-label="回到顶部"
                onClick={handleScrollTop}
              >
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                  <path
                    d="M6 15l6-6 6 6"
                    stroke="currentColor"
                    strokeWidth="2"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  />
                </svg>
              </button>
            </div>
          </section>
        )}

        <section className="home-sort-bar" aria-label="排序切换">
          <div className="home-sort-bar__left">
            <h2 className="home-sort-bar__heading">
              {activeCategory ? `${activeCategory.name}分区` : '更多推荐视频'}
            </h2>
            <span className="home-sort-bar__count">共 {total} 个已发布视频</span>
          </div>
          <div className="home-sort-bar__tabs">
            {SORT_OPTIONS.map((opt) => (
              <button
                key={opt.value}
                type="button"
                className={`home-sort-btn ${activeSort === opt.value ? 'home-sort-btn--active' : ''}`}
                onClick={() => updateQuery({ sort: opt.value })}
              >
                {opt.label}
              </button>
            ))}
            <Link to="/rankings" className="home-sort-rank-link">
              排行榜 ›
            </Link>
          </div>
        </section>

        <section className="feed-grid" aria-label="全站视频列表">
          {loading ? (
            Array.from({ length: 5 }).map((_, idx) => (
              <div key={idx} className="video-slot video-slot--skeleton" aria-hidden="true">
                <div className="video-slot__cover bili-skeleton" />
                <div className="video-slot__line bili-skeleton" />
                <div className="video-slot__line video-slot__line--short bili-skeleton" />
              </div>
            ))
          ) : errorMsg ? (
            <div className="home-empty-card home-empty-card--full">{errorMsg}</div>
          ) : videos.length === 0 ? (
            <div className="home-empty-card home-empty-card--full">
              <div className="home-empty-card__title">
                {activeCategory ? `「${activeCategory.name}」分区暂时还没有视频` : '还没有已发布的视频'}
              </div>
              <p className="home-empty-card__desc">
                上传一段视频，体验分片直传与 FFmpeg 自动转码 HLS 播放吧。
              </p>
              <button
                type="button"
                className="home-empty-card__btn"
                onClick={() => (user ? (window.location.href = '/upload') : openAuthModal('login'))}
              >
                {user ? '去投稿第一个视频' : '登录后投稿'}
              </button>
            </div>
          ) : (
            videos.map((item) => <VideoCard key={item.bv_id} video={item} />)
          )}
        </section>

        {!loading && !errorMsg && videos.length > 0 && (
          <div className="home-load-more">
            {loadMoreError && <span className="home-load-more__error">{loadMoreError}</span>}
            {hasMore ? (
              <button
                type="button"
                className="home-load-more__btn"
                disabled={loadingMore}
                onClick={() => void handleLoadMore()}
              >
                {loadingMore ? '正在加载更多...' : '加载更多'}
              </button>
            ) : (
              <span className="home-load-more__end">已经到底啦</span>
            )}
          </div>
        )}
      </main>
    </div>
  )
}
