package social

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"simple_bilibili/backend/internal/modules/user"
	"simple_bilibili/backend/internal/pkg/errcode"
)

type PrivateMessage struct {
	ID             int64     `json:"id,string"`
	ConversationID int64     `db:"conversation_id" json:"conversation_id,string"`
	SenderID       int64     `db:"sender_id" json:"sender_id,string"`
	Content        string    `json:"content"`
	CreatedAt      time.Time `db:"created_at" json:"created_at"`
}

type privateSend struct {
	RecipientID int64  `json:"recipient_id,string"`
	ClientID    string `json:"client_message_id"`
	Content     string `json:"content"`
}

type privateConversationItem struct {
	ID                int64              `json:"id,string"`
	Peer              user.PublicSummary `json:"peer"`
	LastMessage       PrivateMessage     `json:"last_message"`
	LastReadMessageID int64              `json:"last_read_message_id,string"`
	UnreadCount       int64              `json:"unread_count"`
}

type privatePage[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor"`
}

type privateRead struct {
	ConversationID    int64 `json:"conversation_id,string"`
	LastReadMessageID int64 `json:"last_read_message_id,string"`
}

func (row privateConversation) participant(userID int64) (peer, readID int64, ok bool) {
	switch userID {
	case row.LowerUserID:
		return row.UpperUserID, row.LowerReadID, true
	case row.UpperUserID:
		return row.LowerUserID, row.UpperReadID, true
	default:
		return 0, 0, false
	}
}

func (s *Service) sendPrivate(ctx context.Context, sender int64, input privateSend) (PrivateMessage, error) {
	if sender == input.RecipientID {
		return PrivateMessage{}, errcode.InvalidParams
	}
	relation, err := s.FollowStatus(ctx, sender, input.RecipientID)
	if err != nil {
		return PrivateMessage{}, err
	}
	if !relation.Mutual {
		return PrivateMessage{}, errcode.Forbidden
	}
	var message PrivateMessage
	var inserted bool
	err = s.store.inTransaction(ctx, func(ctx context.Context) error {
		conversation, err := s.store.openPrivateConversation(ctx, s.ids.Next(),
			min(sender, input.RecipientID), max(sender, input.RecipientID), time.Now().UTC().Truncate(time.Millisecond))
		if err != nil {
			return err
		}
		message = PrivateMessage{ID: s.ids.Next(), ConversationID: conversation.ID, SenderID: sender,
			Content: input.Content, CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
		inserted, err = s.store.insertPrivateMessage(ctx, message, input.ClientID)
		if err != nil {
			return err
		}
		if !inserted {
			message, err = s.store.privateMessageByClientID(ctx, conversation.ID, sender, input.ClientID)
			return err
		}
		return s.store.setPrivateLastMessage(ctx, message)
	})
	if err != nil {
		return PrivateMessage{}, err
	}
	if inserted {
		// 在线推送在提交后进行，重试时沿用原消息记录。
		s.pushPrivate(ctx, input.RecipientID, "message_created", message)
		s.pushPrivate(ctx, sender, "message_created", message)
	}
	return message, nil
}

func (s *Service) privateConversations(ctx context.Context, userID, cursor int64, size int) (privatePage[privateConversationItem], error) {
	rows, err := s.store.privateConversations(ctx, userID, cursor, size+1)
	if err != nil {
		return privatePage[privateConversationItem]{}, err
	}
	page := privatePage[privateConversationItem]{Items: []privateConversationItem{}}
	if len(rows) > size {
		rows = rows[:size]
		page.NextCursor = strconv.FormatInt(rows[size-1].LastMessageID, 10)
	}
	peerIDs := make([]int64, 0, len(rows))
	messageIDs := make([]int64, 0, len(rows))
	positions := make([]privateReadPosition, 0, len(rows))
	for _, row := range rows {
		peer, readID, _ := row.participant(userID)
		peerIDs = append(peerIDs, peer)
		messageIDs = append(messageIDs, row.LastMessageID)
		positions = append(positions, privateReadPosition{row.ID, readID})
	}
	// 分别查询对方资料、最后一条消息及未读条数，再按会话组装。
	people, err := s.summaries(ctx, peerIDs)
	if err != nil {
		return privatePage[privateConversationItem]{}, err
	}
	messages, err := s.store.privateMessagesByIDs(ctx, messageIDs)
	if err != nil {
		return privatePage[privateConversationItem]{}, err
	}
	byID := make(map[int64]PrivateMessage, len(messages))
	for _, row := range messages {
		byID[row.ID] = row
	}
	unread, err := s.store.privateUnreadCounts(ctx, userID, positions)
	if err != nil {
		return privatePage[privateConversationItem]{}, err
	}
	for i, row := range rows {
		page.Items = append(page.Items, privateConversationItem{
			ID: row.ID, Peer: people[peerIDs[i]], LastMessage: byID[row.LastMessageID],
			LastReadMessageID: positions[i].messageID, UnreadCount: unread[row.ID],
		})
	}
	return page, nil
}

func (s *Service) privateConversationForUser(ctx context.Context, userID, id int64) (privateConversation, error) {
	row, err := s.store.privateConversation(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return row, errcode.NotFound
	}
	if err != nil {
		return row, err
	}
	if _, _, ok := row.participant(userID); !ok {
		return row, errcode.Forbidden
	}
	return row, nil
}

func (s *Service) privateHistory(ctx context.Context, userID, id, cursor int64, size int) (privatePage[PrivateMessage], error) {
	if _, err := s.privateConversationForUser(ctx, userID, id); err != nil {
		return privatePage[PrivateMessage]{}, err
	}
	rows, err := s.store.privateMessages(ctx, id, cursor, size+1)
	if err != nil {
		return privatePage[PrivateMessage]{}, err
	}
	page := privatePage[PrivateMessage]{Items: append([]PrivateMessage{}, rows[:min(size, len(rows))]...)}
	if len(rows) > size {
		page.NextCursor = strconv.FormatInt(rows[size-1].ID, 10)
	}
	return page, nil
}

func (s *Service) readPrivate(ctx context.Context, userID, id, messageID int64) (privateRead, error) {
	conversation, err := s.privateConversationForUser(ctx, userID, id)
	if err != nil {
		return privateRead{}, err
	}
	exists, err := s.store.containsPrivateMessage(ctx, id, messageID)
	if err != nil {
		return privateRead{}, err
	}
	if !exists {
		return privateRead{}, errcode.InvalidParams
	}
	if err := s.store.advancePrivateRead(ctx, id, messageID, userID == conversation.LowerUserID); err != nil {
		return privateRead{}, err
	}
	conversation, err = s.store.privateConversation(ctx, id)
	if err != nil {
		return privateRead{}, err
	}
	_, lastRead, _ := conversation.participant(userID)
	result := privateRead{ConversationID: id, LastReadMessageID: lastRead}
	s.pushPrivate(ctx, userID, "conversation_read", result)
	return result, nil
}

func (s *Service) pushPrivate(ctx context.Context, userID int64, kind string, data any) {
	if err := s.hub.SendUser(userID, kind, data); err != nil {
		s.logger.WarnContext(ctx, "推送私信状态", "user_id", userID, "error", err)
	}
}
