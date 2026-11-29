package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

	"simple_bilibili/backend/internal/infra/logger"
	"simple_bilibili/backend/internal/infra/metrics"
	"simple_bilibili/backend/internal/pkg/response"
)

func TestRouterResponses(t *testing.T) {
	var logs bytes.Buffer
	router := newRouter(metrics.New(nil), slog.New(logger.NewHandler(&logs, nil)))
	router.GET("/panic", func(c *gin.Context) {
		panic("触发异常恢复")
	})
	router.GET("/panic-after-response", func(c *gin.Context) {
		response.OK(c, nil)
		panic("响应发送后触发异常恢复")
	})

	tests := []struct {
		name   string
		method string
		path   string
		code   int
		data   any
		msg    string
	}{
		{
			name: "健康检查", method: http.MethodGet, path: "/healthz",
			code: 0, data: map[string]any{"status": "ok"}, msg: "ok",
		},
		{
			name: "路由不存在", method: http.MethodGet, path: "/missing",
			code: 10004, msg: "资源或接口不存在",
		},
		{
			name: "路径包含末尾斜杠", method: http.MethodGet, path: "/healthz/",
			code: 10004, msg: "资源或接口不存在",
		},
		{
			name: "请求方法不允许", method: http.MethodPost, path: "/healthz",
			code: 10004, msg: "请求方法不允许",
		},
		{
			name: "异常恢复", method: http.MethodGet, path: "/panic",
			code: 10500, msg: "服务内部错误",
		},
		{
			name: "响应发送后的异常恢复", method: http.MethodGet, path: "/panic-after-response",
			code: 0, msg: "ok",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(tt.method, tt.path, nil)
			if tt.path == "/panic" {
				req.Header.Set("X-Request-ID", "recovery-1")
			}
			router.ServeHTTP(recorder, req)

			if recorder.Code != http.StatusOK {
				t.Fatalf("HTTP 状态码为 %d，期望 %d", recorder.Code, http.StatusOK)
			}
			var got map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
				t.Fatalf("解析响应 JSON: %v", err)
			}
			want := map[string]any{"code": float64(tt.code), "data": tt.data, "msg": tt.msg}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("响应为 %v，期望 %v", got, want)
			}
		})
	}
	scrape := httptest.NewRecorder()
	router.ServeHTTP(scrape, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if scrape.Code != http.StatusOK || !strings.Contains(scrape.Body.String(), `bilibili_http_requests_total{code="10500",method="GET",route="/panic"} 1`) {
		t.Fatal("/metrics 未记录异常恢复产生的业务状态码")
	}
	var recovery, access bool
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		if entry["trace_id"] == "recovery-1" {
			recovery = recovery || entry["level"] == "ERROR" && entry["route"] == "/panic"
			access = access || entry["msg"] == "HTTP 请求" && entry["code"] == float64(10500)
		}
	}
	if !recovery || !access {
		t.Fatal("异常恢复和访问日志应共用请求标识")
	}
}

func TestWorkerRouterResponses(t *testing.T) {
	router := workerRouter(metrics.New(nil))

	health := httptest.NewRecorder()
	router.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("Worker /healthz 状态码为 %d，期望 %d", health.Code, http.StatusOK)
	}
	var got map[string]any
	if err := json.Unmarshal(health.Body.Bytes(), &got); err != nil {
		t.Fatalf("解析 Worker 健康检查 JSON: %v", err)
	}
	want := map[string]any{"code": float64(0), "data": map[string]any{"status": "ok"}, "msg": "ok"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Worker /healthz 响应为 %v，期望 %v", got, want)
	}

	scrape := httptest.NewRecorder()
	router.ServeHTTP(scrape, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if scrape.Code != http.StatusOK || !strings.Contains(scrape.Body.String(), "go_goroutines") {
		t.Fatal("Worker /metrics 应输出 Prometheus 运行时指标")
	}

	missing := httptest.NewRecorder()
	router.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/videos", nil))
	if missing.Code != http.StatusOK || !strings.Contains(missing.Body.String(), `"code":10004`) {
		t.Fatalf("Worker 管理端口不应暴露业务路由，收到: %d %s", missing.Code, missing.Body.String())
	}
}

func (a *App) serveAPIAndWorker(ctx context.Context, listener net.Listener) error {
	group, runCtx := errgroup.WithContext(ctx)
	group.Go(func() error { return a.serveAPI(runCtx, listener) })
	group.Go(func() error { return a.serveWorker(runCtx, nil) })
	return group.Wait()
}
