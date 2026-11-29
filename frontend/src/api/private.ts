import { apiRequest } from './client'

export interface PrivateMessage {
  id: string
  conversation_id: string
  sender_id: string
  content: string
  created_at: string
}

export interface PrivateConversation {
  id: string
  peer: { id: string; nickname: string; avatar_url: string }
  last_message: PrivateMessage
  last_read_message_id: string
  unread_count: number
}

interface Page<T> {
  items: T[]
  next_cursor: string
}

const base = '/api/v1/private'
const page = (cursor: string) => cursor ? `?cursor=${encodeURIComponent(cursor)}` : ''

export const privateApi = {
  conversations(cursor = '') {
    return apiRequest<Page<PrivateConversation>>(`${base}/conversations${page(cursor)}`, { auth: true })
  },
  history(id: string, cursor = '') {
    return apiRequest<Page<PrivateMessage>>(`${base}/conversations/${id}/messages${page(cursor)}`, { auth: true })
  },
  send(recipient_id: string, content: string, client_message_id: string) {
    return apiRequest<PrivateMessage>(`${base}/messages`, {
      method: 'POST', auth: true, body: { recipient_id, content, client_message_id },
    })
  },
  read(id: string, last_read_message_id: string) {
    return apiRequest(`${base}/conversations/${id}/read`, {
      method: 'PUT', auth: true, body: { last_read_message_id },
    })
  },
}
