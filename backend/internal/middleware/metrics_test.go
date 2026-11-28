package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"simple_bilibili/backend/internal/infra/metrics"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/response"
)

func TestHTTPMetrics(t *testing.T) {
	recorder := metrics.New(nil)
	router := gin.New()
	router.Use(HTTPMetrics(recorder))
	router.GET("/metrics", gin.WrapH(recorder.Handler()))
	router.GET("/healthz", func(c *gin.Context) { response.OK(c, nil) })
	var duringWS string
	router.GET("/ws/videos/:bvid", func(c *gin.Context) {
		duringWS = serveMetricsRequest(router, "/metrics").Body.String()
		c.Status(http.StatusSwitchingProtocols)
	})
	router.GET("/raw", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.NoRoute(func(c *gin.Context) { response.Fail(c, errcode.NotFound, "") })
	var during string
	router.GET("/videos/:bvid", func(c *gin.Context) {
		if c.Param("bvid") == "BV123" {
			during = serveMetricsRequest(router, "/metrics").Body.String()
			response.OK(c, nil)
			return
		}
		response.Fail(c, errcode.InvalidParams, "")
	})
	for _, path := range []string{"/videos/BV123", "/videos/BV456", "/missing/BV789", "/raw", "/healthz", "/ws/videos/BV000", "/ws/missing/BV111"} {
		serveMetricsRequest(router, path)
	}
	result := serveMetricsRequest(router, "/metrics")
	if result.Code != http.StatusOK {
		t.Fatalf("/metrics 返回 HTTP %d", result.Code)
	}
	if !strings.Contains(during, "bilibili_http_requests_in_flight 1\n") {
		t.Fatal("请求处理期间未记录正确的 HTTP 在途数量")
	}
	if !strings.Contains(duringWS, "bilibili_http_requests_in_flight 0\n") {
		t.Fatal("WebSocket 请求被计入 HTTP 在途数量")
	}
	body := result.Body.String()
	for _, line := range []string{
		`bilibili_http_requests_total{code="0",method="GET",route="/videos/:bvid"} 1`,
		`bilibili_http_requests_total{code="10001",method="GET",route="/videos/:bvid"} 1`,
		`bilibili_http_requests_total{code="10004",method="GET",route="unmatched"} 1`,
		`bilibili_http_requests_total{code="204",method="GET",route="/raw"} 1`,
		`bilibili_http_request_duration_seconds_count{method="GET",route="/videos/:bvid"} 2`,
		"bilibili_http_requests_in_flight 0",
	} {
		if !strings.Contains(body, line+"\n") {
			t.Errorf("指标输出缺少 %q", line)
		}
	}
	for _, blocked := range []string{`route="/metrics"`, `route="/healthz"`, `route="/ws/videos/:bvid"`, "BV123", "BV456", "BV789", "BV000", "BV111"} {
		if strings.Contains(body, blocked) {
			t.Errorf("指标输出包含 %q", blocked)
		}
	}
}

func serveMetricsRequest(router http.Handler, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}
