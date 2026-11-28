package social

import (
	"context"

	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/tx"
)

const notificationColumns = "id, sender_id, notify_type, target_type, target_id, content, is_read, created_at"

func (s *Store) insertNotification(ctx context.Context, event mq.NotificationEvent) (bool, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx, `INSERT IGNORE INTO notification
  (id,receiver_id,sender_id,notify_type,target_type,target_id,content,created_at) VALUES (?,?,?,?,?,?,?,?)`,
		event.ID, event.ReceiverID, event.SenderID, event.NotifyType, event.TargetType, event.TargetID, event.Content, event.CreatedAt)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *Store) markNotificationsRead(ctx context.Context, receiver int64, id *int64, kind *uint8) error {
	where := " WHERE receiver_id = ? AND is_read = 0"
	args := []any{receiver}
	if id != nil {
		where += " AND id = ?"
		args = append(args, *id)
	}
	if kind != nil {
		where += " AND notify_type = ?"
		args = append(args, *kind)
	}
	return s.exec(ctx, "UPDATE notification SET is_read = 1"+where, args...)
}

type unreadRow struct {
	Kind  uint8 `db:"notify_type"`
	Count int64 `db:"n"`
}

func (s *Store) unread(ctx context.Context, userID int64) ([]unreadRow, error) {
	var rows []unreadRow
	err := s.db.SelectContext(ctx, &rows, "SELECT notify_type, COUNT(*) AS n FROM notification FORCE INDEX (idx_notification_receiver_unread) WHERE receiver_id = ? AND is_read = 0 GROUP BY notify_type", userID)
	return rows, err
}

func (s *Store) notifications(ctx context.Context, receiver int64, kind uint8, p cursorPage) ([]notificationRow, int64, error) {
	where := " WHERE receiver_id = ?"
	args := []any{receiver}
	index := "idx_notification_receiver_time"
	if kind != 0 {
		where += " AND notify_type = ?"
		args = append(args, kind)
		index = "idx_notification_receiver_type_time"
	}
	var total int64
	if err := s.db.GetContext(ctx, &total, "SELECT COUNT(*) FROM notification"+where, args...); err != nil {
		return nil, 0, err
	}
	where, args = seek(where, "created_at", "id", args, p.After)
	var rows []notificationRow
	err := s.db.SelectContext(ctx, &rows, "SELECT "+notificationColumns+" FROM notification FORCE INDEX ("+index+")"+
		where+" ORDER BY created_at DESC, id DESC LIMIT ?", append(args, p.Size+1)...)
	return rows, total, err
}
