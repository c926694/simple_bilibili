import { apiRequest } from './client'
import type {
  DislikeResponse,
  HomeBanner,
  RankingsResponse,
  RecommendationFeedResponse,
  RelatedVideosResponse,
} from '../types/recommend'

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

export const recommendApi = {
  listHomeBanners(): Promise<HomeBanner[]> {
    return apiRequest<HomeBanner[]>('/api/v1/home/banners', {
      method: 'GET',
      auth: false,
    })
  },

  getRecommendationFeed(params: {
    page_size?: number
    exclude_ids?: string[]
  } = {}): Promise<RecommendationFeedResponse> {
    const exclude = params.exclude_ids && params.exclude_ids.length > 0
      ? params.exclude_ids.slice(-100).join(',')
      : undefined
    return apiRequest<RecommendationFeedResponse>(
      `/api/v1/recommendations/feed${buildQuery({
        page_size: params.page_size,
        exclude_ids: exclude,
      })}`,
      {
        method: 'GET',
        auth: true,
      },
    )
  },

  dislikeVideo(bvid: string): Promise<DislikeResponse> {
    return apiRequest<DislikeResponse>(
      `/api/v1/videos/${encodeURIComponent(bvid)}/dislike`,
      {
        method: 'POST',
        auth: true,
      },
    )
  },

  listRankings(params: {
    category_id?: number
    limit?: number
  } = {}): Promise<RankingsResponse> {
    return apiRequest<RankingsResponse>(`/api/v1/rankings${buildQuery(params)}`, {
      method: 'GET',
      auth: false,
    })
  },

  listRelatedVideos(bvid: string, limit = 8): Promise<RelatedVideosResponse> {
    return apiRequest<RelatedVideosResponse>(
      `/api/v1/videos/${encodeURIComponent(bvid)}/related${buildQuery({ limit })}`,
      {
        method: 'GET',
        auth: true,
      },
    )
  },
}
