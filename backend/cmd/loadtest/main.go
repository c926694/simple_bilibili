package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/apache/rocketmq-client-go/v2/admin"
	"github.com/apache/rocketmq-client-go/v2/primitive"
	"github.com/jmoiron/sqlx"
	miniogo "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/bootstrap"
	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/mysql"
	redisinfra "simple_bilibili/backend/internal/infra/redis"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/jwt"
)

type suite struct {
	api     httpAPI
	db      *sqlx.DB
	redis   *redis.Client
	objects *miniogo.Client
	bucket  string
	report  *json.Encoder
	tokens  *jwt.Manager
	data    fixture
}

func main() {
	path := flag.String("config", "cmd/loadtest/config.yaml", "隔离压测环境的 YAML 配置")
	output := flag.String("output", "", "额外保存 JSON Lines 指标的文件路径")
	timeout := flag.Duration("timeout", 10*time.Minute, "整轮压测的最长运行时间")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	if err := execute(ctx, *path, *output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func execute(ctx context.Context, path, output string) (err error) {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if err := validateIsolation(cfg); err != nil {
		return err
	}
	writer := io.Writer(os.Stdout)
	if output != "" {
		file, openErr := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if openErr != nil {
			return openErr
		}
		defer func() { err = errors.Join(err, file.Close()) }()
		writer = io.MultiWriter(writer, file)
	}

	// 提前拒绝已在使用的 API 地址，确保客户端只连接本次启动的服务。
	listener, err := net.Listen("tcp", cfg.App.HTTPAddr)
	if err != nil {
		return err
	}
	cfg.App.HTTPAddr = listener.Addr().String()
	if err := listener.Close(); err != nil {
		return err
	}
	cfg.App.TrustedProxies = []string{"127.0.0.1/32", "::1/128"}
	db, err := mysql.Connect(ctx, cfg.MySQL)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	cache, err := redisinfra.Connect(ctx, cfg.Redis)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, cache.Close()) }()

	objects, err := miniogo.New(cfg.MinIO.Endpoint, &miniogo.Options{
		Creds:  credentials.NewStaticV4(cfg.MinIO.AccessKey, cfg.MinIO.SecretKey, ""),
		Secure: cfg.MinIO.Secure,
	})
	if err != nil {
		return err
	}
	if err := requireEmpty(ctx, db, cache, objects, cfg.MinIO.Bucket); err != nil {
		return err
	}
	// 启动应用消费者前检查主题归属，避免使用现有应用的消费组。
	if err := verifyBroker(ctx, cfg.RocketMQ); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		err = errors.Join(err, removeBucket(cleanup, objects, cfg.MinIO.Bucket))
	}()

	app, err := bootstrap.New(ctx, cfg)
	if err != nil {
		return err
	}
	apiCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- app.RunAPI(apiCtx) }()
	defer func() {
		cancel()
		err = errors.Join(err, <-done, app.Close())
	}()
	httpClient := &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{
		MaxIdleConns: 100, MaxIdleConnsPerHost: 100, IdleConnTimeout: 90 * time.Second,
	}}
	defer httpClient.CloseIdleConnections()
	s := &suite{db: db, redis: cache, objects: objects, bucket: cfg.MinIO.Bucket,
		api:    httpAPI{base: "http://" + cfg.App.HTTPAddr, client: httpClient},
		report: json.NewEncoder(writer), tokens: jwt.New(cfg.JWT)}
	if err := waitFor(ctx, 15*time.Second, "API 就绪", func() (bool, error) {
		err := s.api.call(ctx, http.MethodGet, "/healthz", "", "", nil, nil)
		return err == nil, nil
	}); err != nil {
		return err
	}
	if err := s.seed(ctx, cfg.App.NodeID); err != nil {
		return fmt.Errorf("准备压测数据: %w", err)
	}
	if err := s.report.Encode(map[string]any{
		"event": "environment", "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
		"cpu": runtime.NumCPU(), "mysql_database": cfg.MySQL.Database, "redis_db": cfg.Redis.DB,
		"regular_followers": regularFollowers, "celebrity_followers": celebrityFollowers, "fanout_threshold": cfg.Social.FanoutThreshold,
		"elapsed_unit": "s", "latency_unit": "ms", "quantile": "nearest_rank",
	}); err != nil {
		return err
	}
	for _, run := range []func(context.Context) error{
		s.followScenarios, s.dynamicScenarios, s.notificationScenarios,
		s.interactionScenarios, s.loginAndDetailScenarios, s.commentScenarios,
	} {
		if err := run(ctx); err != nil {
			return err
		}
	}
	return s.report.Encode(map[string]any{"event": "result", "passed": true})
}

func validateIsolation(cfg config.Config) error {
	if !strings.HasSuffix(cfg.MySQL.Database, "_test") || cfg.Redis.DB < 1 ||
		!strings.HasPrefix(cfg.MinIO.Bucket, "bilibili-loadtest-") {
		return errors.New("压测需要以 _test 结尾的数据库、独立 Redis DB 和 bilibili-loadtest- 前缀的测试桶")
	}
	for _, addr := range append([]string{cfg.App.HTTPAddr, cfg.MySQL.Addr, cfg.Redis.Addr,
		cfg.MinIO.Endpoint, cfg.MinIO.PublicEndpoint}, cfg.RocketMQ.NameServers...) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			return fmt.Errorf("压测地址必须指向本地回环接口 %q", addr)
		}
	}
	if cfg.Social.FanoutThreshold != 5000 {
		return errors.New("本轮推拉分发的阈值应为 5000")
	}
	return nil
}

func requireEmpty(ctx context.Context, db *sqlx.DB, cache *redis.Client, objects *miniogo.Client, bucket string) error {
	var tables int
	if err := db.GetContext(ctx, &tables, "SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = DATABASE()"); err != nil {
		return err
	}
	keys, err := cache.DBSize(ctx).Result()
	if err != nil {
		return err
	}
	exists, err := objects.BucketExists(ctx, bucket)
	if err != nil {
		return err
	}
	if tables != 0 || keys != 0 || exists {
		return fmt.Errorf("压测需要空数据库、空 Redis DB 和未创建的测试桶，当前表数 %d、键数 %d、桶存在 %t", tables, keys, exists)
	}
	return nil
}

func verifyBroker(ctx context.Context, cfg config.RocketMQ) (err error) {
	manager, err := admin.NewAdmin(admin.WithResolver(primitive.NewPassthroughResolver(cfg.NameServers)))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, manager.Close()) }()
	for _, topic := range []string{mq.VideoTranscodeTopic, mq.VideoStatSyncTopic, mq.DanmakuPersistTopic,
		mq.WatchHistorySyncTopic, mq.DynamicFanoutTopic, mq.NotificationTopic, mq.UserBehaviorTopic} {
		clusters, err := manager.FetchClusterList(topic)
		if err != nil {
			return err
		}
		if len(clusters) != 1 || clusters[0] != "LoadtestCluster" {
			return fmt.Errorf("主题 %s 必须仅属于 LoadtestCluster，实际为 %v", topic, clusters)
		}
		queues, err := manager.FetchPublishMessageQueues(ctx, topic)
		if err != nil {
			return err
		}
		if len(queues) != 1 {
			return fmt.Errorf("主题 %s 应有一个队列，实际为 %d", topic, len(queues))
		}
	}
	return nil
}

func removeBucket(ctx context.Context, objects *miniogo.Client, bucket string) error {
	exists, err := objects.BucketExists(ctx, bucket)
	if err != nil || !exists {
		return err
	}
	for item := range objects.ListObjects(ctx, bucket, miniogo.ListObjectsOptions{Recursive: true}) {
		if item.Err != nil {
			return item.Err
		}
		if err := objects.RemoveObject(ctx, bucket, item.Key, miniogo.RemoveObjectOptions{}); err != nil {
			return err
		}
	}
	return objects.RemoveBucket(ctx, bucket)
}
