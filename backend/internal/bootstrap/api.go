package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

	"simple_bilibili/backend/internal/infra/metrics"
	"simple_bilibili/backend/internal/middleware"
	"simple_bilibili/backend/internal/modules/comment"
	"simple_bilibili/backend/internal/modules/danmaku"
	"simple_bilibili/backend/internal/modules/interaction"
	"simple_bilibili/backend/internal/modules/recommend"
	"simple_bilibili/backend/internal/modules/social"
	"simple_bilibili/backend/internal/modules/upload"
	"simple_bilibili/backend/internal/modules/user"
	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/response"
)

func (a *App) RunAPI(ctx context.Context) error {
	gin.SetMode(a.config.Mode)
	listener, err := net.Listen("tcp", a.config.HTTPAddr)
	if err != nil {
		return fmt.Errorf("监听 HTTP 地址 %q: %w", a.config.HTTPAddr, err)
	}
	return a.serveAPI(ctx, listener)
}

func (a *App) serveAPI(ctx context.Context, listener net.Listener) (err error) {
	defer listener.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	group, runCtx := errgroup.WithContext(ctx)
	router, err := a.router()
	if err != nil {
		return err
	}
	transcoder, err := a.Modules.Video.StartConsumer(runCtx, a.messaging, a.ffmpeg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, transcoder.Close()) }()
	server := &http.Server{
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return runCtx },
	}

	group.Go(func() error {
		defer cancel()
		return httpServeError(server.Serve(listener))
	})
	group.Go(func() error { a.hub.Run(runCtx); return nil })
	group.Go(func() error { return a.Modules.Danmaku.RunPersistence(runCtx, a.messaging, a.metrics) })
	group.Go(func() error { return a.Modules.Video.RunStatSync(runCtx, a.messaging) })
	group.Go(func() error { return a.Modules.Interaction.Run(runCtx, a.messaging, a.metrics) })
	group.Go(func() error { return a.Modules.Comment.Run(runCtx) })
	group.Go(func() error { return a.Modules.Social.Run(runCtx, a.messaging, a.metrics) })
	group.Go(func() error { a.behavior.Run(runCtx); return nil })
	group.Go(func() error { return a.Modules.Recommend.RunBehavior(runCtx, a.messaging) })
	group.Go(func() error {
		a.Modules.Recommend.RunRefresh(runCtx, a.recommend.HotRefreshInterval)
		return nil
	})
	group.Go(func() error { return a.Modules.Upload.RunCleanup(runCtx, a.Modules.Video.ReferencedRawKeys) })
	a.logger.Info("API 已启动", "addr", listener.Addr().String())

	group.Go(func() error {
		<-runCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.config.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return errors.Join(fmt.Errorf("关闭 HTTP 服务: %w", err), server.Close())
		}
		return nil
	})
	return group.Wait()
}

func (a *App) router() (*gin.Engine, error) {
	router := newRouter(a.metrics, a.logger)
	if err := router.SetTrustedProxies(a.config.TrustedProxies); err != nil {
		return nil, fmt.Errorf("配置可信代理: %w", err)
	}
	api := router.Group("/api/v1")
	checkin := a.Modules.Interaction.EnsureDailyCheckin
	auth := middleware.Authenticate(a.tokens, a.Modules.User.AccessRevoked, a.logger)
	optionalAuth := middleware.AuthenticateOptional(a.tokens, a.Modules.User.AccessRevoked, a.logger)
	writeLimit := middleware.RateLimitByUser(a.redis, a.logger, "interaction-write", 30, 10*time.Second)
	user.RegisterRoutes(api, user.NewHandler(a.Modules.User, a.logger, checkin), auth,
		middleware.RateLimit(a.redis, a.logger, "register", 5, time.Minute),
		middleware.RateLimit(a.redis, a.logger, "login", 20, time.Minute),
	)
	upload.RegisterRoutes(api, upload.NewHandler(a.Modules.Upload, a.logger), auth,
		middleware.RateLimitByUser(a.redis, a.logger, "upload-init", 30, time.Minute))
	video.RegisterRoutes(api, video.NewHandler(a.Modules.Video, a.logger), auth, optionalAuth,
		middleware.RateLimit(a.redis, a.logger, "video-search", 30, 10*time.Second))
	danmaku.RegisterRoutes(router, danmaku.NewHandler(a.Modules.Danmaku, a.logger), auth, optionalAuth,
		middleware.RateLimitByUser(a.redis, a.logger, "danmaku", 3, 5*time.Second))
	interaction.RegisterRoutes(api, interaction.NewHandler(a.Modules.Interaction, a.logger), auth, optionalAuth, writeLimit)
	comment.RegisterRoutes(api, comment.NewHandler(a.Modules.Comment, a.logger), auth, optionalAuth,
		middleware.RateLimitByUser(a.redis, a.logger, "comment", 3, 10*time.Second))
	social.RegisterRoutes(api, social.NewHandler(a.Modules.Social, a.logger), auth, optionalAuth,
		middleware.RateLimitByUser(a.redis, a.logger, "dynamic", 3, 10*time.Second), writeLimit)
	recommend.RegisterRoutes(api, recommend.NewHandler(a.Modules.Recommend, a.logger), auth, optionalAuth)
	return router, nil
}

func newRouter(recorder *metrics.Recorder, logger *slog.Logger) *gin.Engine {
	router := gin.New()
	// 路径末尾的斜杠需要按未匹配路由处理，确保响应仍为 HTTP 200。
	router.RedirectTrailingSlash = false
	router.HandleMethodNotAllowed = true
	// 将统计放在异常恢复外层，以读取恢复产生的业务状态码。
	router.Use(middleware.TraceID, middleware.HTTPMetrics(recorder), middleware.AccessLog(logger))
	router.Use(gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, value any) {
		logger.ErrorContext(c.Request.Context(), "HTTP 请求发生异常", "method", c.Request.Method,
			"route", c.FullPath(), "panic", fmt.Sprint(value), "stack", string(debug.Stack()))
		if c.Writer.Written() {
			c.Abort()
			return
		}
		response.Fail(c, errcode.InternalError, "")
	}))

	router.NoRoute(func(c *gin.Context) {
		response.Fail(c, errcode.NotFound, "")
	})
	router.NoMethod(func(c *gin.Context) {
		response.Fail(c, errcode.NotFound, "请求方法不允许")
	})
	router.GET("/healthz", func(c *gin.Context) {
		response.OK(c, gin.H{"status": "ok"})
	})
	router.GET("/metrics", gin.WrapH(recorder.Handler()))
	return router
}

func httpServeError(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("运行 HTTP 服务: %w", err)
}
