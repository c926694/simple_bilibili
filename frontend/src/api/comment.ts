import { apiRequest } from './client'
import type {
  CommentDeleteResponse,
  CommentItem,
  CommentListResponse,
  CommentPinResponse,
  CommentReactionResponse,
  CommentRepliesResponse,
  CommentSort,
  CreateCommentRequest,
} from '../types/comment'

export const commentApi = {
  listComments(
    bvid: string,
    params: { sort?: CommentSort; page?: number; page_size?: number } = {},
  ): Promise<CommentListResponse> {
    const query = new URLSearchParams()
    if (params.sort) {
      query.set('sort', params.sort)
    }
    if (params.page) {
      query.set('page', String(params.page))
    }
    if (params.page_size) {
      query.set('page_size', String(params.page_size))
    }
    const qs = query.toString()
    return apiRequest<CommentListResponse>(
      `/api/v1/videos/${encodeURIComponent(bvid)}/comments${qs ? `?${qs}` : ''}`,
    )
  },

  listReplies(
    rootCommentId: string,
    params: { page?: number; page_size?: number } = {},
  ): Promise<CommentRepliesResponse> {
    const query = new URLSearchParams()
    if (params.page) {
      query.set('page', String(params.page))
    }
    if (params.page_size) {
      query.set('page_size', String(params.page_size))
    }
    const qs = query.toString()
    return apiRequest<CommentRepliesResponse>(
      `/api/v1/comments/${encodeURIComponent(rootCommentId)}/replies${qs ? `?${qs}` : ''}`,
    )
  },

  createComment(bvid: string, req: CreateCommentRequest): Promise<CommentItem> {
    return apiRequest<CommentItem>(`/api/v1/videos/${encodeURIComponent(bvid)}/comments`, {
      method: 'POST',
      auth: true,
      body: req,
    })
  },

  deleteComment(commentId: string): Promise<CommentDeleteResponse> {
    return apiRequest<CommentDeleteResponse>(
      `/api/v1/comments/${encodeURIComponent(commentId)}`,
      {
        method: 'DELETE',
        auth: true,
      },
    )
  },

  setReaction(commentId: string, type: 0 | 1 | 2): Promise<CommentReactionResponse> {
    return apiRequest<CommentReactionResponse>(
      `/api/v1/comments/${encodeURIComponent(commentId)}/reaction`,
      {
        method: 'POST',
        auth: true,
        body: { type },
      },
    )
  },

  pinComment(commentId: string): Promise<CommentPinResponse> {
    return apiRequest<CommentPinResponse>(
      `/api/v1/comments/${encodeURIComponent(commentId)}/pin`,
      {
        method: 'POST',
        auth: true,
      },
    )
  },

  unpinComment(commentId: string): Promise<CommentPinResponse> {
    return apiRequest<CommentPinResponse>(
      `/api/v1/comments/${encodeURIComponent(commentId)}/pin`,
      {
        method: 'DELETE',
        auth: true,
      },
    )
  },
}
