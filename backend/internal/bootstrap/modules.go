package bootstrap

import (
	"log/slog"

	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/config"
	"simple_bilibili/backend/internal/infra/metrics"
	"simple_bilibili/backend/internal/infra/minio"
	"simple_bilibili/backend/internal/infra/outbox"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/modules/comment"
	"simple_bilibili/backend/internal/modules/danmaku"
	"simple_bilibili/backend/internal/modules/interaction"
	"simple_bilibili/backend/internal/modules/recommend"
	"simple_bilibili/backend/internal/modules/social"
	"simple_bilibili/backend/internal/modules/upload"
	"simple_bilibili/backend/internal/modules/user"
	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/jwt"
	"simple_bilibili/backend/internal/pkg/snowflake"
	"simple_bilibili/backend/internal/ws"
)

type Modules struct {
	User        *user.Service
	Video       *video.Service
	Upload      *upload.Service
	Danmaku     *danmaku.Service
	Comment     *comment.Service
	Interaction *interaction.Service
	Social      *social.Service
	Recommend   *recommend.Service
}

func NewModules(db *sqlx.DB, client *redis.Client, objects *minio.Client, publisher *rocketmq.Producer, behavior *mq.BehaviorPublisher, tokens *jwt.Manager, ids *snowflake.Generator, logger *slog.Logger, hub *ws.Hub, recorder *metrics.Recorder, uploadCfg config.Upload, socialCfg config.Social) Modules {
	socialOutbox := outbox.NewStore(db)
	users := user.NewService(user.NewStore(db, client), objects, tokens, ids, logger)
	uploads := upload.NewService(upload.NewStore(db), objects, client, ids, logger, upload.CleanupConfig{
		Interval:  uploadCfg.CleanupInterval,
		ExpireAge: uploadCfg.TaskExpireAfter,
		BatchSize: uploadCfg.CleanupBatchSize,
	})
	videos := video.NewService(video.NewStore(db, client), users, uploads, objects, publisher, ids, logger, recorder, socialOutbox)
	comments := comment.NewService(users, videos, comment.NewStore(db), publisher, ids, logger, socialOutbox)

	return Modules{
		User:        users,
		Video:       videos,
		Upload:      uploads,
		Danmaku:     danmaku.NewService(videos, danmaku.NewStore(db, client), hub, publisher, ids, logger),
		Comment:     comments,
		Interaction: interaction.NewService(users, videos, interaction.NewStore(db, client), publisher, behavior, ids, logger, socialOutbox),
		Social:      social.NewService(users, videos, comments, social.NewStore(db, client), objects, publisher, ids, logger, socialCfg.FanoutThreshold, socialOutbox, hub),
		Recommend:   recommend.NewService(videos, recommend.NewStore(db, client), behavior, logger, recorder),
	}
}
