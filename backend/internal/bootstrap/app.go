package bootstrap

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/logger"
	"simple_bilibili/backend/internal/infra/metrics"
	"simple_bilibili/backend/internal/infra/minio"
	"simple_bilibili/backend/internal/infra/mysql"
	redisinfra "simple_bilibili/backend/internal/infra/redis"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/jwt"
	"simple_bilibili/backend/internal/pkg/snowflake"
	"simple_bilibili/backend/internal/ws"
	"simple_bilibili/backend/migrations"
)

type App struct {
	Modules          Modules
	config           config.App
	ffmpeg           config.FFmpeg
	recommend        config.Recommend
	messaging        config.RocketMQ
	db               *sqlx.DB
	metrics          *metrics.Recorder
	redis            *redis.Client
	producer         *rocketmq.Producer
	behaviorProducer *rocketmq.Producer
	behavior         *mq.BehaviorPublisher
	tokens           *jwt.Manager
	logger           *slog.Logger
	hub              *ws.Hub
}

func Run(serve func(*App, context.Context) error) (err error) {
	path := flag.String("config", "configs/config.yaml", "YAML 配置文件路径")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app, err := New(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, app.Close())
	}()
	return serve(app, ctx)
}

func New(ctx context.Context, cfg config.Config) (*App, error) {
	ids, err := snowflake.New(cfg.App.NodeID)
	if err != nil {
		return nil, fmt.Errorf("初始化 Snowflake 节点: %w", err)
	}
	db, err := mysql.Connect(ctx, cfg.MySQL)
	if err != nil {
		return nil, err
	}
	if err := mysql.Migrate(ctx, cfg.MySQL, migrations.FS); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	client, err := redisinfra.Connect(ctx, cfg.Redis)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	objects, err := minio.Connect(ctx, cfg.MinIO)
	if err != nil {
		return nil, errors.Join(err, client.Close(), db.Close())
	}
	producer, err := rocketmq.NewProducer(ctx, cfg.RocketMQ, mq.VideoTranscodeProducerGroup)
	if err != nil {
		return nil, errors.Join(err, client.Close(), db.Close())
	}
	behaviorProducer, err := rocketmq.NewProducer(ctx, cfg.RocketMQ, mq.UserBehaviorProducerGroup)
	if err != nil {
		return nil, errors.Join(err, producer.Close(), client.Close(), db.Close())
	}
	tokens := jwt.New(cfg.JWT)
	appLogger := logger.New(cfg.App.Mode)
	behavior := mq.NewBehaviorPublisher(behaviorProducer, ids, appLogger)
	recorder := metrics.New(db)
	hub := ws.NewHub(recorder)
	return &App{
		Modules:          NewModules(db, client, objects, producer, behavior, tokens, ids, appLogger, hub, recorder, cfg.Upload, cfg.Social),
		config:           cfg.App,
		ffmpeg:           cfg.FFmpeg,
		recommend:        cfg.Recommend,
		messaging:        cfg.RocketMQ,
		db:               db,
		metrics:          recorder,
		redis:            client,
		producer:         producer,
		behaviorProducer: behaviorProducer,
		behavior:         behavior,
		tokens:           tokens,
		logger:           appLogger,
		hub:              hub,
	}, nil
}

func (a *App) Close() error {
	a.hub.Close()
	return errors.Join(a.behaviorProducer.Close(), a.producer.Close(), a.redis.Close(), a.db.Close())
}
