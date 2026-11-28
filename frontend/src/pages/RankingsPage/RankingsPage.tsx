import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { recommendApi } from '../../api/recommend'
import { videoApi } from '../../api/video'
import { BiliHeader } from '../../components/BiliHeader/BiliHeader'
import type { RankingItem } from '../../types/recommend'
import type { Category } from '../../types/video'
import { formatCount, formatDateShort, formatDuration } from '../../utils/format'
import './RankingsPage.css'

export function RankingsPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const rawCategory = searchParams.get('category')
  const activeCategoryId = rawCategory ? Number(rawCategory) : 0

  const [categories, setCategories] = useState<Category[]>([])
  const [items, setItems] = useState<RankingItem[]>([])
  const [updatedAt, setUpdatedAt] = useState('')
  const [loading, setLoading] = useState(true)
  const [errorMsg, setErrorMsg] = useState('')

  useEffect(() => {
    videoApi
      .listCategories()
      .then(setCategories)
      .catch(() => {})
  }, [])

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    setErrorMsg('')
    recommendApi
      .listRankings({
        category_id: activeCategoryId > 0 ? activeCategoryId : undefined,
        limit: 50,
      })
      .then((res) => {
        if (!cancelled) {
          setItems(res.items)
          setUpdatedAt(res.updated_at || '')
        }
      })
      .catch(() => {
        if (!cancelled) {
          setItems([])
          setErrorMsg('加载排行榜失败，请稍后刷新重试')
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
  }, [activeCategoryId])

  const selectCategory = (categoryId: number) => {
    if (categoryId <= 0) {
      setSearchParams({})
    } else {
      setSearchParams({ category: String(categoryId) })
    }
  }

  const activeCategory = categories.find((cat) => cat.id === activeCategoryId)

  return (
    <div className="rankings-page">
      <BiliHeader />

      <main className="rankings-container">
        <header className="rankings-hero">
          <div>
            <h1 className="rankings-hero__title">
              {activeCategory ? `${activeCategory.name}分区排行榜` : '全站热门排行榜'}
            </h1>
            <p className="rankings-hero__sub">
              综合播放、弹幕、点赞、投币、收藏、转发与评论互动热度并结合发布时间衰减实时计算
              {updatedAt ? ` · 更新于 ${formatDateShort(updatedAt)}` : ''}
            </p>
          </div>
          <Link to="/" className="rankings-hero__back">
            返回首页
          </Link>
        </header>

        <nav className="rankings-tabs" aria-label="排行榜分区切换">
          <button
            type="button"
            className={`rankings-tab ${activeCategoryId === 0 ? 'rankings-tab--active' : ''}`}
            onClick={() => selectCategory(0)}
          >
            全站
          </button>
          {categories.map((cat) => (
            <button
              key={cat.id}
              type="button"
              className={`rankings-tab ${activeCategoryId === cat.id ? 'rankings-tab--active' : ''}`}
              onClick={() => selectCategory(cat.id)}
            >
              {cat.name}
            </button>
          ))}
        </nav>

        {loading ? (
          <div className="rankings-list" aria-label="正在加载排行榜">
            {Array.from({ length: 6 }).map((_, idx) => (
              <div key={idx} className="ranking-row ranking-row--skeleton" aria-hidden="true">
                <div className="bili-skeleton ranking-skeleton__num" />
                <div className="bili-skeleton ranking-skeleton__cover" />
                <div className="ranking-skeleton__body">
                  <div className="bili-skeleton ranking-skeleton__line" />
                  <div className="bili-skeleton ranking-skeleton__line ranking-skeleton__line--short" />
                </div>
              </div>
            ))}
          </div>
        ) : errorMsg ? (
          <div className="rankings-empty rankings-empty--error">{errorMsg}</div>
        ) : items.length === 0 ? (
          <div className="rankings-empty">
            {activeCategory ? `「${activeCategory.name}」分区暂时还没有上榜视频` : '暂时还没有上榜视频'}
          </div>
        ) : (
          <ol className="rankings-list">
            {items.map((entry) => {
              const rankClass =
                entry.rank === 1
                  ? 'ranking-num--gold'
                  : entry.rank === 2
                    ? 'ranking-num--silver'
                    : entry.rank === 3
                      ? 'ranking-num--bronze'
                      : ''
              return (
                <li key={entry.video.bv_id} className="ranking-row">
                  <div className={`ranking-num ${rankClass}`} aria-label={`第 ${entry.rank} 名`}>
                    {entry.rank}
                  </div>

                  <Link to={`/video/${entry.video.bv_id}`} className="ranking-cover">
                    {entry.video.cover_thumb_url || entry.video.cover_url ? (
                      <img
                        src={entry.video.cover_thumb_url || entry.video.cover_url}
                        alt={entry.video.title}
                        loading="lazy"
                        decoding="async"
                      />
                    ) : (
                      <div className="ranking-cover__placeholder">暂无封面</div>
                    )}
                    {entry.video.duration_sec > 0 && (
                      <span className="ranking-cover__dur">
                        {formatDuration(entry.video.duration_sec)}
                      </span>
                    )}
                  </Link>

                  <div className="ranking-info">
                    <Link to={`/video/${entry.video.bv_id}`} className="ranking-info__title">
                      {entry.video.title}
                    </Link>

                    <div className="ranking-info__meta">
                      <Link to={`/space/${entry.video.author.id}`} className="ranking-info__author">
                        UP · {entry.video.author.nickname}
                      </Link>
                      {entry.video.category && (
                        <span className="ranking-info__cat">{entry.video.category.name}</span>
                      )}
                    </div>

                    <div className="ranking-info__stats">
                      <span>播放 {formatCount(entry.video.stat.play_count)}</span>
                      <span>弹幕 {formatCount(entry.video.stat.danmaku_count)}</span>
                      <span>点赞 {formatCount(entry.video.stat.like_count)}</span>
                      <span>硬币 {formatCount(entry.video.stat.coin_count)}</span>
                    </div>
                  </div>

                  <div className="ranking-score">
                    <strong>{Math.round(entry.hot_score * 10) / 10}</strong>
                    <span>综合热度</span>
                  </div>
                </li>
              )
            })}
          </ol>
        )}
      </main>
    </div>
  )
}
