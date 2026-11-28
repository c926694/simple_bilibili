import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AuthProvider } from '../../context/AuthContext'
import { RankingsPage } from './RankingsPage'

function jsonResponse(payload: unknown): Response {
  return new Response(JSON.stringify(payload), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

function makeRanking(rank: number, bvid: string, title: string, hotScore: number) {
  return {
    rank,
    hot_score: hotScore,
    video: {
      id: String(1000 + rank),
      bv_id: bvid,
      title,
      description: '简介',
      cover_url: '/storage/covers/1/cover.jpg',
      duration_sec: 120,
      status: 3,
      published_at: '2026-11-28T10:00:00Z',
      created_at: '2026-11-28T10:00:00Z',
      category: { id: 4, name: '游戏' },
      author: {
        id: '2001',
        username: 'up1',
        nickname: '热门UP主',
        avatar_url: '',
      },
      stat: {
        play_count: 1000,
        danmaku_count: 50,
        like_count: 100,
        coin_count: 20,
        favorite_count: 30,
        share_count: 10,
        comment_count: 15,
      },
    },
  }
}

describe('RankingsPage 全站与分区排行榜切换', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('加载全站排行榜并支持切换至分区排行榜', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      if (url === '/api/v1/categories') {
        return jsonResponse({
          code: 0,
          data: [
            { id: 1, name: '动画', sort_order: 1 },
            { id: 4, name: '游戏', sort_order: 4 },
          ],
          msg: 'ok',
        })
      }
      if (url.startsWith('/api/v1/rankings')) {
        if (url.includes('category_id=4')) {
          return jsonResponse({
            code: 0,
            data: {
              items: [makeRanking(1, 'BV2X4GAME01', '游戏分区榜首视频', 88.5)],
              category_id: 4,
              updated_at: '2026-11-28T10:00:00Z',
            },
            msg: 'ok',
          })
        }
        return jsonResponse({
          code: 0,
          data: {
            items: [makeRanking(1, 'BV2X4ALL001', '全站榜首视频', 156.2)],
            category_id: 0,
            updated_at: '2026-11-28T10:00:00Z',
          },
          msg: 'ok',
        })
      }
      return jsonResponse({ code: 10004, data: null, msg: 'not found' })
    })

    render(
      <MemoryRouter initialEntries={['/rankings']}>
        <AuthProvider>
          <RankingsPage />
        </AuthProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByText('全站榜首视频')).toBeInTheDocument()
    expect(screen.getByText('156.2')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '游戏' }))
    expect(await screen.findByText('游戏分区榜首视频')).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.queryByText('全站榜首视频')).not.toBeInTheDocument()
    })
    expect(fetchSpy.mock.calls.some((call) => String(call[0]).includes('category_id=4'))).toBe(true)
  })
})
