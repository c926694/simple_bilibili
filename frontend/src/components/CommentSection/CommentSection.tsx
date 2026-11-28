import { useCallback, useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { Link } from 'react-router-dom'
import { ApiError } from '../../api/client'
import { commentApi } from '../../api/comment'
import type { CommentItem, CommentSort } from '../../types/comment'
import type { UserProfile } from '../../types/user'
import { formatCount } from '../../utils/format'
import { UserAvatar } from '../UserAvatar/UserAvatar'
import './CommentSection.css'

const ROOT_PAGE_SIZE = 20
const REPLY_PAGE_SIZE = 10
const MAX_COMMENT_LENGTH = 1000

const BILI_EMOJIS = [
  '[doge]',
  '[微笑]',
  '[笑哭]',
  '[点赞]',
  '[妙啊]',
  '[打call]',
  '[星星眼]',
  '[思考]',
  '[捂脸]',
  '[支持]',
  '[加油]',
  '[呲牙]',
  '[偷笑]',
  '[吃瓜]',
  '[热词系列_好家伙]',
  '[热词系列_知识增加]',
]

interface ExpandedReplyState {
  items: CommentItem[]
  total: number
  page: number
  loading: boolean
}

interface ReplyTarget {
  rootId: string
  parentId: string
  nickname: string
}

interface CommentSectionProps {
  bvid: string
  videoAuthorId: string
  initialTotalCount: number
  currentUser: UserProfile | null
  onRequireLogin: () => void
  onTotalCountChange?: (totalAll: number) => void
}

function formatCommentTime(iso: string): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) {
    return iso.slice(0, 16).replace('T', ' ')
  }
  const diffSec = Math.floor((Date.now() - date.getTime()) / 1000)
  if (diffSec >= 0 && diffSec < 60) {
    return '刚刚'
  }
  if (diffSec >= 60 && diffSec < 3600) {
    return `${Math.floor(diffSec / 60)}分钟前`
  }
  if (diffSec >= 3600 && diffSec < 86400) {
    return `${Math.floor(diffSec / 3600)}小时前`
  }
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

function ThumbUpIcon({ active }: { active: boolean }) {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M7 10v10H4a1 1 0 0 1-1-1v-8a1 1 0 0 1 1-1h3zm2 10h8.2a2 2 0 0 0 1.94-1.51l1.4-5.6A2 2 0 0 0 18.6 10H14l.66-3.32a2 2 0 0 0-.38-1.64l-.68-.84a.8.8 0 0 0-1.26.02L9 9.5V20z"
        fill={active ? 'currentColor' : 'none'}
        stroke="currentColor"
        strokeWidth="1.7"
        strokeLinejoin="round"
      />
    </svg>
  )
}

function ThumbDownIcon({ active }: { active: boolean }) {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M17 14V4h3a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1h-3zm-2-10H6.8a2 2 0 0 0-1.94 1.51l-1.4 5.6A2 2 0 0 0 5.4 14H10l-.66 3.32a2 2 0 0 0 .38 1.64l.68.84a.8.8 0 0 0 1.26-.02L15 14.5V4z"
        fill={active ? 'currentColor' : 'none'}
        stroke="currentColor"
        strokeWidth="1.7"
        strokeLinejoin="round"
      />
    </svg>
  )
}

function EmojiIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <circle cx="12" cy="12" r="9.2" stroke="currentColor" strokeWidth="1.7" />
      <circle cx="9" cy="10" r="1.2" fill="currentColor" />
      <circle cx="15" cy="10" r="1.2" fill="currentColor" />
      <path
        d="M8.5 14.5c.8 1.5 2.1 2.2 3.5 2.2s2.7-.7 3.5-2.2"
        stroke="currentColor"
        strokeWidth="1.7"
        strokeLinecap="round"
      />
    </svg>
  )
}

function MoreDotsIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <circle cx="12" cy="5.5" r="1.7" fill="currentColor" />
      <circle cx="12" cy="12" r="1.7" fill="currentColor" />
      <circle cx="12" cy="18.5" r="1.7" fill="currentColor" />
    </svg>
  )
}

export function CommentSection({
  bvid,
  videoAuthorId,
  initialTotalCount,
  currentUser,
  onRequireLogin,
  onTotalCountChange,
}: CommentSectionProps) {
  const [sort, setSort] = useState<CommentSort>('hot')
  const [page, setPage] = useState(1)
  const [items, setItems] = useState<CommentItem[]>([])
  const [rootTotal, setRootTotal] = useState(0)
  const [totalAll, setTotalAll] = useState(initialTotalCount)
  const [loading, setLoading] = useState(true)
  const [errorMsg, setErrorMsg] = useState('')
  const [noticeMsg, setNoticeMsg] = useState('')

  // 顶部发表框状态
  const [draft, setDraft] = useState('')
  const [composerFocused, setComposerFocused] = useState(false)
  const [showMainEmoji, setShowMainEmoji] = useState(false)
  const [submittingMain, setSubmittingMain] = useState(false)

  // 楼中楼展开与内联回复状态
  const [expandedReplies, setExpandedReplies] = useState<Record<string, ExpandedReplyState>>({})
  const [replyTarget, setReplyTarget] = useState<ReplyTarget | null>(null)
  const [replyDraft, setReplyDraft] = useState('')
  const [showReplyEmoji, setShowReplyEmoji] = useState(false)
  const [submittingReply, setSubmittingReply] = useState(false)

  // 操作菜单与防重提交
  const [openMenuId, setOpenMenuId] = useState<string | null>(null)
  const [busyReactionId, setBusyReactionId] = useState<string | null>(null)
  const replyTextareaRef = useRef<HTMLTextAreaElement | null>(null)
  const onTotalCountChangeRef = useRef(onTotalCountChange)

  useEffect(() => {
    onTotalCountChangeRef.current = onTotalCountChange
  }, [onTotalCountChange])

  const isVideoAuthor = Boolean(currentUser && currentUser.id === videoAuthorId)

  useEffect(() => {
    setTotalAll(initialTotalCount)
  }, [initialTotalCount, bvid])

  useEffect(() => {
    setPage(1)
    setExpandedReplies({})
    setReplyTarget(null)
    setReplyDraft('')
    setOpenMenuId(null)
  }, [bvid, sort])

  useEffect(() => {
    const closeMenu = () => setOpenMenuId(null)
    window.addEventListener('click', closeMenu)
    return () => window.removeEventListener('click', closeMenu)
  }, [])

  const loadComments = useCallback(
    async (targetSort: CommentSort, targetPage: number) => {
      setLoading(true)
      setErrorMsg('')
      try {
        const res = await commentApi.listComments(bvid, {
          sort: targetSort,
          page: targetPage,
          page_size: ROOT_PAGE_SIZE,
        })
        setItems(res.items || [])
        setRootTotal(res.total)
        setTotalAll(res.total_all)
        onTotalCountChangeRef.current?.(res.total_all)
      } catch (err) {
        setErrorMsg(err instanceof ApiError ? err.message : '加载评论失败，请稍后重试')
      } finally {
        setLoading(false)
      }
    },
    [bvid],
  )

  useEffect(() => {
    void loadComments(sort, page)
  }, [loadComments, sort, page])

  const loadRepliesPage = useCallback(async (rootId: string, targetPage: number) => {
    setExpandedReplies((prev) => ({
      ...prev,
      [rootId]: {
        items: prev[rootId]?.items ?? [],
        total: prev[rootId]?.total ?? 0,
        page: targetPage,
        loading: true,
      },
    }))
    try {
      const res = await commentApi.listReplies(rootId, {
        page: targetPage,
        page_size: REPLY_PAGE_SIZE,
      })
      setExpandedReplies((prev) => ({
        ...prev,
        [rootId]: {
          items: res.items || [],
          total: res.total,
          page: res.page,
          loading: false,
        },
      }))
    } catch (err) {
      setNoticeMsg(err instanceof ApiError ? err.message : '加载回复失败，请稍后重试')
      setExpandedReplies((prev) => {
        const next = { ...prev }
        if (next[rootId]) {
          next[rootId] = { ...next[rootId], loading: false }
        }
        return next
      })
    }
  }, [])

  const handleSubmitRoot = async () => {
    if (!currentUser) {
      onRequireLogin()
      return
    }
    const content = draft.trim()
    if (!content || submittingMain) {
      return
    }
    setSubmittingMain(true)
    setNoticeMsg('')
    try {
      const created = await commentApi.createComment(bvid, { content })
      setDraft('')
      setShowMainEmoji(false)
      const nextTotalAll = totalAll + 1
      setTotalAll(nextTotalAll)
      onTotalCountChange?.(nextTotalAll)
      setRootTotal((prev) => prev + 1)
      if (page === 1) {
        setItems((prev) => {
          const pinned = prev.filter((item) => item.is_pinned)
          const normal = prev.filter((item) => !item.is_pinned)
          return [...pinned, { ...created, replies_preview: [] }, ...normal]
        })
      } else {
        setPage(1)
      }
    } catch (err) {
      setNoticeMsg(err instanceof ApiError ? err.message : '发表评论失败，请稍后重试')
    } finally {
      setSubmittingMain(false)
    }
  }

  const handleOpenReplyBox = (rootId: string, target: CommentItem) => {
    if (!currentUser) {
      onRequireLogin()
      return
    }
    setReplyTarget({
      rootId,
      parentId: target.id,
      nickname: target.author.nickname,
    })
    setReplyDraft('')
    setShowReplyEmoji(false)
    window.setTimeout(() => replyTextareaRef.current?.focus(), 0)
  }

  const handleSubmitReply = async () => {
    if (!currentUser) {
      onRequireLogin()
      return
    }
    if (!replyTarget) {
      return
    }
    const content = replyDraft.trim()
    if (!content || submittingReply) {
      return
    }
    setSubmittingReply(true)
    setNoticeMsg('')
    try {
      const created = await commentApi.createComment(bvid, {
        content,
        parent_id: replyTarget.parentId,
      })
      const targetRootId = replyTarget.rootId
      setReplyDraft('')
      setReplyTarget(null)
      setShowReplyEmoji(false)

      const nextTotalAll = totalAll + 1
      setTotalAll(nextTotalAll)
      onTotalCountChange?.(nextTotalAll)

      setItems((prev) =>
        prev.map((root) => {
          if (root.id !== targetRootId) {
            return root
          }
          const preview = root.replies_preview ?? []
          const nextPreview = preview.length < 3 ? [...preview, created] : preview
          return {
            ...root,
            reply_count: root.reply_count + 1,
            replies_preview: nextPreview,
          }
        }),
      )

      if (expandedReplies[targetRootId]) {
        const current = expandedReplies[targetRootId]
        const nextTotal = current.total + 1
        const lastPage = Math.max(1, Math.ceil(nextTotal / REPLY_PAGE_SIZE))
        void loadRepliesPage(targetRootId, lastPage)
      }
    } catch (err) {
      setNoticeMsg(err instanceof ApiError ? err.message : '回复评论失败，请稍后重试')
    } finally {
      setSubmittingReply(false)
    }
  }

  const patchCommentInState = useCallback(
    (commentId: string, updater: (item: CommentItem) => CommentItem) => {
      setItems((prev) =>
        prev.map((root) => {
          if (root.id === commentId) {
            return updater(root)
          }
          if (root.replies_preview?.some((r) => r.id === commentId)) {
            return {
              ...root,
              replies_preview: root.replies_preview.map((r) => (r.id === commentId ? updater(r) : r)),
            }
          }
          return root
        }),
      )
      setExpandedReplies((prev) => {
        let touched = false
        const next: Record<string, ExpandedReplyState> = {}
        for (const [rootId, state] of Object.entries(prev)) {
          if (state.items.some((r) => r.id === commentId)) {
            touched = true
            next[rootId] = {
              ...state,
              items: state.items.map((r) => (r.id === commentId ? updater(r) : r)),
            }
          } else {
            next[rootId] = state
          }
        }
        return touched ? next : prev
      })
    },
    [],
  )

  const handleToggleReaction = async (target: CommentItem, nextType: 1 | 2) => {
    if (!currentUser) {
      onRequireLogin()
      return
    }
    if (busyReactionId === target.id) {
      return
    }
    const desiredType: 0 | 1 | 2 = target.my_reaction === nextType ? 0 : nextType
    setBusyReactionId(target.id)
    setNoticeMsg('')
    try {
      const res = await commentApi.setReaction(target.id, desiredType)
      patchCommentInState(target.id, (item) => ({
        ...item,
        my_reaction: res.my_reaction,
        like_count: res.like_count,
        is_up_liked: res.is_up_liked,
      }))
    } catch (err) {
      setNoticeMsg(err instanceof ApiError ? err.message : '操作失败，请稍后重试')
    } finally {
      setBusyReactionId(null)
    }
  }

  const handleTogglePin = async (root: CommentItem) => {
    if (!currentUser || !isVideoAuthor) {
      return
    }
    setOpenMenuId(null)
    setNoticeMsg('')
    try {
      if (root.is_pinned) {
        await commentApi.unpinComment(root.id)
        setItems((prev) =>
          prev.map((item) => (item.id === root.id ? { ...item, is_pinned: false } : item)),
        )
      } else {
        await commentApi.pinComment(root.id)
        setItems((prev) => {
          const updated = prev.map((item) => ({
            ...item,
            is_pinned: item.id === root.id,
          }))
          const pinned = updated.filter((item) => item.is_pinned)
          const rest = updated.filter((item) => !item.is_pinned)
          return [...pinned, ...rest]
        })
      }
    } catch (err) {
      setNoticeMsg(err instanceof ApiError ? err.message : '置顶操作失败，请稍后重试')
    }
  }

  const handleDeleteComment = async (target: CommentItem, isRoot: boolean) => {
    setOpenMenuId(null)
    if (!window.confirm(isRoot ? '确认删除这条评论及其全部回复吗？' : '确认删除这条回复吗？')) {
      return
    }
    setNoticeMsg('')
    try {
      const res = await commentApi.deleteComment(target.id)
      const deletedCount = Math.max(1, res.deleted_count || 1)
      const nextTotalAll = Math.max(0, totalAll - deletedCount)
      setTotalAll(nextTotalAll)
      onTotalCountChange?.(nextTotalAll)

      if (isRoot) {
        setItems((prev) => prev.filter((item) => item.id !== target.id))
        setRootTotal((prev) => Math.max(0, prev - 1))
        setExpandedReplies((prev) => {
          const next = { ...prev }
          delete next[target.id]
          return next
        })
        if (replyTarget?.rootId === target.id) {
          setReplyTarget(null)
        }
      } else {
        const rootId = target.root_id
        setItems((prev) =>
          prev.map((root) => {
            if (root.id !== rootId) {
              return root
            }
            return {
              ...root,
              reply_count: Math.max(0, root.reply_count - 1),
              replies_preview: (root.replies_preview ?? []).filter((r) => r.id !== target.id),
            }
          }),
        )
        if (expandedReplies[rootId]) {
          const current = expandedReplies[rootId]
          const nextTotal = Math.max(0, current.total - 1)
          const nextPage = Math.min(current.page, Math.max(1, Math.ceil(nextTotal / REPLY_PAGE_SIZE)))
          if (nextTotal === 0) {
            setExpandedReplies((prev) => {
              const next = { ...prev }
              delete next[rootId]
              return next
            })
          } else {
            void loadRepliesPage(rootId, nextPage)
          }
        }
      }
    } catch (err) {
      setNoticeMsg(err instanceof ApiError ? err.message : '删除评论失败，请稍后重试')
    }
  }

  const handleKeySubmit = (
    event: KeyboardEvent<HTMLTextAreaElement>,
    submit: () => Promise<void>,
  ) => {
    if ((event.ctrlKey || event.metaKey) && event.key === 'Enter') {
      event.preventDefault()
      void submit()
    }
  }

  const totalRootPages = Math.max(1, Math.ceil(rootTotal / ROOT_PAGE_SIZE))

  return (
    <section className="bili-comment-section" aria-label="视频评论区">
      <div className="bili-comment-header">
        <div className="bili-comment-header__title-wrap">
          <h2 className="bili-comment-header__title">评论</h2>
          <span className="bili-comment-header__count">{formatCount(totalAll)}</span>
        </div>

        <div className="bili-comment-sort" role="tablist" aria-label="评论排序方式">
          <button
            type="button"
            role="tab"
            aria-selected={sort === 'hot'}
            className={`bili-comment-sort__btn ${sort === 'hot' ? 'bili-comment-sort__btn--active' : ''}`}
            onClick={() => setSort('hot')}
          >
            最热
          </button>
          <span className="bili-comment-sort__divider" aria-hidden="true" />
          <button
            type="button"
            role="tab"
            aria-selected={sort === 'latest'}
            className={`bili-comment-sort__btn ${sort === 'latest' ? 'bili-comment-sort__btn--active' : ''}`}
            onClick={() => setSort('latest')}
          >
            最新
          </button>
        </div>
      </div>

      {/* 顶部发表评论框 */}
      <div className="bili-comment-composer">
        <div className="bili-comment-composer__avatar">
          {currentUser ? (
            <UserAvatar
              src={currentUser.avatar_url}
              nickname={currentUser.nickname}
              size={48}
            />
          ) : (
            <div className="bili-comment-guest-avatar" aria-hidden="true">
              登录
            </div>
          )}
        </div>

        <div className="bili-comment-composer__body">
          {currentUser ? (
            <>
              <div className="bili-comment-composer__row">
                <textarea
                  className={`bili-comment-textarea ${composerFocused || draft ? 'bili-comment-textarea--active' : ''}`}
                  value={draft}
                  maxLength={MAX_COMMENT_LENGTH}
                  placeholder="发一条友善的评论"
                  aria-label="发表评论输入框"
                  onFocus={() => setComposerFocused(true)}
                  onChange={(e) => setDraft(e.target.value)}
                  onKeyDown={(e) => handleKeySubmit(e, handleSubmitRoot)}
                />
                <button
                  type="button"
                  className={`bili-comment-submit ${draft.trim() ? 'bili-comment-submit--ready' : ''}`}
                  disabled={!draft.trim() || submittingMain}
                  onClick={() => void handleSubmitRoot()}
                >
                  {submittingMain ? '发布中' : '发布'}
                </button>
              </div>

              {(composerFocused || draft.length > 0 || showMainEmoji) && (
                <div className="bili-comment-composer__tools">
                  <div className="bili-emoji-anchor">
                    <button
                      type="button"
                      className="bili-comment-tool-btn"
                      onClick={() => setShowMainEmoji((prev) => !prev)}
                      aria-label="选择表情"
                    >
                      <EmojiIcon />
                      <span>表情</span>
                    </button>
                    {showMainEmoji && (
                      <div className="bili-emoji-popover" role="listbox" aria-label="表情选择面板">
                        {BILI_EMOJIS.map((emoji) => (
                          <button
                            key={emoji}
                            type="button"
                            className="bili-emoji-item"
                            onClick={() => {
                              setDraft((prev) =>
                                prev.length + emoji.length <= MAX_COMMENT_LENGTH
                                  ? prev + emoji
                                  : prev,
                              )
                              setShowMainEmoji(false)
                            }}
                          >
                            {emoji}
                          </button>
                        ))}
                      </div>
                    )}
                  </div>

                  <span className="bili-comment-composer__hint">
                    {draft.length}/{MAX_COMMENT_LENGTH} · Ctrl+Enter 发送
                  </span>
                </div>
              )}
            </>
          ) : (
            <div className="bili-comment-login-bar">
              <span>请先登录后发表评论</span>
              <button
                type="button"
                className="bili-comment-login-btn"
                onClick={onRequireLogin}
              >
                立即登录
              </button>
            </div>
          )}
        </div>
      </div>

      {noticeMsg && (
        <div className="bili-comment-notice" role="status">
          {noticeMsg}
        </div>
      )}

      {errorMsg ? (
        <div className="bili-comment-error">
          <span>{errorMsg}</span>
          <button type="button" onClick={() => void loadComments(sort, page)}>
            重试
          </button>
        </div>
      ) : loading ? (
        <div className="bili-comment-list" aria-label="正在加载评论">
          {Array.from({ length: 3 }).map((_, idx) => (
            <div key={idx} className="bili-comment-skeleton" aria-hidden="true">
              <div className="bili-skeleton bili-comment-skeleton__avatar" />
              <div className="bili-comment-skeleton__content">
                <div className="bili-skeleton bili-comment-skeleton__name" />
                <div className="bili-skeleton bili-comment-skeleton__line" />
                <div className="bili-skeleton bili-comment-skeleton__line bili-comment-skeleton__line--short" />
              </div>
            </div>
          ))}
        </div>
      ) : items.length === 0 ? (
        <div className="bili-comment-empty">还没有评论，快来抢沙发吧~</div>
      ) : (
        <div className="bili-comment-list">
          {items.map((root) => {
            const expanded = expandedReplies[root.id]
            const visibleReplies = expanded ? expanded.items : (root.replies_preview ?? [])
            const canDeleteRoot = Boolean(
              currentUser && (currentUser.id === root.author.id || isVideoAuthor),
            )
            const hasRootMenu = isVideoAuthor || canDeleteRoot
            const replyTotalPages = expanded
              ? Math.max(1, Math.ceil(expanded.total / REPLY_PAGE_SIZE))
              : 1

            return (
              <article key={root.id} className="bili-comment-item">
                <Link to={`/space/${root.author.id}`} className="bili-comment-item__avatar">
                  <UserAvatar
                    src={root.author.avatar_url}
                    nickname={root.author.nickname}
                    size={48}
                  />
                </Link>

                <div className="bili-comment-item__main">
                  <div className="bili-comment-user-row">
                    <Link
                      to={`/space/${root.author.id}`}
                      className={`bili-comment-user-name ${root.author.is_up ? 'bili-comment-user-name--up' : ''}`}
                    >
                      {root.author.nickname}
                    </Link>
                    {root.author.is_up && <span className="bili-up-badge">UP</span>}
                  </div>

                  <p className="bili-comment-content">
                    {root.is_pinned && <span className="bili-pin-badge">置顶</span>}
                    {root.content}
                  </p>

                  <div className="bili-comment-meta">
                    <span className="bili-comment-time">{formatCommentTime(root.created_at)}</span>

                    <button
                      type="button"
                      className={`bili-comment-action ${root.my_reaction === 1 ? 'bili-comment-action--active' : ''}`}
                      onClick={() => void handleToggleReaction(root, 1)}
                      disabled={busyReactionId === root.id}
                      aria-label={root.my_reaction === 1 ? '取消点赞评论' : '点赞评论'}
                    >
                      <ThumbUpIcon active={root.my_reaction === 1} />
                      {root.like_count > 0 && <span>{formatCount(root.like_count)}</span>}
                    </button>

                    <button
                      type="button"
                      className={`bili-comment-action ${root.my_reaction === 2 ? 'bili-comment-action--active' : ''}`}
                      onClick={() => void handleToggleReaction(root, 2)}
                      disabled={busyReactionId === root.id}
                      aria-label={root.my_reaction === 2 ? '取消点踩评论' : '点踩评论'}
                    >
                      <ThumbDownIcon active={root.my_reaction === 2} />
                    </button>

                    <button
                      type="button"
                      className="bili-comment-reply-trigger"
                      onClick={() => handleOpenReplyBox(root.id, root)}
                    >
                      回复
                    </button>

                    {hasRootMenu && (
                      <div
                        className="bili-comment-more"
                        onClick={(e) => e.stopPropagation()}
                      >
                        <button
                          type="button"
                          className="bili-comment-more__btn"
                          aria-label="更多操作"
                          onClick={() =>
                            setOpenMenuId((prev) => (prev === root.id ? null : root.id))
                          }
                        >
                          <MoreDotsIcon />
                        </button>
                        {openMenuId === root.id && (
                          <div className="bili-comment-more__menu" role="menu">
                            {isVideoAuthor && (
                              <button
                                type="button"
                                role="menuitem"
                                onClick={() => void handleTogglePin(root)}
                              >
                                {root.is_pinned ? '取消置顶' : '置顶'}
                              </button>
                            )}
                            {canDeleteRoot && (
                              <button
                                type="button"
                                role="menuitem"
                                className="bili-comment-more__danger"
                                onClick={() => void handleDeleteComment(root, true)}
                              >
                                删除
                              </button>
                            )}
                          </div>
                        )}
                      </div>
                    )}
                  </div>

                  {root.is_up_liked && (
                    <div className="bili-up-liked-row">
                      <span className="bili-up-liked-pill">UP主觉得很赞</span>
                    </div>
                  )}

                  {/* 楼中楼子评论区 */}
                  {(visibleReplies.length > 0 || root.reply_count > 0) && (
                    <div className="bili-reply-list">
                      {expanded?.loading && visibleReplies.length === 0 ? (
                        <div className="bili-reply-loading">正在加载回复...</div>
                      ) : (
                        visibleReplies.map((reply) => {
                          const canDeleteReply = Boolean(
                            currentUser && (currentUser.id === reply.author.id || isVideoAuthor),
                          )
                          return (
                            <div key={reply.id} className="bili-reply-item">
                              <Link
                                to={`/space/${reply.author.id}`}
                                className="bili-reply-item__avatar"
                              >
                                <UserAvatar
                                  src={reply.author.avatar_url}
                                  nickname={reply.author.nickname}
                                  size={24}
                                />
                              </Link>

                              <div className="bili-reply-item__body">
                                <div className="bili-reply-inline">
                                  <Link
                                    to={`/space/${reply.author.id}`}
                                    className={`bili-comment-user-name ${reply.author.is_up ? 'bili-comment-user-name--up' : ''}`}
                                  >
                                    {reply.author.nickname}
                                  </Link>
                                  {reply.author.is_up && <span className="bili-up-badge">UP</span>}
                                  {reply.reply_to_user && (
                                    <span className="bili-reply-target">
                                      回复{' '}
                                      <Link
                                        to={`/space/${reply.reply_to_user.id}`}
                                        className="bili-comment-at"
                                      >
                                        @{reply.reply_to_user.nickname}
                                      </Link>
                                    </span>
                                  )}
                                  <span className="bili-reply-colon">：</span>
                                  <span className="bili-reply-text">{reply.content}</span>
                                </div>

                                <div className="bili-comment-meta bili-comment-meta--sub">
                                  <span className="bili-comment-time">
                                    {formatCommentTime(reply.created_at)}
                                  </span>

                                  <button
                                    type="button"
                                    className={`bili-comment-action ${reply.my_reaction === 1 ? 'bili-comment-action--active' : ''}`}
                                    onClick={() => void handleToggleReaction(reply, 1)}
                                    disabled={busyReactionId === reply.id}
                                    aria-label={reply.my_reaction === 1 ? '取消点赞回复' : '点赞回复'}
                                  >
                                    <ThumbUpIcon active={reply.my_reaction === 1} />
                                    {reply.like_count > 0 && (
                                      <span>{formatCount(reply.like_count)}</span>
                                    )}
                                  </button>

                                  <button
                                    type="button"
                                    className={`bili-comment-action ${reply.my_reaction === 2 ? 'bili-comment-action--active' : ''}`}
                                    onClick={() => void handleToggleReaction(reply, 2)}
                                    disabled={busyReactionId === reply.id}
                                    aria-label={reply.my_reaction === 2 ? '取消点踩回复' : '点踩回复'}
                                  >
                                    <ThumbDownIcon active={reply.my_reaction === 2} />
                                  </button>

                                  <button
                                    type="button"
                                    className="bili-comment-reply-trigger"
                                    onClick={() => handleOpenReplyBox(root.id, reply)}
                                  >
                                    回复
                                  </button>

                                  {reply.is_up_liked && (
                                    <span className="bili-up-liked-pill bili-up-liked-pill--inline">
                                      UP主觉得很赞
                                    </span>
                                  )}

                                  {canDeleteReply && (
                                    <div
                                      className="bili-comment-more"
                                      onClick={(e) => e.stopPropagation()}
                                    >
                                      <button
                                        type="button"
                                        className="bili-comment-more__btn"
                                        aria-label="更多操作"
                                        onClick={() =>
                                          setOpenMenuId((prev) =>
                                            prev === reply.id ? null : reply.id,
                                          )
                                        }
                                      >
                                        <MoreDotsIcon />
                                      </button>
                                      {openMenuId === reply.id && (
                                        <div className="bili-comment-more__menu" role="menu">
                                          <button
                                            type="button"
                                            role="menuitem"
                                            className="bili-comment-more__danger"
                                            onClick={() => void handleDeleteComment(reply, false)}
                                          >
                                            删除
                                          </button>
                                        </div>
                                      )}
                                    </div>
                                  )}
                                </div>
                              </div>
                            </div>
                          )
                        })
                      )}

                      {!expanded && root.reply_count > visibleReplies.length && (
                        <div className="bili-reply-expand">
                          <span>共 {root.reply_count} 条回复，</span>
                          <button
                            type="button"
                            className="bili-reply-expand__btn"
                            onClick={() => void loadRepliesPage(root.id, 1)}
                          >
                            点击查看
                          </button>
                        </div>
                      )}

                      {expanded && (
                        <div className="bili-reply-pager">
                          {replyTotalPages > 1 && (
                            <>
                              <span className="bili-reply-pager__info">
                                共 {replyTotalPages} 页
                              </span>
                              <button
                                type="button"
                                disabled={expanded.page <= 1 || expanded.loading}
                                onClick={() => void loadRepliesPage(root.id, expanded.page - 1)}
                              >
                                上一页
                              </button>
                              {Array.from({ length: replyTotalPages }).map((_, idx) => {
                                const pageNum = idx + 1
                                return (
                                  <button
                                    key={pageNum}
                                    type="button"
                                    className={
                                      pageNum === expanded.page
                                        ? 'bili-reply-pager__num--active'
                                        : ''
                                    }
                                    disabled={expanded.loading}
                                    onClick={() => void loadRepliesPage(root.id, pageNum)}
                                  >
                                    {pageNum}
                                  </button>
                                )
                              })}
                              <button
                                type="button"
                                disabled={expanded.page >= replyTotalPages || expanded.loading}
                                onClick={() => void loadRepliesPage(root.id, expanded.page + 1)}
                              >
                                下一页
                              </button>
                            </>
                          )}
                          <button
                            type="button"
                            className="bili-reply-pager__collapse"
                            onClick={() =>
                              setExpandedReplies((prev) => {
                                const next = { ...prev }
                                delete next[root.id]
                                return next
                              })
                            }
                          >
                            收起
                          </button>
                        </div>
                      )}
                    </div>
                  )}

                  {/* 内联楼中楼回复框 */}
                  {replyTarget?.rootId === root.id && currentUser && (
                    <div className="bili-inline-reply-box">
                      <div className="bili-inline-reply-box__avatar">
                        <UserAvatar
                          src={currentUser.avatar_url}
                          nickname={currentUser.nickname}
                          size={40}
                        />
                      </div>
                      <div className="bili-inline-reply-box__body">
                        <div className="bili-comment-composer__row">
                          <textarea
                            ref={replyTextareaRef}
                            className="bili-comment-textarea bili-comment-textarea--inline bili-comment-textarea--active"
                            value={replyDraft}
                            maxLength={MAX_COMMENT_LENGTH}
                            placeholder={`回复 @${replyTarget.nickname}：`}
                            aria-label={`回复 ${replyTarget.nickname}`}
                            onChange={(e) => setReplyDraft(e.target.value)}
                            onKeyDown={(e) => handleKeySubmit(e, handleSubmitReply)}
                          />
                          <button
                            type="button"
                            className={`bili-comment-submit bili-comment-submit--inline ${replyDraft.trim() ? 'bili-comment-submit--ready' : ''}`}
                            disabled={!replyDraft.trim() || submittingReply}
                            onClick={() => void handleSubmitReply()}
                          >
                            {submittingReply ? '发送中' : '发布'}
                          </button>
                        </div>
                        <div className="bili-comment-composer__tools">
                          <div className="bili-emoji-anchor">
                            <button
                              type="button"
                              className="bili-comment-tool-btn"
                              onClick={() => setShowReplyEmoji((prev) => !prev)}
                            >
                              <EmojiIcon />
                              <span>表情</span>
                            </button>
                            {showReplyEmoji && (
                              <div className="bili-emoji-popover" role="listbox">
                                {BILI_EMOJIS.map((emoji) => (
                                  <button
                                    key={emoji}
                                    type="button"
                                    className="bili-emoji-item"
                                    onClick={() => {
                                      setReplyDraft((prev) =>
                                        prev.length + emoji.length <= MAX_COMMENT_LENGTH
                                          ? prev + emoji
                                          : prev,
                                      )
                                      setShowReplyEmoji(false)
                                    }}
                                  >
                                    {emoji}
                                  </button>
                                ))}
                              </div>
                            )}
                          </div>
                          <button
                            type="button"
                            className="bili-inline-reply-cancel"
                            onClick={() => {
                              setReplyTarget(null)
                              setReplyDraft('')
                            }}
                          >
                            取消回复
                          </button>
                        </div>
                      </div>
                    </div>
                  )}
                </div>
              </article>
            )
          })}
        </div>
      )}

      {!loading && totalRootPages > 1 && (
        <div className="bili-comment-pagination" aria-label="评论分页">
          <button
            type="button"
            disabled={page <= 1}
            onClick={() => setPage((prev) => Math.max(1, prev - 1))}
          >
            上一页
          </button>
          <span className="bili-comment-pagination__info">
            第 {page} / {totalRootPages} 页
          </span>
          <button
            type="button"
            disabled={page >= totalRootPages}
            onClick={() => setPage((prev) => Math.min(totalRootPages, prev + 1))}
          >
            下一页
          </button>
        </div>
      )}
    </section>
  )
}
