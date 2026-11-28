package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"simple_bilibili/backend/internal/infra/logger"
	"simple_bilibili/backend/internal/infra/rocketmq"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/response"
)

func TestTraceID(t *testing.T) {
	router := gin.New()
	router.Use(TraceID)
	router.GET("/trace", func(c *gin.Context) {
		c.String(http.StatusOK, rocketmq.TraceIDFromContext(c.Request.Context()))
	})
	for _, input := range []string{" Req-1.a_B ", "", strings.Repeat("a", 65), "illegal/value", "测试"} {
		req := httptest.NewRequest(http.MethodGet, "/trace", nil)
		req.Header.Set(requestIDHeader, input)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		id := out.Header().Get(requestIDHeader)
		if !requestIDPattern.MatchString(id) || out.Body.String() != id {
			t.Fatalf("响应和上下文的请求标识不符 %q、%q", id, out.Body.String())
		}
		if input == " Req-1.a_B " && id != "Req-1.a_B" {
			t.Fatalf("合法请求标识变为 %q", id)
		}
		if !requestIDPattern.MatchString(strings.TrimSpace(input)) && id == strings.TrimSpace(input) {
			t.Fatalf("请求沿用了无效标识 %q", id)
		}
	}
}

func TestAccessLog(t *testing.T) {
	var logs bytes.Buffer
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	router.Use(TraceID, AccessLog(slog.New(logger.NewHandler(&logs, nil))))
	router.GET("/videos/:bvid", func(c *gin.Context) { response.Fail(c, errcode.InvalidParams, "") })
	for _, path := range []string{"/metrics", "/healthz"} {
		router.GET(path, func(c *gin.Context) { c.Status(http.StatusOK) })
		serveMetricsRequest(router, path)
	}
	req := httptest.NewRequest(http.MethodGet, "/videos/BV123", nil)
	req.Header.Set(requestIDHeader, "access-1")
	req.RemoteAddr = "192.0.2.1:1234"
	router.ServeHTTP(httptest.NewRecorder(), req)
	var record map[string]any
	if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	latency, ok := record["latency_ms"].(float64)
	if record["msg"] != "HTTP 请求" || record["method"] != "GET" || record["route"] != "/videos/:bvid" ||
		record["code"] != float64(errcode.InvalidParams) || record["trace_id"] != "access-1" ||
		record["client_ip"] != "192.0.2.1" || !ok || latency < 0 {
		t.Fatalf("访问日志为 %v", record)
	}
}
