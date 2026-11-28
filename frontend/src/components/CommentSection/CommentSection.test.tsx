import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { tokenStorage } from '../../api/client'
import type { CommentItem } from '../../types/comment'
import { CommentSection } from './CommentSection'

function jsonResponse(payload: unknown): Response {
  return new Response(JSON.stringify(payload), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

const UP_USER = {
  id: '100',
  username: 'up_user',
  nickname: '演示UP主',
  email: null,
  phone: null,
  avatar_url: '/avatars/default.webp',
  bio: '',
  coin_balance: 10,
  follower_count: 0,
  following_count: 0,
  created_at: '2026-11-26T23:00:00Z',
}

const INITIAL_ROOT: CommentItem = {
  id: '5001',
  video_id: '9001',
  root_id: '0',
  parent_id: '0',
  content: '这是一条热评内容',
  like_count: 5,
  reply_count: 4,
  is_pinned: false,
  is_up_liked: false,
  my_reaction: 0,
  created_at: '2026-11-27T12:00:00Z',
  author: {
    id: '200',
    nickname: '观众甲',
    avatar_url: '/avatars/default.webp',
    is_up: false,
  },
  reply_to_user: null,
  replies_preview: [
    {
      id: '5002',
      video_id: '9001',
      root_id: '5001',
      parent_id: '5001',
      content: '第一条预览回复',
      like_count: 1,
      reply_count: 0,
      is_pinned: false,
      is_up_liked: false,
      my_reaction: 0,
      created_at: '2026-11-27T12:05:00Z',
      author: {
        id: '201',
        nickname: '观众乙',
        avatar_url: '/avatars/default.webp',
        is_up: false,
      },
      reply_to_user: null,
    },
  ],
}

describe('CommentSection 哔哩哔哩风格评论区交互', () => {
  beforeEach(() => {
    localStorage.clear()
    tokenStorage.setTokens({ access_token: 'acc', refresh_token: 'ref' })
  })

  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('支持发表评论、点赞触发 UP主觉得很赞、置顶及展开楼中楼回复', async () => {
    const onTotalCountChange = vi.fn()
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input)
      const method = (init?.method || 'GET').toUpperCase()
      if (url.startsWith('/api/v1/videos/BVTEST/comments') && method === 'GET') {
        return jsonResponse({
          code: 0,
          data: {
            items: [INITIAL_ROOT],
            total: 1,
            total_all: 5,
            page: 1,
            page_size: 20,
          },
          msg: 'ok',
        })
      }
      if (url === '/api/v1/videos/BVTEST/comments' && method === 'POST') {
        const body = JSON.parse(String(init?.body))
        if (body.parent_id) {
          return jsonResponse({
            code: 0,
            data: {
              id: '5099',
              video_id: '9001',
              root_id: '5001',
              parent_id: body.parent_id,
              content: body.content,
              like_count: 0,
              reply_count: 0,
              is_pinned: false,
              is_up_liked: false,
              my_reaction: 0,
              created_at: '2026-11-27T13:00:00Z',
              author: {
                id: UP_USER.id,
                nickname: UP_USER.nickname,
                avatar_url: UP_USER.avatar_url,
                is_up: true,
              },
              reply_to_user: { id: '201', nickname: '观众乙' },
            },
            msg: 'ok',
          })
        }
        return jsonResponse({
          code: 0,
          data: {
            id: '5010',
            video_id: '9001',
            root_id: '0',
            parent_id: '0',
            content: body.content,
            like_count: 0,
            reply_count: 0,
            is_pinned: false,
            is_up_liked: false,
            my_reaction: 0,
            created_at: '2026-11-27T12:30:00Z',
            author: {
              id: UP_USER.id,
              nickname: UP_USER.nickname,
              avatar_url: UP_USER.avatar_url,
              is_up: true,
            },
            reply_to_user: null,
            replies_preview: [],
          },
          msg: 'ok',
        })
      }
      if (url === '/api/v1/comments/5001/reaction' && method === 'POST') {
        return jsonResponse({
          code: 0,
          data: { my_reaction: 1, like_count: 6, is_up_liked: true },
          msg: 'ok',
        })
      }
      if (url === '/api/v1/comments/5001/pin' && method === 'POST') {
        return jsonResponse({
          code: 0,
          data: { is_pinned: true },
          msg: 'ok',
        })
      }
      if (url.startsWith('/api/v1/comments/5001/replies') && method === 'GET') {
        return jsonResponse({
          code: 0,
          data: {
            items: [
              ...(INITIAL_ROOT.replies_preview ?? []),
              {
                id: '5003',
                video_id: '9001',
                root_id: '5001',
                parent_id: '5002',
                content: '展开后的第二条楼中楼回复',
                like_count: 0,
                reply_count: 0,
                is_pinned: false,
                is_up_liked: false,
                my_reaction: 0,
                created_at: '2026-11-27T12:10:00Z',
                author: {
                  id: '202',
                  nickname: '观众丙',
                  avatar_url: '/avatars/default.webp',
                  is_up: false,
                },
                reply_to_user: { id: '201', nickname: '观众乙' },
              },
            ],
            total: 2,
            page: 1,
            page_size: 10,
          },
          msg: 'ok',
        })
      }
      return jsonResponse({ code: 10004, data: null, msg: 'not found' })
    })

    render(
      <MemoryRouter>
        <CommentSection
          bvid="BVTEST"
          videoAuthorId="100"
          initialTotalCount={5}
          currentUser={UP_USER}
          onRequireLogin={vi.fn()}
          onTotalCountChange={onTotalCountChange}
        />
      </MemoryRouter>,
    )

    expect(await screen.findByText('这是一条热评内容')).toBeInTheDocument()
    expect(screen.getByText('第一条预览回复')).toBeInTheDocument()

    // 发表根评论
    fireEvent.change(screen.getByLabelText('发表评论输入框'), {
      target: { value: 'UP主发的新评论' },
    })
    fireEvent.click(screen.getByRole('button', { name: '发布' }))
    expect(await screen.findByText('UP主发的新评论')).toBeInTheDocument()

    // 点赞触发 UP主觉得很赞
    const likeButtons = screen.getAllByRole('button', { name: '点赞评论' })
    fireEvent.click(likeButtons[1])
    expect(await screen.findByText('UP主觉得很赞')).toBeInTheDocument()

    // 置顶热评
    const moreButtons = screen.getAllByRole('button', { name: '更多操作' })
    fireEvent.click(moreButtons[1])
    fireEvent.click(screen.getByRole('menuitem', { name: '置顶' }))
    expect(await screen.findByText('置顶')).toBeInTheDocument()

    // 展开楼中楼
    fireEvent.click(screen.getByRole('button', { name: '点击查看' }))
    expect(await screen.findByText('展开后的第二条楼中楼回复')).toBeInTheDocument()
    expect(screen.getByText('@观众乙')).toBeInTheDocument()

    await waitFor(() => {
      expect(fetchSpy).toHaveBeenCalled()
    })
    expect(onTotalCountChange).toHaveBeenCalledWith(6)
    const listCalls = fetchSpy.mock.calls.filter(
      (c) =>
        String(c[0]).startsWith('/api/v1/videos/BVTEST/comments') &&
        ((c[1] as RequestInit | undefined)?.method || 'GET').toUpperCase() === 'GET',
    )
    expect(listCalls).toHaveLength(1)
  })
})
