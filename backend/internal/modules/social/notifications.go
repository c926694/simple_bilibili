package social

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/mq"
)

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

func (s *Service) SaveNotification(ctx context.Context, event mq.NotificationEvent) error {
	if event.ReceiverID == event.SenderID {
		return nil
	}
	inserted, err := s.store.insertNotification(ctx, event)
	if err != nil || !inserted {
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
	if err := s.store.markNotificationsRead(ctx, receiver, input.ID, input.Kind); err != nil {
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
