package social

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/tx"
)

const notificationColumns = "id, sender_id, notify_type, target_type, target_id, content, is_read, created_at"

const unreadTTL = 300 * time.Second

func unreadKey(userID int64) string {
	return fmt.Sprintf("social:unread:{%d}", userID)
}

func (s *Service) Unread(ctx context.Context, userID int64) (unreadCount, error) {
	key := unreadKey(userID)
	cache := s.store.redis
	values, err := cache.HMGet(ctx, key, "1", "2", "3", "4").Result()
	if err != nil {
		return unreadCount{}, err
	}
	var counts [4]int64
	complete := true
	for i, value := range values {
		field, ok := value.(string)
		if !ok {
			complete = false
			break
		}
		n, err := strconv.ParseInt(field, 10, 64)
		if err != nil {
			return unreadCount{}, err
		}
		counts[i] = n
	}
	if !complete {
		counts = [4]int64{}
		rows, err := s.store.unread(ctx, userID)
		if err != nil {
			return unreadCount{}, err
		}
		for _, row := range rows {
			if row.Kind >= 1 && row.Kind <= 4 {
				counts[row.Kind-1] = row.Count
			}
		}
		if _, err := cache.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.HSet(ctx, key, "1", counts[0], "2", counts[1], "3", counts[2], "4", counts[3])
			pipe.Expire(ctx, key, unreadTTL)
			return nil
		}); err != nil {
			return unreadCount{}, err
		}
	}
	return unreadCount{counts[0] + counts[1] + counts[2] + counts[3], counts[0], counts[1], counts[2], counts[3]}, nil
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

func (s *Service) SaveNotification(ctx context.Context, event mq.NotificationEvent) error {
	if event.ReceiverID == event.SenderID {
		return nil
	}
	result, err := tx.Executor(ctx, s.store.db).ExecContext(ctx, `INSERT IGNORE INTO notification
  (id,receiver_id,sender_id,notify_type,target_type,target_id,content,created_at) VALUES (?,?,?,?,?,?,?,?)`,
		event.ID, event.ReceiverID, event.SenderID, event.NotifyType, event.TargetType, event.TargetID, event.Content, event.CreatedAt)
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil || inserted == 0 {
		return err
	}
	// 缓存尚未建立时由查询回填，以数据库统计为准。
	cache := s.store.redis
	key := unreadKey(event.ReceiverID)
	exists, err := cache.Exists(ctx, key).Result()
	if err != nil || exists == 0 {
		return err
	}
	_, err = cache.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.HIncrBy(ctx, key, strconv.Itoa(int(event.NotifyType)), 1)
		pipe.Expire(ctx, key, unreadTTL)
		return nil
	})
	return err
}

type readInput struct {
	ID   *int64 `json:"id,string"`
	Kind *uint8 `json:"notify_type"`
	All  *bool  `json:"all"`
}

func (s *Service) ReadNotifications(ctx context.Context, receiver int64, input readInput) (unreadCount, error) {
	where := " WHERE receiver_id = ? AND is_read = 0"
	args := []any{receiver}
	if input.ID != nil {
		where += " AND id = ?"
		args = append(args, *input.ID)
	}
	if input.Kind != nil {
		where += " AND notify_type = ?"
		args = append(args, *input.Kind)
	}
	if err := s.store.exec(ctx, "UPDATE notification SET is_read = 1"+where, args...); err != nil {
		return unreadCount{}, err
	}
	if err := s.store.redis.Del(ctx, unreadKey(receiver)).Err(); err != nil {
		return unreadCount{}, err
	}
	return s.Unread(ctx, receiver)
}

func (s *Service) NotificationList(ctx context.Context, receiver int64, kind uint8, p cursorPage) (pageResult[NotificationItem], error) {
	rows, total, err := s.store.notifications(ctx, receiver, kind, p)
	if err != nil {
		return pageResult[NotificationItem]{}, err
	}
	more := p.more(len(rows))
	rows = rows[:min(p.Size, len(rows))]
	senders := make([]int64, 0, len(rows))
	videos := make([]int64, 0, len(rows))
	comments := make([]int64, 0, len(rows))
	for _, row := range rows {
		if row.SenderID != 0 {
			senders = append(senders, row.SenderID)
		}
		if row.TargetID != nil {
			if row.TargetKind == 1 {
				videos = append(videos, *row.TargetID)
			}
			if row.TargetKind == 2 {
				comments = append(comments, *row.TargetID)
			}
		}
	}
	people, err := s.summaries(ctx, senders)
	if err != nil {
		return pageResult[NotificationItem]{}, err
	}
	byComment, err := s.comments.VideoIDsByCommentIDs(ctx, comments)
	if err != nil {
		return pageResult[NotificationItem]{}, err
	}
	for _, id := range byComment {
		videos = append(videos, id)
	}
	cards, err := s.videos.NotificationVideosByIDs(ctx, videos)
	if err != nil {
		return pageResult[NotificationItem]{}, err
	}
	result := pageResult[NotificationItem]{Items: make([]NotificationItem, 0, len(rows)), Total: &total, PageSize: p.Size, HasMore: more}
	for _, row := range rows {
		item := NotificationItem{ID: row.ID, Type: row.Kind, TargetType: row.TargetKind, TargetID: row.TargetID,
			Content: row.Content, Read: row.Read, CreatedAt: row.CreatedAt}
		if sender, ok := people[row.SenderID]; ok {
			item.Sender = &sender
		}
		if row.TargetID != nil {
			id := *row.TargetID
			if row.TargetKind == 2 {
				id = byComment[id]
			}
			if card, ok := cards[id]; ok {
				item.Video = &notificationVideo{card.BVID, card.Title, card.CoverURL}
			}
		}
		result.Items = append(result.Items, item)
	}
	if more {
		result.NextCursor = nextCursor(p, rows[len(rows)-1].position, true)
	}
	return result, nil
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
