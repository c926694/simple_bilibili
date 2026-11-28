package comment

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"simple_bilibili/backend/internal/infra/outbox"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/modules/user"
	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/snowflake"
)

type Service struct {
	users     *user.Service
	videos    *video.Service
	store     *Store
	publisher *rocketmq.Producer
	outbox    *outbox.Store
	ids       *snowflake.Generator
	logger    *slog.Logger
	wake      chan struct{}
}

func NewService(users *user.Service, videos *video.Service, store *Store, publisher *rocketmq.Producer, ids *snowflake.Generator, logger *slog.Logger, socialOutbox *outbox.Store) *Service {
	return &Service{users: users, videos: videos, store: store, publisher: publisher, ids: ids, logger: logger, wake: make(chan struct{}, 1), outbox: socialOutbox}
}

func (s *Service) List(ctx context.Context, bvid string, viewer int64, hot bool, p pagination) (rootList, error) {
	video, err := s.videos.PublishedVideo(ctx, bvid)
	if err != nil {
		return rootList{}, err
	}
	roots, err := s.store.roots(ctx, video.ID, hot, p)
	if err != nil {
		return rootList{}, err
	}
	total, all, err := s.store.totals(ctx, video.ID)
	if err != nil {
		return rootList{}, err
	}
	ids := make([]int64, 0, len(roots))
	for _, root := range roots {
		ids = append(ids, root.ID)
	}
	previews, err := s.store.previews(ctx, ids)
	if err != nil {
		return rootList{}, err
	}
	// 根评论与预览共用作者资料和表态查询。
	group, err := s.assemble(ctx, append(roots, previews...), video.AuthorID, viewer)
	if err != nil {
		return rootList{}, err
	}
	byRoot := make(map[int64][]Item, len(roots))
	for _, reply := range previews {
		byRoot[reply.RootID] = append(byRoot[reply.RootID], group[reply.ID])
	}
	items := make([]Item, 0, len(roots))
	for _, root := range roots {
		item := group[root.ID]
		preview := byRoot[root.ID]
		if preview == nil {
			preview = []Item{}
		}
		item.RepliesPreview = &preview
		items = append(items, item)
	}
	return rootList{replyList: replyList{Items: items, Total: total, pagination: p}, TotalAll: all}, nil
}

func (s *Service) Replies(ctx context.Context, id, viewer int64, p pagination) (replyList, error) {
	root, err := s.store.active(ctx, id, false)
	if err != nil {
		return replyList{}, err
	}
	if root.RootID != 0 {
		return replyList{}, errcode.CommentNotFound
	}
	video, err := s.videos.CommentVideoByID(ctx, root.VideoID, false)
	if err != nil {
		return replyList{}, err
	}
	if !video.Published {
		return replyList{}, errcode.VideoNotFound
	}
	rows, total, err := s.store.replies(ctx, root.ID, p)
	if err != nil {
		return replyList{}, err
	}
	// 按查询顺序组装当前页子回复。
	group, err := s.assemble(ctx, rows, video.AuthorID, viewer)
	if err != nil {
		return replyList{}, err
	}
	items := make([]Item, 0, len(rows))
	for _, row := range rows {
		items = append(items, group[row.ID])
	}
	return replyList{Items: items, Total: total, pagination: p}, nil
}

func (s *Service) assemble(ctx context.Context, rows []row, up, viewer int64) (map[int64]Item, error) {
	ids := make([]int64, 0, len(rows))
	profiles := make([]int64, 0, len(rows))
	seen := make(map[int64]bool)
	for _, row := range rows {
		ids = append(ids, row.ID)
		for _, id := range []int64{row.UserID, row.ReplyToUserID} {
			if id != 0 && !seen[id] {
				seen[id] = true
				profiles = append(profiles, id)
			}
		}
	}
	users, err := s.users.PublicSummariesByIDs(ctx, profiles)
	if err != nil {
		return nil, err
	}
	reactions, err := s.store.reactions(ctx, viewer, ids)
	if err != nil {
		return nil, err
	}
	result := make(map[int64]Item, len(rows))
	for _, row := range rows {
		creator, ok := users[row.UserID]
		if !ok {
			return nil, fmt.Errorf("评论作者 %d 不存在", row.UserID)
		}
		item := Item{ID: row.ID, VideoID: row.VideoID, RootID: row.RootID, ParentID: row.ParentID, Content: row.Content,
			LikeCount: row.LikeCount, ReplyCount: row.ReplyCount, IsPinned: row.IsPinned, IsUPLiked: row.IsUPLiked,
			MyReaction: reactions[row.ID], CreatedAt: row.CreatedAt,
			Author: author{creator.ID, creator.Nickname, creator.AvatarURL, creator.ID == up}}
		if row.ReplyToUserID != 0 {
			recipient, ok := users[row.ReplyToUserID]
			if !ok {
				return nil, fmt.Errorf("评论被回复用户 %d 不存在", row.ReplyToUserID)
			}
			item.ReplyToUser = &replyUser{recipient.ID, recipient.Nickname}
		}
		result[row.ID] = item
	}
	return result, nil
}

func (s *Service) Create(ctx context.Context, bvid string, userID, parentID int64, content string) (Item, error) {
	var item Item
	err := s.store.inTransaction(ctx, func(ctx context.Context) error {
		video, err := s.videos.PublishedVideo(ctx, bvid)
		if err != nil {
			return err
		}
		newRow := row{ID: s.ids.Next(), VideoID: video.ID, UserID: userID, Content: content, CreatedAt: time.Now().UTC().Truncate(time.Second)}
		receiver := video.AuthorID
		if parentID != 0 {
			// 回复子评论时归入同一条根评论。
			parent, err := s.resolveParent(ctx, video.ID, parentID)
			if err != nil {
				return err
			}
			newRow.ParentID = parent.ID
			newRow.RootID = parent.ID
			receiver = parent.UserID
			if parent.RootID != 0 {
				newRow.RootID = parent.RootID
				newRow.ReplyToUserID = parent.UserID
			}
		}
		if err := s.store.insert(ctx, newRow); err != nil {
			return err
		}
		if newRow.RootID != 0 {
			// 条件更新确认根评论仍可回复，否则撤销此次写入。
			if err := s.store.countNewReply(ctx, newRow.RootID); err != nil {
				return err
			}
		}
		if err := s.store.saveDelta(ctx, s.ids.Next(), video.ID, 1); err != nil {
			return err
		}
		// 子回复通知直接被回复的用户，包含评论节选。
		excerpt := []rune(content)
		if err := s.enqueueNotification(ctx, newRow, userID, receiver, 1, string(excerpt[:min(len(excerpt), 120)])); err != nil {
			return err
		}
		// 组装成功后才提交评论和待投递统计。
		group, err := s.assemble(ctx, []row{newRow}, video.AuthorID, userID)
		if err != nil {
			return err
		}
		item = group[newRow.ID]
		return nil
	})
	if err == nil {
		s.notify()
	}
	return item, err
}

func (s *Service) resolveParent(ctx context.Context, videoID, parentID int64) (row, error) {
	target, err := s.store.active(ctx, parentID, false)
	if err != nil {
		return row{}, err
	}
	if target.VideoID != videoID {
		return row{}, errcode.CommentNotFound
	}
	if target.RootID != 0 {
		root, err := s.store.active(ctx, target.RootID, false)
		if err != nil {
			return row{}, err
		}
		if root.VideoID != target.VideoID || root.RootID != 0 {
			return row{}, errcode.CommentNotFound
		}
	}
	return target, nil
}

func (s *Service) Delete(ctx context.Context, id, userID int64) (int64, error) {
	var count int64
	err := s.store.inTransaction(ctx, func(ctx context.Context) error {
		target, err := s.store.active(ctx, id, false)
		if err != nil {
			return err
		}
		video, err := s.videos.CommentVideoByID(ctx, target.VideoID, false)
		if err != nil {
			return err
		}
		if target.UserID != userID && video.AuthorID != userID {
			return errcode.Forbidden
		}
		if target.RootID != 0 {
			if err := s.store.decrementReplies(ctx, target.RootID); err != nil {
				return err
			}
		}
		// 仅仍有效的评论计入删除统计。
		deleted, err := s.store.deleteComment(ctx, target.ID)
		if err != nil {
			return err
		}
		if !deleted {
			return errcode.CommentNotFound
		}
		count = 1
		if target.RootID == 0 {
			replies, err := s.store.deleteReplies(ctx, target.ID)
			count += replies
			if err != nil {
				return err
			}
		}
		return s.store.saveDelta(ctx, s.ids.Next(), target.VideoID, -count)
	})
	if err == nil {
		s.notify()
	}
	return count, err
}

func (s *Service) React(ctx context.Context, id, userID int64, kind uint8) (reactionResponse, error) {
	var result reactionResponse
	err := s.store.inTransaction(ctx, func(ctx context.Context) error {
		// 先锁目标评论，串行计算赞踩状态与点赞计数。
		target, err := s.store.active(ctx, id, true)
		if err != nil {
			return err
		}
		video, err := s.videos.CommentVideoByID(ctx, target.VideoID, false)
		if err != nil {
			return err
		}
		if !video.Published {
			return errcode.VideoNotFound
		}
		previous, err := s.store.reaction(ctx, userID, id)
		if err != nil {
			return err
		}
		result = reactionResponse{MyReaction: kind, LikeCount: target.LikeCount, IsUPLiked: target.IsUPLiked}
		if previous == kind {
			return nil
		}
		if previous == 1 {
			result.LikeCount = max(0, result.LikeCount-1)
		}
		if kind == 1 {
			result.LikeCount++
		}
		if userID == video.AuthorID {
			result.IsUPLiked = kind == 1
		}
		reactionID := s.ids.Next()
		if kind == 0 {
			err = s.store.deleteReaction(ctx, userID, id)
		} else {
			err = s.store.upsertReaction(ctx, reactionID, userID, id, kind)
		}
		if err != nil {
			return err
		}
		if err := s.store.setLikeState(ctx, id, result.LikeCount, result.IsUPLiked); err != nil {
			return err
		}
		if kind == 1 {
			// 只有添加点赞的操作产生通知。
			return s.enqueueNotification(ctx, target, userID, target.UserID, 2, "赞了你的评论")
		}
		return nil
	})
	return result, err
}

func (s *Service) enqueueNotification(ctx context.Context, target row, sender, receiver int64, kind uint8, content string) error {
	if sender == receiver {
		return nil
	}
	event := mq.NotificationEvent{
		ID: s.ids.Next(), ReceiverID: receiver, SenderID: sender,
		NotifyType: kind, TargetType: 2, TargetID: &target.ID, Content: content, CreatedAt: time.Now().UTC(),
	}
	return s.outbox.Enqueue(ctx, event.ID, mq.NotificationTopic, event)
}

func (s *Service) Pin(ctx context.Context, id, userID int64, wanted bool) error {
	return s.store.inTransaction(ctx, func(ctx context.Context) error {
		target, err := s.store.active(ctx, id, false)
		if err != nil {
			return err
		}
		// 同一视频的置顶请求共用视频行锁。
		video, err := s.videos.CommentVideoByID(ctx, target.VideoID, true)
		if err != nil {
			return err
		}
		if video.AuthorID != userID {
			return errcode.Forbidden
		}
		target, err = s.store.active(ctx, id, true)
		if err != nil {
			return err
		}
		if target.RootID != 0 {
			return errcode.InvalidParams
		}
		if wanted {
			if err := s.store.clearOtherPins(ctx, video.ID, id); err != nil {
				return err
			}
		}
		return s.store.setPinned(ctx, id, wanted)
	})
}
