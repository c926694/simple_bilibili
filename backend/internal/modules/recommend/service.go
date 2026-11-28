package recommend

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"simple_bilibili/backend/internal/infra/metrics"
	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/mq"
)

const profileTTL = 30 * 24 * time.Hour
const dislikeTTL = 7 * 24 * time.Hour

type Service struct {
	videos       *video.Service
	store        *Store
	behavior     *mq.BehaviorPublisher
	logger       *slog.Logger
	metrics      *metrics.Recorder
	rankingLoads singleflight.Group
}

func NewService(videos *video.Service, store *Store, behavior *mq.BehaviorPublisher, logger *slog.Logger, recorder *metrics.Recorder) *Service {
	return &Service{videos: videos, store: store, behavior: behavior, logger: logger, metrics: recorder}
}

func (s *Service) Banners(ctx context.Context) ([]Banner, error) {
	return s.store.banners(ctx)
}

func (s *Service) Dislike(ctx context.Context, userID int64, bvid string) error {
	video, err := s.videos.PublishedVideo(ctx, bvid)
	if err != nil {
		return err
	}
	// 接口返回前写入屏蔽集合，下一次请求即可过滤。
	if _, err := s.store.redis.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		setDislike(ctx, pipe, userID, video.ID)
		return nil
	}); err != nil {
		return err
	}
	s.behavior.Report(ctx, userID, video.ID, mq.BehaviorDislike)
	return nil
}

func profileKey(kind string, userID int64) string {
	return "recommend:profile:" + kind + ":{" + strconv.FormatInt(userID, 10) + "}"
}

func dislikeKey(userID int64) string {
	return "recommend:dislike:{" + strconv.FormatInt(userID, 10) + "}"
}

func setDislike(ctx context.Context, pipe redis.Pipeliner, userID, videoID int64) {
	key := dislikeKey(userID)
	pipe.SAdd(ctx, key, videoID)
	pipe.Expire(ctx, key, dislikeTTL)
}
