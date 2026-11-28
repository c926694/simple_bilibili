package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"simple_bilibili/backend/internal/pkg/jwt"
)

func (s *suite) loginAndDetailScenarios(ctx context.Context) error {
	if err := s.loginScenario(ctx); err != nil {
		return err
	}
	return s.detailScenario(ctx)
}

func (s *suite) loginScenario(ctx context.Context) error {
	type loginReply struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		User    struct {
			ID int64 `json:"id,string"`
		}
	}
	const total = 200
	sessions := make([]*jwt.Claims, total)
	if _, err := s.load(ctx, "5a_password_login", total, 50, func(_, index int) error {
		account := s.data.fans[index]
		input := map[string]string{"account": account.username, "password": fixturePassword}
		var result loginReply
		if err := s.api.call(ctx, http.MethodPost, "/api/v1/auth/login", "", loadIP(5, index), input, &result); err != nil {
			return err
		}
		access, err := s.tokens.Parse(result.Access, jwt.Access)
		if err != nil {
			return err
		}
		refresh, err := s.tokens.Parse(result.Refresh, jwt.Refresh)
		if err != nil {
			return err
		}
		sessions[index] = refresh
		return verify(result.User.ID == account.id && access.UserID == account.id && refresh.UserID == account.id,
			"登录返回错误的账号 %d", result.User.ID)
	}); err != nil {
		return err
	}
	for _, session := range sessions {
		score, err := s.redis.ZScore(ctx, "user:refresh:"+idString(session.UserID), session.ID).Result()
		if err != nil {
			return s.assertion("5a_password_login", nil, err)
		}
		if int64(score) != session.ExpiresAt.Unix() {
			return s.assertion("5a_password_login", nil, fmt.Errorf("用户 %d 的刷新会话到期时间不符", session.UserID))
		}
	}
	return s.assertion("5a_password_login", map[string]int{"verified_logins": total, "verified_redis_sessions": len(sessions)}, nil)
}

type videoDetail struct {
	ID    int64  `json:"id,string"`
	Code  string `json:"bv_id"`
	Title string `json:"title"`
	Parts []struct {
		ID int64 `json:"id,string"`
	}
}

func (s *suite) detailScenario(ctx context.Context) error {
	var warm videoDetail
	if err := s.api.call(ctx, http.MethodGet, videoPath, "", "", nil, &warm); err != nil {
		return err
	}
	if err := verify(warm.Title == originalTitle, "预热详情标题为 %q", warm.Title); err != nil {
		return err
	}
	const total, concurrency = 2000, 50
	midpoint := make(chan struct{})
	editCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type editResult struct {
		duration time.Duration
		err      error
	}
	edited := make(chan editResult, 1)
	go func() {
		select {
		case <-editCtx.Done():
			edited <- editResult{err: editCtx.Err()}
		case <-midpoint:
			start := time.Now()
			var updated videoDetail
			err := s.api.call(editCtx, http.MethodPut, videoPath, s.data.hot.access, "", map[string]string{"title": editedTitle}, &updated)
			if err == nil {
				err = verify(updated.Title == editedTitle && updated.ID == s.data.videoID, "编辑详情响应不符 %+v", updated)
			}
			edited <- editResult{time.Since(start), err}
		}
	}()
	var complete, newTitle atomic.Int64
	if _, err := s.load(ctx, "5b_video_detail", total, concurrency, func(_, _ int) error {
		// 半数请求返回后启动编辑，其余详情请求继续运行。
		defer func() {
			if complete.Add(1) == total/2 {
				close(midpoint)
			}
		}()
		var item videoDetail
		if err := s.api.call(ctx, http.MethodGet, videoPath, "", "", nil, &item); err != nil {
			return err
		}
		if item.Title == editedTitle {
			newTitle.Add(1)
		}
		return verify(item.ID == s.data.videoID && item.Code == videoCode && len(item.Parts) == 1 && item.Parts[0].ID == s.data.partID &&
			(item.Title == originalTitle || item.Title == editedTitle), "视频详情响应不符 %+v", item)
	}); err != nil {
		cancel()
		<-edited
		return err
	}
	edit := <-edited
	if edit.err != nil {
		return s.assertion("5b_video_detail", nil, edit.err)
	}
	if err := s.report.Encode(map[string]any{"event": "edit", "scene": "5b_video_detail", "elapsed_ms": milliseconds(edit.duration),
		"reads_with_new_title": newTitle.Load()}); err != nil {
		return err
	}
	var title string
	if err := s.db.GetContext(ctx, &title, "SELECT title FROM video WHERE id = ?", s.data.videoID); err != nil {
		return err
	}
	var actual videoDetail
	if err := s.api.call(ctx, http.MethodGet, videoPath, "", "", nil, &actual); err != nil {
		return err
	}
	data, err := s.redis.Get(ctx, "video:detail:{"+videoCode+"}").Bytes()
	if err != nil {
		return err
	}
	var cached videoDetail
	if err := json.Unmarshal(data, &cached); err != nil {
		return err
	}
	return s.assertion("5b_video_detail", map[string]int{"edits": 1, "reads_with_new_title": int(newTitle.Load())},
		verify(title == editedTitle && actual.Title == title && cached.Title == title && newTitle.Load() > 0,
			"编辑后的标题不符，数据库 %q、HTTP %q、Redis %q，读到新标题 %d 次", title, actual.Title, cached.Title, newTitle.Load()))
}

type commentItem struct {
	ID             int64         `json:"id,string"`
	RootID         int64         `json:"root_id,string"`
	ParentID       int64         `json:"parent_id,string"`
	ReplyCount     int           `json:"reply_count"`
	RepliesPreview []commentItem `json:"replies_preview"`
}

func (s *suite) commentScenarios(ctx context.Context) error {
	path := videoPath + "/comments"
	if _, err := s.load(ctx, "6a_comment_list", 1000, 50, func(_, index int) error {
		var page struct {
			Items    []commentItem
			Total    int
			TotalAll int `json:"total_all"`
		}
		if err := s.api.call(ctx, http.MethodGet, path+"?page=1&page_size=20", s.data.fans[index%50].access, "", nil, &page); err != nil {
			return err
		}
		if err := verify(len(page.Items) == 20 && page.Total == commentRoots && page.TotalAll == seedComments && page.Items[0].ID == s.data.rootID,
			"评论列表条数、总数或置顶顺序不符"); err != nil {
			return err
		}
		for _, item := range page.Items {
			if item.RootID != 0 || item.ReplyCount != repliesPerRoot || len(item.RepliesPreview) != repliesPerRoot {
				return fmt.Errorf("根评论 %d 的预览不符", item.ID)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := s.assertion("6a_comment_list", map[string]int{"root_comments": commentRoots, "all_comments": seedComments},
		s.expectCount(ctx, seedComments, "SELECT COUNT(*) FROM comment WHERE video_id = ? AND status = 1", s.data.videoID)); err != nil {
		return err
	}

	const replies = 90
	timing, err := s.load(ctx, "6b_comment_replies", replies, 30, func(worker, index int) error {
		parent := s.data.rootID
		if index%2 == 1 {
			parent = s.data.firstReply
		}
		input := map[string]string{"parent_id": idString(parent), "content": fmt.Sprintf("并发楼中楼回复 %d", index+1)}
		var item commentItem
		if err := s.api.call(ctx, http.MethodPost, path, s.data.fans[worker].access, "", input, &item); err != nil {
			return err
		}
		return verify(item.ID > 0 && item.RootID == s.data.rootID && item.ParentID == parent, "回复归属不符 %+v", item)
	})
	if err != nil {
		return err
	}
	const expected = seedComments + replies
	if err := s.awaitCount(ctx, "视频评论统计", expected, "SELECT comment_count FROM video_stat WHERE video_id = ?", s.data.videoID); err != nil {
		return s.assertion("6b_comment_replies", nil, err)
	}
	if err := s.async("6b_comment_sync", timing, time.Now(), replies); err != nil {
		return err
	}
	const rootReplies = repliesPerRoot + replies
	if err := s.expectCount(ctx, rootReplies, "SELECT reply_count FROM comment WHERE id = ?", s.data.rootID); err != nil {
		return s.assertion("6b_comment_replies", nil, err)
	}
	if err := s.expectCount(ctx, rootReplies, "SELECT COUNT(*) FROM comment WHERE root_id = ? AND status = 1", s.data.rootID); err != nil {
		return s.assertion("6b_comment_replies", nil, err)
	}
	// 等待本轮回复的通知也入库后再结束应用消费者。
	if err := s.awaitCount(ctx, "评论回复通知", replies, "SELECT COUNT(*) FROM notification WHERE notify_type = 1"); err != nil {
		return s.assertion("6b_comment_replies", nil, err)
	}
	return s.assertion("6b_comment_replies", map[string]int{"new_replies": replies, "root_reply_count": rootReplies, "video_stat_comment_count": expected, "reply_notifications": replies},
		s.expectCount(ctx, expected, "SELECT COUNT(*) FROM comment WHERE video_id = ? AND status = 1", s.data.videoID))
}
