package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

	"simple_bilibili/backend/internal/infra/metrics"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/response"
)

func (a *App) RunWorker(ctx context.Context) error {
	gin.SetMode(a.config.Mode)
	listener, err := net.Listen("tcp", a.config.WorkerHTTPAddr)
	if err != nil {
		return fmt.Errorf("监听 Worker 管理地址 %q: %w", a.config.WorkerHTTPAddr, err)
	}
	return a.serveWorker(ctx, listener)
}

func (a *App) serveWorker(ctx context.Context, listener net.Listener) (err error) {
	if listener != nil {
		defer listener.Close()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	group, runCtx := errgroup.WithContext(ctx)

	transcoder, err := a.Modules.Video.StartConsumer(runCtx, a.messaging, a.ffmpeg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, transcoder.Close()) }()

	group.Go(func() error { return a.Modules.Danmaku.RunPersistence(runCtx, a.messaging, a.metrics) })
	group.Go(func() error { return a.Modules.Video.RunStatSync(runCtx, a.messaging) })
	group.Go(func() error { return a.Modules.Video.RunPublication(runCtx, a.messaging) })
	group.Go(func() error { return a.Modules.Video.RunCacheChanges(runCtx, a.messaging) })
	group.Go(func() error { return a.Modules.Interaction.Run(runCtx, a.messaging, a.metrics) })
	group.Go(func() error { return a.Modules.Comment.Run(runCtx) })
	group.Go(func() error { return a.Modules.Social.Run(runCtx, a.messaging, a.metrics) })
	group.Go(func() error { return a.Modules.Recommend.RunBehavior(runCtx, a.messaging) })
	group.Go(func() error {
		a.Modules.Recommend.RunRefresh(runCtx, a.recommend.HotRefreshInterval)
		return nil
	})
	group.Go(func() error { return a.Modules.Upload.RunCleanup(runCtx, a.Modules.Video.ReferencedRawKeys) })

	addr := ""
	if listener != nil {
		addr = listener.Addr().String()
		server := &http.Server{
			Handler:           workerRouter(a.metrics),
			ReadHeaderTimeout: 5 * time.Second,
			BaseContext:       func(net.Listener) context.Context { return runCtx },
		}
		group.Go(func() error {
			defer cancel()
			return httpServeError(server.Serve(listener))
		})
		group.Go(func() error {
			<-runCtx.Done()
			shutdownCtx, stop := context.WithTimeout(context.Background(), a.config.ShutdownTimeout)
			defer stop()
			if err := server.Shutdown(shutdownCtx); err != nil {
				return errors.Join(fmt.Errorf("关闭 Worker 管理服务: %w", err), server.Close())
			}
			return nil
		})
	}

	a.logger.Info("Worker 已启动", "addr", addr)
	waitErr := group.Wait()
	a.logger.Info("Worker 已停止")
	return waitErr
}

func workerRouter(recorder *metrics.Recorder) *gin.Engine {
	router := gin.New()
	router.RedirectTrailingSlash = false
	router.HandleMethodNotAllowed = true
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
