import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { tokenStorage } from '../../api/client'
import { AuthProvider } from '../../context/AuthContext'
import { MessagesPage } from './MessagesPage'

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
  follower_count: 1,
  following_count: 1,
  created_at: '2026-11-26T23:00:00Z',
}

describe('MessagesPage 站内消息分类与已读状态', () => {
  beforeEach(() => {
    localStorage.clear()
    tokenStorage.setTokens({ access_token: 'acc', refresh_token: 'ref' })
  })

  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('展示分类未读角标并支持一键全部已读', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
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
          data: { total: 2, reply: 1, like: 0, follow: 1, system: 0 },
          msg: 'ok',
        })
      }
      if (url.startsWith('/api/v1/notifications') && method === 'GET') {
        return jsonResponse({
          code: 0,
          data: {
            items: [
              {
                id: '8001',
                notify_type: 1,
                target_type: 2,
                target_id: '7001',
                content: '评论很赞！',
                is_read: false,
                created_at: '2026-11-28T10:00:00Z',
                sender: { id: '2002', username: 'bob', nickname: '鲍勃', avatar_url: '' },
                video: { bv_id: 'BV2X4MSG001', title: '测试视频', cover_url: '' },
              },
            ],
            total: 1,
            page_size: 20,
            next_cursor: '',
            has_more: false,
          },
          msg: 'ok',
        })
      }
      if (url === '/api/v1/notifications/read' && method === 'POST') {
        return jsonResponse({
          code: 0,
          data: { total: 0, reply: 0, like: 0, follow: 0, system: 0 },
          msg: 'ok',
        })
      }
      return jsonResponse({ code: 10004, data: null, msg: 'not found' })
    })

    render(
      <MemoryRouter initialEntries={['/messages']}>
        <AuthProvider>
          <MessagesPage />
        </AuthProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByText('评论很赞！')).toBeInTheDocument()
    const readAllBtn = screen.getByRole('button', { name: '全部已读' })
    expect(readAllBtn).not.toBeDisabled()

    fireEvent.click(readAllBtn)
    await waitFor(() => {
      expect(readAllBtn).toBeDisabled()
    })
  })
})
