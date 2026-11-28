package social

import (
	"context"
	"time"

	"simple_bilibili/backend/internal/modules/user"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/errcode"
)

func (s *Service) Follow(ctx context.Context, viewer, target int64, wanted bool) (followResult, error) {
	if viewer == target && wanted {
		return followResult{}, errcode.CannotFollowSelf
	}
	other, err := s.users.SocialAccount(ctx, target)
	if err != nil {
		return followResult{}, err
	}
	if other.Status != 1 {
		return followResult{}, errcode.UserNotFound
	}
	err = s.store.inTransaction(ctx, func(ctx context.Context) error {
		// 只有数据库确认关注关系发生变更时，计数和通知才随之写入。
		id := s.ids.Next()
		var delta int
		var err error
		if wanted {
			delta, err = s.store.insertFollow(ctx, id, viewer, target, time.Now().UTC().Truncate(time.Second))
		} else {
			delta, err = s.store.deleteFollow(ctx, viewer, target)
			delta = -delta
		}
		if err != nil {
			return err
		}
		if delta != 0 {
			if err := s.users.ChangeFollowCounts(ctx, viewer, target, delta); err != nil {
				return err
			}
		}
		if delta == 1 {
			event := mq.NotificationEvent{ID: s.ids.Next(), ReceiverID: target, SenderID: viewer, NotifyType: 3,
				Content: "关注了你", CreatedAt: time.Now().UTC()}
			if err := s.outbox.Enqueue(ctx, event.ID, mq.NotificationTopic, event); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return followResult{}, err
	}
	s.notify()
	// 提交后读取双方计数，重复操作也返回当前值。
	accounts, err := s.users.SocialAccounts(ctx, []int64{viewer, target})
	if err != nil {
		return followResult{}, err
	}
	states, err := s.followStates(ctx, viewer, []int64{target})
	if err != nil {
		return followResult{}, err
	}
	state := states[target]
	return followResult{state.Following, state.Mutual, accounts[target].Followers, accounts[viewer].Following}, nil
}

func (s *Service) FollowStatus(ctx context.Context, viewer, target int64) (FollowState, error) {
	if _, err := s.users.SocialAccount(ctx, target); err != nil {
		return FollowState{}, err
	}
	states, err := s.followStates(ctx, viewer, []int64{target})
	return states[target], err
}

func (s *Service) FollowList(ctx context.Context, viewer, target int64, followers bool, p cursorPage) (pageResult[followItem], error) {
	if _, err := s.users.SocialAccount(ctx, target); err != nil {
		return pageResult[followItem]{}, err
	}
	rows, total, err := s.store.listFollows(ctx, target, followers, p)
	if err != nil {
		return pageResult[followItem]{}, err
	}
	more := p.more(len(rows))
	rows = rows[:min(len(rows), p.Size)]
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.Followee
		if followers {
			ids[i] = row.Follower
		}
	}
	profiles, err := s.users.PublicProfilesByIDs(ctx, ids)
	if err != nil {
		return pageResult[followItem]{}, err
	}
	states, err := s.followStates(ctx, viewer, ids)
	if err != nil {
		return pageResult[followItem]{}, err
	}
	items := make([]followItem, 0, len(rows))
	for i, row := range rows {
		if profile, ok := profiles[ids[i]]; ok {
			items = append(items, followItem{User: profile, FollowState: states[ids[i]], FollowedAt: row.CreatedAt})
		}
	}
	result := pageResult[followItem]{Items: items, Total: &total, PageSize: p.Size, HasMore: more}
	if more {
		result.NextCursor = nextCursor(p, rows[len(rows)-1].position, true)
	}
	return result, nil
}

func (s *Service) followStates(ctx context.Context, viewer int64, ids []int64) (map[int64]FollowState, error) {
	result := make(map[int64]FollowState, len(ids))
	if viewer == 0 || len(ids) == 0 {
		return result, nil
	}
	rows, err := s.store.followRelations(ctx, viewer, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		id := row.Followee
		if viewer == row.Followee {
			id = row.Follower
		}
		state := result[id]
		state.Following = state.Following || viewer == row.Follower
		state.FollowedBy = state.FollowedBy || viewer == row.Followee
		state.Mutual = state.Following && state.FollowedBy
		result[id] = state
	}
	return result, nil
}

func (s *Service) activeAccounts(ctx context.Context, ids []int64) (map[int64]user.SocialAccount, error) {
	accounts, err := s.users.SocialAccounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	for id, row := range accounts {
		if row.Status != 1 {
			delete(accounts, id)
		}
	}
	return accounts, nil
}
