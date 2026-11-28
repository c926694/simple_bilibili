package interaction

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/mq"
)

const (
	playBuffer  = "interaction:{play}:buffer"
	playPending = "interaction:{play}:pending"
)

var countPlay = redis.NewScript(`
if not redis.call('SET',KEYS[1],'1','NX','EX',ARGV[1]) then return 0 end
redis.call('HINCRBY',KEYS[2],ARGV[2],1)
return 1
`)

var releaseShare = redis.NewScript(`
if redis.call('GET',KEYS[1]) == ARGV[1] then return redis.call('DEL',KEYS[1]) end
return 0
`)

var takePlays = redis.NewScript(`
if redis.call('EXISTS',KEYS[2]) == 0 and redis.call('EXISTS',KEYS[1]) == 1 then
	redis.call('RENAME',KEYS[1],KEYS[2])
end
return 0
`)

func viewerKey(userID int64, ip string) string {
	if userID != 0 {
		return "user:" + strconv.FormatInt(userID, 10)
	}
	return "ip:" + ip
}

func (s *Service) Play(ctx context.Context, userID int64, ip, bvid string) (countedResponse, error) {
	published, err := s.videos.PublishedVideo(ctx, bvid)
	if err != nil {
		return countedResponse{}, err
	}
	id := strconv.FormatInt(published.ID, 10)
	key := "interaction:{play}:seen:" + id + ":" + viewerKey(userID, ip)
	counted, err := countPlay.Run(ctx, s.store.redis, []string{key, playBuffer}, max(published.DurationSec*3, 30), id).Int()
	if err == nil && counted == 1 && userID > 0 {
		s.behavior.Report(ctx, userID, published.ID, mq.BehaviorPlay)
	}
	return countedResponse{Counted: counted == 1}, err
}

func (s *Service) Share(ctx context.Context, userID int64, ip, bvid string) (countedResponse, error) {
	published, err := s.videos.PublishedVideo(ctx, bvid)
	if err != nil {
		return countedResponse{}, err
	}
	id := s.ids.Next()
	key := fmt.Sprintf("interaction:share:%d:%s", published.ID, viewerKey(userID, ip))
	ok, err := s.store.redis.SetNX(ctx, key, id, time.Minute).Result()
	if err != nil || !ok {
		return countedResponse{}, err
	}
	if err := s.store.saveDelta(ctx, mq.VideoStatDelta{EventID: id, VideoID: published.ID, ShareDelta: 1}); err != nil {
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		return countedResponse{}, errors.Join(err, releaseShare.Run(releaseCtx, s.store.redis, []string{key}, id).Err())
	}
	s.wakeOutbox()
	if userID > 0 {
		s.behavior.Report(ctx, userID, published.ID, mq.BehaviorShare)
	}
	return countedResponse{Counted: true}, nil
}

func (s *Service) flushPlays(ctx context.Context) error {
	cache := s.store.redis
	// 先补发待发送批次，保留同时进入缓冲区的新增播放量。
	if err := takePlays.Run(ctx, cache, []string{playBuffer, playPending}).Err(); err != nil {
		return err
	}
	batch, err := cache.HGetAll(ctx, playPending).Result()
	if err != nil {
		return err
	}
	for videoKey, value := range batch {
		videoID, err := strconv.ParseInt(videoKey, 10, 64)
		if err != nil {
			return err
		}
		delta, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}
		if err := s.publishDelta(ctx, mq.VideoStatDelta{EventID: s.ids.Next(), VideoID: videoID, PlayDelta: delta}); err != nil {
			return err
		}
		if err := cache.HDel(ctx, playPending, videoKey).Err(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) publishDelta(ctx context.Context, event mq.VideoStatDelta) error {
	_, err := s.publisher.PublishJSON(ctx, mq.VideoStatSyncTopic, event, rocketmq.WithKeys(strconv.FormatInt(event.EventID, 10)))
	return err
}
