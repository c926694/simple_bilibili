import { useState } from 'react'
import { Link } from 'react-router-dom'
import type { DynamicItem } from '../../types/social'
import { formatCount, formatDateShort, formatDuration } from '../../utils/format'
import { UserAvatar } from '../UserAvatar/UserAvatar'
import './DynamicCard.css'

interface DynamicCardProps {
  item: DynamicItem
  canDelete?: boolean
  deleting?: boolean
  onDelete?: (item: DynamicItem) => void
}

export function DynamicCard({
  item,
  canDelete = false,
  deleting = false,
  onDelete,
}: DynamicCardProps) {
  const [previewUrl, setPreviewUrl] = useState('')
  const imageCount = item.image_urls?.length ?? 0
  const gridClass =
    imageCount === 1
      ? 'dyn-images--single'
      : imageCount === 2 || imageCount === 4
        ? 'dyn-images--two'
        : 'dyn-images--three'

  return (
    <article className="dyn-card">
      <div className="dyn-card__header">
        <Link to={`/space/${item.author.id}`} className="dyn-card__author">
          <UserAvatar src={item.author.avatar_url} nickname={item.author.nickname} size={44} />
          <div className="dyn-card__author-meta">
            <div className="dyn-card__name-row">
              <span className="dyn-card__nickname">{item.author.nickname}</span>
              <span className="dyn-card__type-tag">
                {item.dynamic_type === 1 ? '投稿了视频' : '发布了动态'}
              </span>
            </div>
            <span className="dyn-card__time">{formatDateShort(item.created_at)}</span>
          </div>
        </Link>

        {canDelete && onDelete && (
          <button
            type="button"
            className="dyn-card__delete-btn"
            disabled={deleting}
            onClick={() => onDelete(item)}
          >
            {deleting ? '删除中...' : '删除'}
          </button>
        )}
      </div>

      <div className="dyn-card__body">
        {item.content && <p className="dyn-card__content">{item.content}</p>}

        {item.dynamic_type === 1 && item.video && (
          <Link to={`/video/${item.video.bv_id}`} className="dyn-video-card">
            <div className="dyn-video-card__cover">
              {item.video.cover_url ? (
                <img src={item.video.cover_url} alt={item.video.title} />
              ) : (
                <div className="dyn-video-card__placeholder">暂无封面</div>
              )}
              <span className="dyn-video-card__badge">投稿视频</span>
              {item.video.duration_sec > 0 && (
                <span className="dyn-video-card__duration">
                  {formatDuration(item.video.duration_sec)}
                </span>
              )}
            </div>
            <div className="dyn-video-card__info">
              <h3 className="dyn-video-card__title">{item.video.title}</h3>
              <p className="dyn-video-card__desc">
                {item.video.description || '点击观看完整视频内容'}
              </p>
              <div className="dyn-video-card__stats">
                <span>播放 {formatCount(item.video.stat.play_count)}</span>
                <span>弹幕 {formatCount(item.video.stat.danmaku_count)}</span>
                <span>点赞 {formatCount(item.video.stat.like_count)}</span>
              </div>
            </div>
          </Link>
        )}

        {imageCount > 0 && (
          <div className={`dyn-images ${gridClass}`}>
            {item.image_urls.map((url, idx) => (
              <button
                key={`${url}-${idx}`}
                type="button"
                className="dyn-images__item"
                onClick={() => setPreviewUrl(url)}
                aria-label={`查看第 ${idx + 1} 张配图`}
              >
                <img src={url} alt={`动态配图 ${idx + 1}`} loading="lazy" />
              </button>
            ))}
          </div>
        )}
      </div>

      {previewUrl && (
        <div
          className="dyn-lightbox"
          role="dialog"
          aria-modal="true"
          aria-label="动态配图预览"
          onClick={() => setPreviewUrl('')}
        >
          <img src={previewUrl} alt="动态配图大图" onClick={(e) => e.stopPropagation()} />
          <button
            type="button"
            className="dyn-lightbox__close"
            onClick={() => setPreviewUrl('')}
            aria-label="关闭预览"
          >
            ×
          </button>
        </div>
      )}
    </article>
  )
}
