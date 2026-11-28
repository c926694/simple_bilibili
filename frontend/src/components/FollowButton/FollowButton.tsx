import { useEffect, useState } from 'react'
import { ApiError } from '../../api/client'
import { socialApi } from '../../api/social'
import { useAuth } from '../../context/AuthContext'
import type { FollowActionResult } from '../../types/social'
import './FollowButton.css'

interface FollowButtonProps {
  targetUserId: string
  initialFollowing?: boolean
  initialMutual?: boolean
  fetchStatus?: boolean
  size?: 'sm' | 'md'
  className?: string
  onChanged?: (result: FollowActionResult) => void
}

export function FollowButton({
  targetUserId,
  initialFollowing = false,
  initialMutual = false,
  fetchStatus = false,
  size = 'md',
  className = '',
  onChanged,
}: FollowButtonProps) {
  const { user, setUser, openAuthModal } = useAuth()
  const [isFollowing, setIsFollowing] = useState(initialFollowing)
  const [isMutual, setIsMutual] = useState(initialMutual)
  const [hovering, setHovering] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [errorMsg, setErrorMsg] = useState('')

  useEffect(() => {
    setIsFollowing(initialFollowing)
    setIsMutual(initialMutual)
  }, [initialFollowing, initialMutual, targetUserId])

  useEffect(() => {
    if (!fetchStatus || !targetUserId) {
      return
    }
    if (!user || user.id === targetUserId) {
      setIsFollowing(false)
      setIsMutual(false)
      return
    }
    let cancelled = false
    socialApi
      .getFollowStatus(targetUserId)
      .then((res) => {
        if (!cancelled) {
          setIsFollowing(res.is_following)
          setIsMutual(res.is_mutual)
        }
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [fetchStatus, targetUserId, user?.id])

  if (user && user.id === targetUserId) {
    return null
  }

  const handleClick = async () => {
    if (!user) {
      openAuthModal('login')
      return
    }
    if (submitting) {
      return
    }
    setSubmitting(true)
    setErrorMsg('')
    try {
      const result = isFollowing
        ? await socialApi.unfollowUser(targetUserId)
        : await socialApi.followUser(targetUserId)
      setIsFollowing(result.is_following)
      setIsMutual(result.is_mutual)
      if (user.following_count !== result.following_count) {
        setUser({ ...user, following_count: result.following_count })
      }
      onChanged?.(result)
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : '操作失败，请稍后重试')
    } finally {
      setSubmitting(false)
    }
  }

  const label = submitting
    ? '处理中...'
    : isFollowing
      ? hovering
        ? '取消关注'
        : isMutual
          ? '已互粉'
          : '已关注'
      : '+ 关注'

  return (
    <span className={`follow-btn-wrap ${className}`.trim()}>
      <button
        type="button"
        className={`follow-btn follow-btn--${size} ${isFollowing ? 'follow-btn--following' : 'follow-btn--primary'}`}
        disabled={submitting}
        onClick={() => void handleClick()}
        onMouseEnter={() => setHovering(true)}
        onMouseLeave={() => setHovering(false)}
      >
        {label}
      </button>
      {errorMsg && (
        <span className="follow-btn__error" role="alert">
          {errorMsg}
        </span>
      )}
    </span>
  )
}
