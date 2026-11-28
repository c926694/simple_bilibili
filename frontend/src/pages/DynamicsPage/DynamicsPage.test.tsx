import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { tokenStorage } from '../../api/client'
import { AuthProvider } from '../../context/AuthContext'
import { DynamicsPage } from './DynamicsPage'

function jsonResponse(payload: unknown): Response {
  return new Response(JSON.stringify(payload), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

const ME = {
  id: '2001',
  username: 'alice',
  nickname: '爱丽丝',
  email: null,
  phone: null,
  avatar_url: '/avatars/default.webp',
  bio: '',
  coin_balance: 10,
  follower_count: 3,
  following_count: 1,
  created_at: '2026-11-26T23:00:00Z',
}

describe('DynamicsPage 发布图文动态与游标流', () => {
  beforeEach(() => {
    localStorage.clear()
    tokenStorage.setTokens({ access_token: 'acc', refresh_token: 'ref' })
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:dyn-preview')
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  })

  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('支持本地选图预览、发布直传并展示新动态与加载更多', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input)
      const method = (init?.method || 'GET').toUpperCase()
      if (url === '/api/v1/users/me' && method === 'GET') {
        return jsonResponse({ code: 0, data: ME, msg: 'ok' })
      }
      if (url === '/api/v1/users/me/checkin' && method === 'GET') {
        return jsonResponse({
          code: 0,
          data: { checked_in_today: true, coin_balance: 10, just_checked_in: false },
          msg: 'ok',
        })
      }
      if (url === '/api/v1/notifications/unread-count' && method === 'GET') {
        return jsonResponse({
          code: 0,
          data: { total: 2, reply: 1, like: 1, follow: 0, system: 0 },
          msg: 'ok',
        })
      }
      if (url.startsWith('/api/v1/users/2001/following') && method === 'GET') {
        return jsonResponse({
          code: 0,
          data: { items: [], total: 0, page_size: 30, next_cursor: '', has_more: false },
          msg: 'ok',
        })
      }
      if (url.startsWith('/api/v1/dynamics/feed') && method === 'GET') {
        if (url.includes('cursor=dyn-next-1')) {
          return jsonResponse({
            code: 0,
            data: {
              items: [
                {
                  id: '9001',
                  dynamic_type: 2,
                  content: '更早的一条动态',
                  image_urls: [],
                  created_at: '2026-11-27T10:00:00Z',
                  author: { id: '2001', username: 'alice', nickname: '爱丽丝', avatar_url: '' },
                  video: null,
                },
              ],
              page_size: 20,
              next_cursor: '',
              has_more: false,
            },
            msg: 'ok',
          })
        }
        return jsonResponse({
          code: 0,
          data: {
            items: [
              {
                id: '9002',
                dynamic_type: 1,
                content: '',
                image_urls: [],
                created_at: '2026-11-28T09:00:00Z',
                author: { id: '2002', username: 'bob', nickname: '鲍勃', avatar_url: '' },
                video: {
                  id: '3001',
                  bv_id: 'BV2X4DYN001',
                  title: '新投稿测试视频',
                  description: '简介',
                  cover_url: '/storage/covers/2002/1.jpg',
                  duration_sec: 95,
                  published_at: '2026-11-28T09:00:00Z',
                  stat: {
                    play_count: 12,
                    danmaku_count: 1,
                    like_count: 3,
                    coin_count: 0,
                    favorite_count: 0,
                    share_count: 0,
                    comment_count: 0,
                  },
                },
              },
            ],
            page_size: 20,
            next_cursor: 'dyn-next-1',
            has_more: true,
          },
          msg: 'ok',
        })
      }
      if (url === '/api/v1/uploads/image-presign' && method === 'POST') {
        return jsonResponse({
          code: 0,
          data: {
            upload_url: 'http://127.0.0.1:8088/bilibili/tmp/dynamics/2001/1.png?sig=1',
            object_key: 'tmp/dynamics/2001/1.png',
            public_url: '/storage/tmp/dynamics/2001/1.png',
            headers: { 'Content-Type': 'image/png' },
            expires_in: 300,
          },
          msg: 'ok',
        })
      }
      if (url.startsWith('http://127.0.0.1:8088/bilibili/tmp/dynamics/') && method === 'PUT') {
        return new Response(null, { status: 200 })
      }
      if (url === '/api/v1/dynamics' && method === 'POST') {
        return jsonResponse({
          code: 0,
          data: {
            id: '9003',
            dynamic_type: 2,
            content: '今天刚发一条新动态',
            image_urls: ['/storage/dynamics/2001/1.png'],
            created_at: '2026-11-28T10:00:00Z',
            author: { id: '2001', username: 'alice', nickname: '爱丽丝', avatar_url: '' },
            video: null,
          },
          msg: 'ok',
        })
      }
      return jsonResponse({ code: 10004, data: null, msg: 'not found' })
    })

    render(
      <MemoryRouter initialEntries={['/dynamics']}>
        <AuthProvider>
          <DynamicsPage />
        </AuthProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByText('新投稿测试视频')).toBeInTheDocument()

    const file = new File(['png-bytes'], 'photo.png', { type: 'image/png' })
    fireEvent.change(screen.getByLabelText('选择动态配图'), { target: { files: [file] } })
    expect(screen.getByAltText('photo.png')).toBeInTheDocument()
    expect(fetchSpy.mock.calls.map((c) => String(c[0]))).not.toContain(
      '/api/v1/uploads/image-presign',
    )

    fireEvent.change(screen.getByLabelText('发布图文动态正文'), {
      target: { value: '今天刚发一条新动态' },
    })
    fireEvent.click(screen.getByRole('button', { name: '发布' }))

    expect(await screen.findByText('今天刚发一条新动态')).toBeInTheDocument()
    expect(await screen.findByText('动态发布成功')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '加载更多' }))
    expect(await screen.findByText('更早的一条动态')).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.getByText('已经到底啦')).toBeInTheDocument()
    })
  })
})
