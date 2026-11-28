package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/password"
	"simple_bilibili/backend/internal/pkg/snowflake"
	"simple_bilibili/backend/internal/pkg/tx"
)

const (
	regularCreators    = 10
	regularFollowers   = 3001
	celebrityFollowers = 6000
	followRequests     = 200
	commentRoots       = 100
	repliesPerRoot     = 3
	seedComments       = commentRoots * (1 + repliesPerRoot)
	videoDurationSec   = 180
	videoCode          = "BVLoadtestHot"
	videoPath          = "/api/v1/videos/" + videoCode
	originalTitle      = "压测稿件"
	editedTitle        = "压测稿件更新标题"
	fixturePassword    = "isolated-loadtest-password"
)

type actor struct {
	id       int64
	username string
	access   string
}

type fixture struct {
	fans       []actor
	creators   []actor
	hot        actor
	big        actor
	barrier    actor
	videoID    int64
	partID     int64
	rootID     int64
	firstReply int64
}

func (a actor) idString() string { return idString(a.id) }
func idString(id int64) string   { return strconv.FormatInt(id, 10) }

func (s *suite) seed(ctx context.Context, apiNode int64) error {
	ids, err := snowflake.New(apiNode ^ 1)
	if err != nil {
		return err
	}
	hash, err := password.Hash(fixturePassword)
	if err != nil {
		return err
	}
	users := make([][]any, 0, celebrityFollowers+regularCreators+3)
	newActor := func(username string, followers, following int) (actor, error) {
		id := ids.Next()
		pair, err := s.tokens.Issue(id)
		if err != nil {
			return actor{}, err
		}
		users = append(users, []any{id, username, username, hash, "/avatars/default.webp", 10, followers, following})
		return actor{id: id, username: username, access: pair.Access.Value}, nil
	}
	for i := range celebrityFollowers {
		following := 1
		if i < regularFollowers {
			following += regularCreators
		}
		if i == celebrityFollowers-1 {
			following++
		}
		user, err := newActor(fmt.Sprintf("load_fan_%04d", i), 0, following)
		if err != nil {
			return err
		}
		s.data.fans = append(s.data.fans, user)
	}
	for i := range regularCreators {
		user, err := newActor(fmt.Sprintf("load_author_%02d", i), regularFollowers, 0)
		if err != nil {
			return err
		}
		s.data.creators = append(s.data.creators, user)
	}
	s.data.hot, err = newActor("load_hot", 0, 0)
	if err != nil {
		return err
	}
	s.data.big, err = newActor("load_celebrity", celebrityFollowers, 0)
	if err != nil {
		return err
	}
	s.data.barrier, err = newActor("load_barrier", 1, 0)
	if err != nil {
		return err
	}

	// 普通作者共用一组粉丝，让同一批读者同时读取收件箱和大账号动态。
	follows := make([][]any, 0, regularCreators*regularFollowers+celebrityFollowers+1)
	for _, creator := range s.data.creators {
		for _, fan := range s.data.fans[:regularFollowers] {
			follows = append(follows, []any{ids.Next(), fan.id, creator.id})
		}
	}
	for _, fan := range s.data.fans {
		follows = append(follows, []any{ids.Next(), fan.id, s.data.big.id})
	}
	follows = append(follows, []any{ids.Next(), s.data.fans[celebrityFollowers-1].id, s.data.barrier.id})

	s.data.videoID, s.data.partID = ids.Next(), ids.Next()
	comments := make([][]any, 0, seedComments)
	for i := range commentRoots {
		rootID := ids.Next()
		if i == 0 {
			s.data.rootID = rootID
		}
		comments = append(comments, []any{rootID, s.data.videoID, s.data.hot.id, 0, 0, "压测根评论", repliesPerRoot, i == 0})
		for j := range repliesPerRoot {
			replyID := ids.Next()
			if i == 0 && j == 0 {
				s.data.firstReply = replyID
			}
			comments = append(comments, []any{replyID, s.data.videoID, s.data.fans[i*repliesPerRoot+j].id,
				rootID, rootID, "压测预览回复", 0, false})
		}
	}
	return tx.WithTx(ctx, s.db, func(ctx context.Context) error {
		conn := tx.Executor(ctx, s.db)
		if err := batchInsert(ctx, conn, "INSERT INTO user (id,username,nickname,password_hash,avatar_url,coin_balance,follower_count,following_count) VALUES ", users); err != nil {
			return err
		}
		if err := batchInsert(ctx, conn, "INSERT INTO user_follow (id,follower_id,followee_id) VALUES ", follows); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO video
			(id,bv_id,author_id,category_id,title,duration_sec,status,published_at) VALUES (?,?,?,1,?,?,3,CURRENT_TIMESTAMP)`,
			s.data.videoID, videoCode, s.data.hot.id, originalTitle, videoDurationSec); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO video_part
			(id,video_id,part_index,title,duration_sec,raw_object_key,transcode_status) VALUES (?,?,1,'压测分集',?,'raw/loadtest.mp4',2)`,
			s.data.partID, s.data.videoID, videoDurationSec); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, "INSERT INTO video_stat (video_id,comment_count) VALUES (?,?)",
			s.data.videoID, seedComments); err != nil {
			return err
		}
		return batchInsert(ctx, conn, "INSERT INTO comment (id,video_id,user_id,root_id,parent_id,content,reply_count,is_pinned) VALUES ", comments)
	})
}

func batchInsert(ctx context.Context, conn sqlx.ExecerContext, query string, rows [][]any) error {
	const batchSize = 500
	tuple := "(" + strings.TrimSuffix(strings.Repeat("?,", len(rows[0])), ",") + "),"
	for start := 0; start < len(rows); start += batchSize {
		batch := rows[start:min(start+batchSize, len(rows))]
		args := make([]any, 0, len(batch)*len(rows[0]))
		for _, row := range batch {
			args = append(args, row...)
		}
		if _, err := conn.ExecContext(ctx, query+strings.TrimSuffix(strings.Repeat(tuple, len(batch)), ","), args...); err != nil {
			return fmt.Errorf("批量写入压测数据，截至第 %d 条: %w", start+len(batch), err)
		}
	}
	return nil
}
