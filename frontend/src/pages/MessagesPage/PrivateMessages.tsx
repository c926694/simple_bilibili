import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError, tokenStorage } from '../../api/client'
import { privateApi, type PrivateConversation, type PrivateMessage } from '../../api/private'
import { userApi } from '../../api/user'
import { UserAvatar } from '../../components/UserAvatar/UserAvatar'

export function PrivateMessages({ userId, peerId, onSelect }: {
  userId: string
  peerId: string
  onSelect: (id: string) => void
}) {
  const [conversations, setConversations] = useState<PrivateConversation[]>([])
  const [conversationCursor, setConversationCursor] = useState('')
  const [revision, setRevision] = useState(0)
  const [error, setError] = useState('')
  const expanded = useRef(false)
  const refresh = useCallback(() => setRevision((value) => value + 1), [])

  useEffect(() => {
    let active = true
    privateApi.conversations().then(({ items, next_cursor }) => {
      if (active) {
        setConversations((current) => expanded.current
          ? [...items, ...current.filter((item) => !items.some(({ id }) => id === item.id))]
          : items)
        if (!expanded.current) setConversationCursor(next_cursor)
      }
    }).catch((err: Error) => { if (active) setError(err.message) })
    return () => { active = false }
  }, [userId, revision])

  useEffect(() => {
    let socket: WebSocket
    let retry: number
    let stopped = false
    const connect = () => {
      const token = tokenStorage.getAccessToken()
      if (!token) return
      const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
      socket = new WebSocket(`${protocol}//${window.location.host}/ws/private-messages`, ['bilibili', `bearer.${token}`])
      socket.onopen = refresh
      socket.onmessage = refresh
      socket.onclose = () => {
        if (!stopped) retry = window.setTimeout(connect, 2000)
      }
    }
    connect()
    return () => {
      stopped = true
      clearTimeout(retry)
      socket?.close()
    }
  }, [userId, refresh])

  const conversation = conversations.find((item) => item.peer.id === peerId)
  const loadMore = async () => {
    try {
      const { items, next_cursor } = await privateApi.conversations(conversationCursor)
      expanded.current = true
      setConversations((current) => [...current, ...items.filter((item) => !current.some(({ id }) => id === item.id))])
      setConversationCursor(next_cursor)
    } catch (err) {
      setError((err as Error).message)
    }
  }

  return (
    <section className="messages-main">
      <div className="messages-main__header"><div className="messages-main__heading"><h2>我的私信</h2></div></div>
      {error && <p role="alert" className="messages-load-more__error">{error}</p>}
      <div className="private-layout">
        <nav className="private-conversations" aria-label="私信会话">
          {conversations.map((item) => (
            <button key={item.id} type="button" aria-pressed={peerId === item.peer.id}
              className="private-conversation" onClick={() => onSelect(item.peer.id)}>
              <UserAvatar src={item.peer.avatar_url} nickname={item.peer.nickname} size={36} />
              <span><strong>{item.peer.nickname}</strong><small>{item.last_message.content}</small></span>
              {item.unread_count > 0 && <span className="messages-nav__badge" aria-label={`${item.unread_count} 条未读`}>{item.unread_count}</span>}
            </button>
          ))}
          {conversationCursor && <button className="messages-load-more__btn" onClick={() => void loadMore()}>更多会话</button>}
          {conversations.length === 0 && <div className="messages-empty">暂无私信</div>}
        </nav>
        {peerId && peerId !== userId
          ? <PrivateThread key={peerId} userId={userId} peerId={peerId} conversation={conversation}
              revision={revision} onUpdate={refresh} />
          : <div className="messages-empty">选择要查看的会话</div>}
      </div>
    </section>
  )
}

function PrivateThread({ userId, peerId, conversation, revision, onUpdate }: {
  userId: string
  peerId: string
  conversation?: PrivateConversation
  revision: number
  onUpdate: () => void
}) {
  const [conversationId, setConversationId] = useState(conversation?.id ?? '')
  const [peerName, setPeerName] = useState(conversation?.peer.nickname ?? '')
  const [messages, setMessages] = useState<PrivateMessage[]>([])
  const [cursor, setCursor] = useState('')
  const [loadedHistory, setLoadedHistory] = useState(false)
  const [content, setContent] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const readThrough = useRef('0')
  const history = useRef<HTMLDivElement>(null)
  const pending = useRef<{ content: string; id: string } | null>(null)
  const id = conversation?.id ?? conversationId

  useEffect(() => {
    if (peerName) return
    let active = true
    userApi.getPublicUser(peerId).then((peer) => { if (active) setPeerName(peer.nickname) })
      .catch((err: Error) => { if (active) setError(err.message) })
    return () => { active = false }
  }, [peerId, peerName])

  useEffect(() => {
    if (!id) return
    let active = true
    privateApi.history(id).then(({ items, next_cursor }) => {
      if (!active) return
      setMessages((current) => mergeMessages(items, current))
      if (!loadedHistory) setCursor(next_cursor)
    }).catch((err: Error) => { if (active) setError(err.message) })
    return () => { active = false }
  }, [id, revision, loadedHistory])

  const lastInbound = messages.find((message) => message.sender_id !== userId)
  const lastRead = conversation?.last_read_message_id ?? '0'
  const latest = messages[0]?.id
  useEffect(() => {
    if (history.current) history.current.scrollTop = history.current.scrollHeight
  }, [latest])

  useEffect(() => {
    if (!id || !lastInbound || BigInt(lastInbound.id) <= BigInt(lastRead) ||
        BigInt(lastInbound.id) <= BigInt(readThrough.current)) return
    const through = lastInbound.id
    readThrough.current = through
    privateApi.read(id, through).then(onUpdate).catch((err: Error) => {
      if (readThrough.current === through) readThrough.current = '0'
      setError(err.message)
    })
  }, [id, lastInbound, lastRead, onUpdate])

  const loadEarlier = async () => {
    try {
      const { items, next_cursor } = await privateApi.history(id, cursor)
      setLoadedHistory(true)
      setMessages((current) => mergeMessages(current, items))
      setCursor(next_cursor)
    } catch (err) {
      setError((err as Error).message)
    }
  }

  const send = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const message = content.trim()
    if (!message || busy) return
    setBusy(true)
    setError('')
    if (pending.current?.content !== message) {
      const bytes = crypto.getRandomValues(new Uint8Array(16))
      pending.current = { content: message, id: Array.from(bytes, (value) => value.toString(16).padStart(2, '0')).join('') }
    }
    try {
      const created = await privateApi.send(peerId, message, pending.current.id)
      setConversationId(created.conversation_id)
      setMessages((current) => mergeMessages([created], current))
      setContent('')
      pending.current = null
      onUpdate()
    } catch (err) {
      setError(err instanceof ApiError && err.code === 10003 ? '互相关注后可以发送私信' : (err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="private-thread">
      <h3>{peerName || '私信会话'}</h3>
      <div ref={history} className="private-thread__history">
        {cursor && <button type="button" className="messages-load-more__btn" onClick={() => void loadEarlier()}>查看更早消息</button>}
        {[...messages].reverse().map((item) => (
          <div key={item.id} className={`private-message ${item.sender_id === userId ? 'private-message--own' : ''}`}>
            <p>{item.content}</p>
            <time dateTime={item.created_at}>{new Date(item.created_at).toLocaleString()}</time>
          </div>
        ))}
      </div>
      <form className="private-compose" onSubmit={(event) => void send(event)}>
        {!id && <small>互相关注后可以发送私信</small>}
        {error && <p role="alert" className="messages-load-more__error">{error}</p>}
        <textarea value={content} maxLength={1000} rows={2} aria-label="私信内容"
          placeholder="输入私信" disabled={busy} onChange={(event) => setContent(event.target.value)} />
        <button className="private-compose__send" disabled={busy || !content.trim()}>发送</button>
      </form>
    </div>
  )
}

function mergeMessages(first: PrivateMessage[], second: PrivateMessage[]) {
  const byId = new Map([...second, ...first].map((item) => [item.id, item]))
  return [...byId.values()].sort((a, b) => BigInt(a.id) > BigInt(b.id) ? -1 : 1)
}
