package social

import (
	"context"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/tx"
)

type privateConversation struct {
	ID            int64
	LowerUserID   int64 `db:"lower_user_id"`
	UpperUserID   int64 `db:"upper_user_id"`
	LowerReadID   int64 `db:"lower_read_id"`
	UpperReadID   int64 `db:"upper_read_id"`
	LastMessageID int64 `db:"last_message_id"`
}

const privateConversationColumns = "id,lower_user_id,upper_user_id,lower_read_id,upper_read_id,last_message_id"
const privateMessageColumns = "id,conversation_id,sender_id,content,created_at"

func (s *Store) openPrivateConversation(ctx context.Context, id, lower, upper int64, now time.Time) (privateConversation, error) {
	conn := tx.Executor(ctx, s.db)
	// 会话行的写入顺序使同一会话的消息按提交顺序生成 ID。
	_, err := conn.ExecContext(ctx, `INSERT INTO private_conversation (id,lower_user_id,upper_user_id,updated_at)
		VALUES (?,?,?,?) ON DUPLICATE KEY UPDATE id = id`, id, lower, upper, now)
	if err != nil {
		return privateConversation{}, err
	}
	var row privateConversation
	err = sqlx.GetContext(ctx, conn, &row, "SELECT "+privateConversationColumns+
		" FROM private_conversation WHERE lower_user_id = ? AND upper_user_id = ?", lower, upper)
	return row, err
}

func (s *Store) privateConversation(ctx context.Context, id int64) (privateConversation, error) {
	var row privateConversation
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &row, "SELECT "+privateConversationColumns+" FROM private_conversation WHERE id = ?", id)
	return row, err
}

func (s *Store) insertPrivateMessage(ctx context.Context, row PrivateMessage, clientID string) (bool, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx, `INSERT IGNORE INTO private_message
		(id,conversation_id,sender_id,client_message_id,content,created_at) VALUES (?,?,?,?,?,?)`,
		row.ID, row.ConversationID, row.SenderID, clientID, row.Content, row.CreatedAt)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) privateMessageByClientID(ctx context.Context, conversationID, senderID int64, clientID string) (PrivateMessage, error) {
	var row PrivateMessage
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &row, "SELECT "+privateMessageColumns+
		" FROM private_message WHERE conversation_id = ? AND sender_id = ? AND client_message_id = ?", conversationID, senderID, clientID)
	return row, err
}

func (s *Store) setPrivateLastMessage(ctx context.Context, row PrivateMessage) error {
	return s.exec(ctx, "UPDATE private_conversation SET last_message_id = ?, updated_at = ? WHERE id = ?",
		row.ID, row.CreatedAt, row.ConversationID)
}

func (s *Store) privateConversations(ctx context.Context, userID, cursor int64, limit int) ([]privateConversation, error) {
	query := "SELECT " + privateConversationColumns +
		" FROM private_conversation WHERE (lower_user_id = ? OR upper_user_id = ?) AND last_message_id > 0"
	args := []any{userID, userID}
	if cursor != 0 {
		query += " AND last_message_id < ?"
		args = append(args, cursor)
	}
	var rows []privateConversation
	err := s.db.SelectContext(ctx, &rows, query+" ORDER BY last_message_id DESC LIMIT ?", append(args, limit)...)
	return rows, err
}

func (s *Store) privateMessagesByIDs(ctx context.Context, ids []int64) ([]PrivateMessage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In("SELECT "+privateMessageColumns+" FROM private_message WHERE id IN (?)", ids)
	if err != nil {
		return nil, err
	}
	var rows []PrivateMessage
	err = s.db.SelectContext(ctx, &rows, s.db.Rebind(query), args...)
	return rows, err
}

type privateReadPosition struct {
	conversationID int64
	messageID      int64
}

func (s *Store) privateUnreadCounts(ctx context.Context, userID int64, positions []privateReadPosition) (map[int64]int64, error) {
	counts := make(map[int64]int64, len(positions))
	if len(positions) == 0 {
		return counts, nil
	}
	args := []any{userID}
	conditions := make([]string, 0, len(positions))
	for _, p := range positions {
		conditions = append(conditions, "(conversation_id = ? AND id > ?)")
		args = append(args, p.conversationID, p.messageID)
	}
	var rows []struct {
		ConversationID int64 `db:"conversation_id"`
		Count          int64
	}
	err := s.db.SelectContext(ctx, &rows, "SELECT conversation_id, COUNT(*) AS count FROM private_message"+
		" WHERE sender_id <> ? AND ("+strings.Join(conditions, " OR ")+") GROUP BY conversation_id", args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		counts[row.ConversationID] = row.Count
	}
	return counts, nil
}

func (s *Store) privateMessages(ctx context.Context, conversationID, cursor int64, limit int) ([]PrivateMessage, error) {
	query := "SELECT " + privateMessageColumns + " FROM private_message WHERE conversation_id = ?"
	args := []any{conversationID}
	if cursor != 0 {
		query += " AND id < ?"
		args = append(args, cursor)
	}
	var rows []PrivateMessage
	err := s.db.SelectContext(ctx, &rows, query+" ORDER BY id DESC LIMIT ?", append(args, limit)...)
	return rows, err
}

func (s *Store) containsPrivateMessage(ctx context.Context, conversationID, messageID int64) (bool, error) {
	var exists bool
	err := s.db.GetContext(ctx, &exists, "SELECT EXISTS(SELECT 1 FROM private_message WHERE conversation_id = ? AND id = ?)", conversationID, messageID)
	return exists, err
}

func (s *Store) advancePrivateRead(ctx context.Context, conversationID, messageID int64, lower bool) error {
	column := "upper_read_id"
	if lower {
		column = "lower_read_id"
	}
	return s.exec(ctx, "UPDATE private_conversation SET "+column+" = GREATEST("+column+", ?) WHERE id = ?", messageID, conversationID)
}
