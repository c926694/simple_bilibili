import type { VideoSummary } from './video'

export interface HomeBanner {
  id: string
  title: string
  image_url: string
  link_url: string
  sort_order: number
}

export interface RecommendationFeedResponse {
  items: VideoSummary[]
  page_size: number
}

export interface RankingItem {
  rank: number
  hot_score: number
  video: VideoSummary
}

export interface RankingsResponse {
  items: RankingItem[]
  category_id: number
  updated_at: string
}

export interface RelatedVideosResponse {
  items: VideoSummary[]
}

export interface DislikeResponse {
  disliked: boolean
}
