package social

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/modules/user"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/tx"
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
	err = tx.WithTx(ctx, s.store.db, func(ctx context.Context) error {
		// 只有数据库确认关注关系发生变更时，计数和通知才随之写入。
		delta, err := s.store.changeFollow(ctx, s.ids.Next(), viewer, target, wanted)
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
			if err := mq.EnqueueNotification(ctx, tx.Executor(ctx, s.store.db), event); err != nil {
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
	states, err := s.store.followStates(ctx, viewer, []int64{target})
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
	states, err := s.store.followStates(ctx, viewer, []int64{target})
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
	states, err := s.store.followStates(ctx, viewer, ids)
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

func (s *Store) changeFollow(ctx context.Context, id, viewer, target int64, wanted bool) (int, error) {
	conn := tx.Executor(ctx, s.db)
	if wanted {
		result, err := conn.ExecContext(ctx, "INSERT IGNORE INTO user_follow (id,follower_id,followee_id,created_at) VALUES (?,?,?,?)",
			id, viewer, target, time.Now().UTC().Truncate(time.Second))
		if err != nil {
			return 0, err
		}
		n, err := result.RowsAffected()
		return int(n), err
	}
	result, err := conn.ExecContext(ctx, "DELETE FROM user_follow WHERE follower_id = ? AND followee_id = ?", viewer, target)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	return -int(n), err
}

func (s *Store) followStates(ctx context.Context, viewer int64, ids []int64) (map[int64]FollowState, error) {
	result := make(map[int64]FollowState, len(ids))
	if viewer == 0 || len(ids) == 0 {
		return result, nil
	}
	query, args, err := sqlx.In("SELECT follower_id, followee_id FROM user_follow WHERE (follower_id = ? AND followee_id IN (?)) OR (followee_id = ? AND follower_id IN (?))",
		viewer, ids, viewer, ids)
	if err != nil {
		return nil, err
	}
	var rows []followRow
	if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, s.db.Rebind(query), args...); err != nil {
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

func (s *Store) listFollows(ctx context.Context, target int64, followers bool, p cursorPage) ([]followRow, int64, error) {
	column, index := "follower_id", "idx_user_follow_following"
	if followers {
		column, index = "followee_id", "idx_user_follow_followers"
	}
	var total int64
	if err := s.db.GetContext(ctx, &total, "SELECT COUNT(*) FROM user_follow WHERE "+column+" = ?", target); err != nil {
		return nil, 0, err
	}
	where, args := seek(" WHERE "+column+" = ?", "created_at", "id", []any{target}, p.After)
	var rows []followRow
	err := s.db.SelectContext(ctx, &rows, "SELECT id, follower_id, followee_id, created_at FROM user_follow FORCE INDEX ("+index+")"+
		where+" ORDER BY created_at DESC, id DESC LIMIT ?", append(args, p.Size+1)...)
	return rows, total, err
}

func (s *Store) followingIDs(ctx context.Context, viewer int64) ([]int64, error) {
	var ids []int64
	err := s.db.SelectContext(ctx, &ids, "SELECT followee_id FROM user_follow WHERE follower_id = ?", viewer)
	return ids, err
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
