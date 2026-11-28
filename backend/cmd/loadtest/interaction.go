package main

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

func (s *suite) interactionScenarios(ctx context.Context) error {
	if err := s.likeScenario(ctx); err != nil {
		return err
	}
	if err := s.historyScenario(ctx); err != nil {
		return err
	}
	return s.playScenario(ctx)
}

func (s *suite) likeScenario(ctx context.Context) error {
	const concurrency = 50
	// 每个账号按固定顺序点赞和取消，包含连续重试和不同的最终状态。
	sequence := []bool{true, true, false, false, true, true, false, true, true, true}
	timing, err := s.load(ctx, "4a_like_unlike", 500, concurrency, func(worker, index int) error {
		ordinal := index / concurrency
		wanted := sequence[ordinal]
		if ordinal == len(sequence)-1 && worker%2 == 1 {
			wanted = false
		}
		previous := ordinal > 0 && sequence[ordinal-1]
		method, delta := http.MethodDelete, 0
		if wanted {
			method = http.MethodPost
		}
		if wanted != previous {
			delta = -1
			if wanted {
				delta = 1
			}
		}
		var result struct {
			Liked bool
			Delta int
		}
		if err := s.api.call(ctx, method, videoPath+"/like", s.data.fans[worker].access, "", nil, &result); err != nil {
			return err
		}
		return verify(result.Liked == wanted && result.Delta == delta, "点赞响应 %+v，期望 liked=%t、delta=%d", result, wanted, delta)
	})
	if err != nil {
		return err
	}
	const wanted = concurrency / 2
	// 等所有统计增减事件完成入库，避免计数中途短暂等于最终结果。
	const statChanges = concurrency*5 + concurrency/2
	if err := s.awaitCount(ctx, "点赞统计事件", statChanges, "SELECT COUNT(*) FROM video_stat_event WHERE video_id = ?", s.data.videoID); err != nil {
		return s.assertion("4a_like_unlike", nil, err)
	}
	if err := s.awaitCount(ctx, "视频点赞数", wanted, "SELECT like_count FROM video_stat WHERE video_id = ?", s.data.videoID); err != nil {
		return s.assertion("4a_like_unlike", nil, err)
	}
	if err := s.async("4a_like_sync", timing, time.Now(), statChanges); err != nil {
		return err
	}
	return s.assertion("4a_like_unlike", map[string]int{"liked_users": wanted, "video_stat_like_count": wanted, "stat_events": statChanges},
		s.expectCount(ctx, wanted, "SELECT COUNT(*) FROM video_interaction WHERE video_id = ? AND liked = 1", s.data.videoID))
}

func (s *suite) historyScenario(ctx context.Context) error {
	const total = 1000
	timing, err := s.load(ctx, "4b_watch_progress", total, 50, func(_, index int) error {
		progress := index % videoDurationSec
		input := map[string]any{"part_id": idString(s.data.partID), "progress_sec": progress}
		var result struct {
			VideoID   int64     `json:"video_id,string"`
			PartID    int64     `json:"part_id,string"`
			Progress  int       `json:"progress_sec"`
			WatchedAt time.Time `json:"watched_at"`
		}
		if err := s.api.call(ctx, http.MethodPost, videoPath+"/progress", s.data.fans[index].access, "", input, &result); err != nil {
			return err
		}
		return verify(result.VideoID == s.data.videoID && result.PartID == s.data.partID && result.Progress == progress && !result.WatchedAt.IsZero(),
			"观看进度响应不符 %+v", result)
	})
	if err != nil {
		return err
	}
	if err := s.awaitCount(ctx, "观看历史批量入库", total, "SELECT COUNT(*) FROM watch_history WHERE video_id = ?", s.data.videoID); err != nil {
		return s.assertion("4b_watch_progress", nil, err)
	}
	if err := s.async("4b_history_sync", timing, time.Now(), total); err != nil {
		return err
	}
	var history []struct {
		UserID   int64 `db:"user_id"`
		PartID   int64 `db:"part_id"`
		Progress int   `db:"progress_sec"`
	}
	if err := s.db.SelectContext(ctx, &history, "SELECT user_id,part_id,progress_sec FROM watch_history WHERE video_id = ?", s.data.videoID); err != nil {
		return err
	}
	expected := make(map[int64]int, total)
	for i, viewer := range s.data.fans[:total] {
		expected[viewer.id] = i % videoDurationSec
	}
	for _, row := range history {
		progress, ok := expected[row.UserID]
		if !ok || row.PartID != s.data.partID || row.Progress != progress {
			return s.assertion("4b_watch_progress", nil, fmt.Errorf("观看历史记录不符 %+v", row))
		}
		delete(expected, row.UserID)
	}
	return s.assertion("4b_watch_progress", map[string]int{"persisted_rows": len(history)},
		verify(len(expected) == 0, "缺少 %d 条观看历史", len(expected)))
}

func (s *suite) playScenario(ctx context.Context) error {
	const total = 1000
	timing, err := s.load(ctx, "4c_play", total, 50, func(_, index int) error {
		var result struct{ Counted bool }
		if err := s.api.call(ctx, http.MethodPost, videoPath+"/play", "", loadIP(4, index), nil, &result); err != nil {
			return err
		}
		return verify(result.Counted, "独立客户端的播放量未计入")
	})
	if err != nil {
		return err
	}
	if err := s.awaitCount(ctx, "播放量更新", total, "SELECT play_count FROM video_stat WHERE video_id = ?", s.data.videoID); err != nil {
		return s.assertion("4c_play", nil, err)
	}
	if err := waitFor(ctx, 15*time.Second, "播放缓冲发送完成", func() (bool, error) {
		count, err := s.redis.Exists(ctx, "interaction:{play}:buffer", "interaction:{play}:pending").Result()
		return count == 0, err
	}); err != nil {
		return s.assertion("4c_play", nil, err)
	}
	if err := s.async("4c_play_flush", timing, time.Now(), 1); err != nil {
		return err
	}
	return s.assertion("4c_play", map[string]int{"video_stat_play_count": total, "buffer_keys": 0}, nil)
}

func loadIP(scenario, index int) string { return fmt.Sprintf("2001:db8:%d::%x", scenario, index+1) }
