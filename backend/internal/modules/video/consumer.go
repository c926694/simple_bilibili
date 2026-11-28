package video

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/ffmpeg"
	"simple_bilibili/backend/internal/infra/metrics"
	"simple_bilibili/backend/internal/infra/minio"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/mq"
)

type Consumer struct {
	service  *Service
	ffmpeg   *ffmpeg.Client
	config   config.FFmpeg
	client   *rocketmq.PushConsumer
	ctx      context.Context
	cancel   context.CancelFunc
	slots    chan struct{}
	mu       sync.Mutex
	closing  bool
	inFlight sync.WaitGroup
}

func (s *Service) StartConsumer(ctx context.Context, messaging config.RocketMQ, cfg config.FFmpeg) (*Consumer, error) {
	if err := os.MkdirAll(cfg.WorkDir, 0o750); err != nil {
		return nil, fmt.Errorf("创建转码工作目录: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	client, err := rocketmq.NewPushConsumer(ctx, messaging, mq.VideoTranscodeConsumerGroup,
		rocketmq.WithConsumeFromWhere(rocketmq.ConsumeFromFirstOffset),
		rocketmq.WithPushMetrics(s.metrics),
		// 等待信号量与执行任务分别受根上下文和 FFmpeg 执行期限控制。
		rocketmq.WithHandleTimeout(time.Duration(1<<63-1)))
	if err != nil {
		cancel()
		return nil, err
	}
	consumer := &Consumer{
		service: s, ffmpeg: ffmpeg.New(cfg), config: cfg, client: client,
		ctx: ctx, cancel: cancel, slots: make(chan struct{}, ffmpeg.DefaultMaxConcurrent),
	}
	s.ffmpeg = consumer.ffmpeg
	s.workDir = cfg.WorkDir
	s.logger.Info("视频转码消费者初始化完成", "max_concurrent", ffmpeg.DefaultMaxConcurrent, "threads", ffmpeg.DefaultThreads)
	if err := client.Subscribe(mq.VideoTranscodeTopic, "*", consumer.handle); err != nil {
		cancel()
		return nil, errors.Join(err, client.Close())
	}
	if err := client.Start(); err != nil {
		cancel()
		return nil, errors.Join(err, client.Close())
	}
	consumer.inFlight.Add(1)
	go consumer.dispatchLoop()
	return consumer, nil
}

func (c *Consumer) Close() error {
	c.mu.Lock()
	c.closing = true
	c.cancel()
	c.mu.Unlock()
	err := c.client.Close()
	c.inFlight.Wait()
	return err
}

func (c *Consumer) dispatchLoop() {
	defer c.inFlight.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for c.ctx.Err() == nil {
		if err := c.service.dispatchDue(c.ctx); err != nil && c.ctx.Err() == nil {
			c.service.logger.ErrorContext(c.ctx, "安排待执行的转码任务", "error", err)
		}
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Consumer) handle(messageCtx context.Context, msg rocketmq.Message) error {
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return context.Canceled
	}
	c.inFlight.Add(1)
	c.mu.Unlock()
	defer c.inFlight.Done()

	var event mq.VideoTranscodeTask
	if err := msg.DecodeJSON(&event); err != nil {
		return rocketmq.PermanentError(err)
	}
	if event.VideoID <= 0 || event.PartID <= 0 || event.AuthorID <= 0 || event.JobID <= 0 || event.Attempt < 0 || event.RawObjectKey == "" {
		return rocketmq.PermanentError(errors.New("无效的稿件转码消息"))
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-c.ctx.Done():
		return c.ctx.Err()
	}
	root := rocketmq.WithTraceID(c.ctx, rocketmq.TraceIDFromContext(messageCtx))
	ctx, cancel := context.WithTimeout(root, c.config.TaskTimeout)
	defer cancel()
	// 领取分 P 后才启动 FFmpeg，重复消息会被忽略。
	row, p, err := c.service.claimJob(ctx, event, c.config.TaskTimeout)
	if err != nil || p.ID == 0 {
		return err
	}
	start := time.Now()
	result := metrics.TranscodeRetry
	c.service.metrics.TranscodeStarted()
	defer func() { c.service.metrics.TranscodeFinished(result, time.Since(start)) }()

	workErr := c.service.invalidate(ctx, row.BVID, row.ID)
	if workErr == nil {
		// 下载、读取视频信息、生成封面与 HLS。
		p, workErr = c.transcode(root, ctx, row, p)
	}
	permanent := errors.Is(workErr, ffmpeg.ErrInvalidMedia) || errors.Is(workErr, minio.ErrObjectNotFound)
	canceled := workErr != nil && root.Err() != nil
	delays := [...]time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute}
	var delay time.Duration
	if workErr != nil && !canceled && !permanent && p.Attempt < len(delays) {
		delay = delays[p.Attempt]
	}
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(root), 5*time.Second)
	defer finishCancel()
	// 退出与超时后仍尝试提交分 P 状态，执行期限也允许下次启动恢复。
	if err := c.service.completeJob(finishCtx, row, p, workErr, delay, canceled); err != nil {
		return errors.Join(workErr, err)
	}
	if workErr == nil {
		result = metrics.TranscodeSuccess
	} else if !canceled && delay == 0 {
		result = metrics.TranscodeFailed
		return rocketmq.PermanentError(workErr)
	}
	return nil
}

func (c *Consumer) transcode(root, baseCtx context.Context, row video, p part) (result part, err error) {
	dir, err := os.MkdirTemp(c.config.WorkDir, "part-"+fmt.Sprint(p.ID)+"-")
	if err != nil {
		return p, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	input := filepath.Join(dir, "source")
	if err := c.service.objects.DownloadFile(baseCtx, p.RawKey, input); err != nil {
		return p, err
	}
	meta, err := c.ffmpeg.Probe(baseCtx, input)
	if err != nil {
		return p, err
	}
	workCtx := baseCtx
	required := max(c.config.TaskTimeout, time.Duration(meta.DurationSec)*2*time.Second)
	if required > c.config.TaskTimeout {
		var cancel context.CancelFunc
		workCtx, cancel = context.WithTimeout(root, required)
		defer cancel()
		if err := c.service.extendJobLease(workCtx, p, required); err != nil {
			return p, err
		}
	}
	// 作者没有指定封面时，使用视频画面并按条件回写；有封面但缺少缩略图时一并补齐。
	if row.CoverURL == "" {
		if err := c.automaticCover(workCtx, dir, input, row, meta.DurationSec); err != nil {
			return p, err
		}
	} else if row.CoverThumbURL == "" {
		if _, err := c.service.ensureCoverThumbnail(workCtx, row); err != nil {
			c.service.logger.WarnContext(workCtx, "转码期间补齐封面缩略图失败", "video_id", row.ID, "error", err)
		}
	}
	qualities := ffmpeg.PlannedQualities(meta)
	if len(qualities) == 0 {
		p.Duration = meta.DurationSec
		return p, nil
	}
	// 原画清晰度优先流拷贝切片，随后合并生成其余低清晰度，并输出多码率 master.m3u8。
	if err := c.ffmpeg.TranscodeQuality(workCtx, input, dir, meta, qualities[0], ffmpeg.DefaultThreads); err != nil {
		return p, err
	}
	variants := make([]ffmpeg.MasterVariant, 0, len(qualities))
	primaryURL, primaryBytes, err := c.uploadQuality(workCtx, dir, p, qualities[0].Name)
	if err != nil {
		return p, err
	}
	assignQualityURL(&p, qualities[0].Name, primaryURL)
	variants = append(variants, makeMasterVariant(meta, qualities[0], primaryBytes))
	if err := c.ffmpeg.TranscodeLowerQualities(workCtx, input, dir, meta, qualities[1:], ffmpeg.DefaultThreads); err != nil {
		return p, err
	}
	for _, quality := range qualities[1:] {
		url, totalBytes, err := c.uploadQuality(workCtx, dir, p, quality.Name)
		if err != nil {
			return p, err
		}
		assignQualityURL(&p, quality.Name, url)
		variants = append(variants, makeMasterVariant(meta, quality, totalBytes))
	}
	masterURL, err := c.uploadMasterPlaylist(workCtx, p, variants)
	if err != nil {
		return p, err
	}
	p.HLSMaster = &masterURL
	p.Duration = meta.DurationSec
	return p, nil
}

func makeMasterVariant(meta ffmpeg.Meta, quality ffmpeg.Quality, totalBytes int64) ffmpeg.MasterVariant {
	width, height := ffmpeg.ScaledDimensions(meta, quality.Height)
	measured := int64(0)
	if meta.DurationSec > 0 && totalBytes > 0 {
		measured = totalBytes * 8 / int64(meta.DurationSec)
	}
	bandwidth := measured
	if bandwidth <= 0 {
		bandwidth = quality.TargetRate
	}
	return ffmpeg.MasterVariant{
		Name:      quality.Name,
		Width:     width,
		Height:    height,
		Bandwidth: bandwidth,
		URI:       quality.Name + "/index.m3u8",
	}
}

func assignQualityURL(p *part, quality, url string) {
	switch quality {
	case "1080p":
		p.HLS1080 = &url
	case "720p":
		p.HLS720 = &url
	case "480p":
		p.HLS480 = &url
	case "360p":
		p.HLS360 = &url
	}
}

func (c *Consumer) uploadMasterPlaylist(ctx context.Context, p part, variants []ffmpeg.MasterVariant) (string, error) {
	content := ffmpeg.BuildMasterPlaylist(variants)
	key := fmt.Sprintf("hls/%d/%d/master.m3u8", p.VideoID, p.ID)
	if err := c.service.objects.PutObject(ctx, key, strings.NewReader(content), int64(len(content)), "application/vnd.apple.mpegurl"); err != nil {
		return "", err
	}
	return "/storage/" + key, nil
}

func (c *Consumer) automaticCover(ctx context.Context, dir, input string, row video, duration int) error {
	local := filepath.Join(dir, "cover.jpg")
	if err := c.ffmpeg.ExtractCover(ctx, input, local, duration); err != nil {
		return err
	}
	key := fmt.Sprintf("covers/%d/%d_auto.jpg", row.AuthorID, row.ID)
	if err := c.putFile(ctx, local, key, "image/jpeg"); err != nil {
		return err
	}
	thumbURL := ""
	if thumbLocal, ext, contentType, thumbErr := c.ffmpeg.GenerateThumbnail(ctx, local, dir); thumbErr == nil {
		thumbKey := fmt.Sprintf("covers/%d/%d_auto_thumb.%s", row.AuthorID, row.ID, ext)
		if putErr := c.putFile(ctx, thumbLocal, thumbKey, contentType); putErr == nil {
			thumbURL = "/storage/" + thumbKey
		}
	}
	if err := c.service.store.setAutomaticCover(ctx, row.ID, "/storage/"+key, thumbURL); err != nil {
		return err
	}
	return c.service.invalidate(ctx, row.BVID, row.ID)
}

func (c *Consumer) uploadQuality(ctx context.Context, dir string, p part, quality string) (string, int64, error) {
	local := filepath.Join(dir, quality)
	entries, err := os.ReadDir(local)
	if err != nil {
		return "", 0, err
	}
	prefix := fmt.Sprintf("hls/%d/%d/%s/", p.VideoID, p.ID, quality)
	group, uploadCtx := errgroup.WithContext(ctx)
	group.SetLimit(8)
	var totalBytes atomic.Int64
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".ts" {
			continue
		}
		name := entry.Name()
		group.Go(func() error {
			path := filepath.Join(local, name)
			info, statErr := os.Stat(path)
			if statErr != nil {
				return statErr
			}
			if err := c.putFile(uploadCtx, path, prefix+name, "video/mp2t"); err != nil {
				return err
			}
			totalBytes.Add(info.Size())
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return "", 0, err
	}
	key := prefix + "index.m3u8"
	if err := c.putFile(ctx, filepath.Join(local, "index.m3u8"), key, "application/vnd.apple.mpegurl"); err != nil {
		return "", 0, err
	}
	return "/storage/" + key, totalBytes.Load(), nil
}

func (c *Consumer) putFile(ctx context.Context, local, object, contentType string) (err error) {
	file, err := os.Open(local)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	return c.service.objects.PutObject(ctx, object, file, info.Size(), contentType)
}
