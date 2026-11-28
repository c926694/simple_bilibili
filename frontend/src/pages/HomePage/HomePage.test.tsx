import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AuthProvider } from '../../context/AuthContext'
import { HomePage } from './HomePage'

function jsonResponse(payload: unknown): Response {
  return new Response(JSON.stringify(payload), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

function makeVideo(id: string, bvid: string, title: string) {
  return {
    id,
    bv_id: bvid,
    title,
    description: '简介',
    cover_url: '/storage/covers/1/cover.jpg',
    duration_sec: 120,
    status: 3,
    published_at: '2026-11-27T10:00:00Z',
    created_at: '2026-11-27T10:00:00Z',
    category: { id: 1, name: '动画' },
    author: {
      id: '2001',
      username: 'up1',
      nickname: '测试UP主',
      avatar_url: '/avatars/default.webp',
    },
    stat: {
      play_count: 100,
      danmaku_count: 10,
      like_count: 5,
      coin_count: 2,
      favorite_count: 1,
      share_count: 0,
      comment_count: 0,
    },
  }
}

describe('HomePage 游标分页加载更多', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('支持携 next_cursor 追加列表并在切换排序时重置游标', async () => {
    const firstVideo = makeVideo('101', 'BV2X4CUR001', '第一页视频')
    const secondVideo = makeVideo('102', 'BV2X4CUR002', '第二页视频')
    const hotVideo = makeVideo('103', 'BV2X4HOT001', '热门榜视频')

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      if (url === '/api/v1/categories') {
        return jsonResponse({ code: 0, data: [{ id: 1, name: '动画', sort_order: 1 }], msg: 'ok' })
      }
      if (url === '/api/v1/home/banners') {
        return jsonResponse({ code: 0, data: [], msg: 'ok' })
      }
      if (url.startsWith('/api/v1/recommendations/feed')) {
        const parsed = new URL(url, 'http://localhost')
        const exclude = parsed.searchParams.get('exclude_ids')
        if (exclude?.includes('901')) {
          return jsonResponse({
            code: 0,
            data: {
              items: [makeVideo('902', 'BV2X4REC002', '换一换新推荐视频')],
              page_size: 5,
            },
            msg: 'ok',
          })
        }
        return jsonResponse({
          code: 0,
          data: {
            items: [makeVideo('901', 'BV2X4REC001', '初始个性推荐视频')],
            page_size: 5,
          },
          msg: 'ok',
        })
      }
      if (url.startsWith('/api/v1/videos?')) {
        const parsed = new URL(url, 'http://localhost')
        const sort = parsed.searchParams.get('sort')
        const cursor = parsed.searchParams.get('cursor')
        if (sort === 'hot') {
          return jsonResponse({
            code: 0,
            data: {
              items: [hotVideo],
              total: 1,
              page_size: 16,
              next_cursor: '',
              has_more: false,
            },
            msg: 'ok',
          })
        }
        if (!cursor) {
          return jsonResponse({
            code: 0,
            data: {
              items: [firstVideo],
              total: 2,
              page_size: 16,
              next_cursor: 'cursor-page-2',
              has_more: true,
            },
            msg: 'ok',
          })
        }
        if (cursor === 'cursor-page-2') {
          return jsonResponse({
            code: 0,
            data: {
              items: [firstVideo, secondVideo],
              total: 2,
              page_size: 16,
              next_cursor: '',
              has_more: false,
            },
            msg: 'ok',
          })
        }
      }
      return jsonResponse({ code: 10004, data: null, msg: 'not found' })
    })

    render(
      <MemoryRouter initialEntries={['/']}>
        <AuthProvider>
          <HomePage />
        </AuthProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByText('初始个性推荐视频')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '换一换' }))
    expect(await screen.findByText('换一换新推荐视频')).toBeInTheDocument()

    expect((await screen.findAllByText('第一页视频')).length).toBeGreaterThanOrEqual(1)
    const loadMoreBtn = screen.getByRole('button', { name: '加载更多' })
    fireEvent.click(loadMoreBtn)

    expect((await screen.findAllByText('第二页视频')).length).toBeGreaterThanOrEqual(1)
    const feedSection = screen.getByLabelText('全站视频列表')
    expect(feedSection.querySelectorAll('.bili-video-card')).toHaveLength(2)
    expect(screen.getByText('已经到底啦')).toBeInTheDocument()

    const nextSlideBtn = screen.getByRole('button', { name: '下一张轮播' })
    fireEvent.click(nextSlideBtn)
    const bannerTitle = document.querySelector('.hero-banner-title')
    expect(bannerTitle).toHaveTextContent('第二页视频')

    const listUrls = fetchSpy.mock.calls
      .map((call) => String(call[0]))
      .filter((u) => u.startsWith('/api/v1/videos?'))
    expect(listUrls[0]).not.toContain('page=')
    expect(listUrls[0]).not.toContain('cursor=')
    expect(listUrls[1]).toContain('cursor=cursor-page-2')

    fireEvent.click(screen.getByRole('button', { name: '全站热门' }))
    expect((await screen.findAllByText('热门榜视频')).length).toBeGreaterThanOrEqual(1)
    await waitFor(() => {
      expect(screen.queryByText('第二页视频')).not.toBeInTheDocument()
    })
    const hotUrl = fetchSpy.mock.calls
      .map((call) => String(call[0]))
      .filter((u) => u.includes('sort=hot'))[0]
    expect(hotUrl).not.toContain('cursor=')
  })

  it('拦截轮播图中的 javascript 协议链接并回退至首页', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      if (url === '/api/v1/categories') {
        return jsonResponse({ code: 0, data: [], msg: 'ok' })
      }
      if (url === '/api/v1/home/banners') {
        return jsonResponse({
          code: 0,
          data: [
            {
              id: '1',
              title: '异常协议轮播',
              image_url: '/storage/covers/1/banner.jpg',
              link_url: 'javascript:alert(1)',
              sort_order: 1,
            },
          ],
          msg: 'ok',
        })
      }
      if (url.startsWith('/api/v1/recommendations/feed')) {
        return jsonResponse({ code: 0, data: { items: [], page_size: 6 }, msg: 'ok' })
      }
      if (url.startsWith('/api/v1/videos?')) {
        return jsonResponse({
          code: 0,
          data: { items: [], total: 0, page_size: 15, next_cursor: '', has_more: false },
          msg: 'ok',
        })
      }
      return jsonResponse({ code: 10004, data: null, msg: 'not found' })
    })

    render(
      <MemoryRouter initialEntries={['/']}>
        <AuthProvider>
          <HomePage />
        </AuthProvider>
      </MemoryRouter>,
    )

    const bannerLinks = await screen.findAllByRole('link', { name: '异常协议轮播' })
    expect(bannerLinks.length).toBeGreaterThanOrEqual(1)
    for (const link of bannerLinks) {
      expect(link).toHaveAttribute('href', '/')
    }
  })
})
