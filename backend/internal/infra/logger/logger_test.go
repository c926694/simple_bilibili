package logger

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	"simple_bilibili/backend/internal/infra/rocketmq"
)

func TestHandlerTraceID(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(NewHandler(&out, nil)).With("module", "video")
	log.InfoContext(rocketmq.WithTraceID(t.Context(), "video-request-1"), "测试日志")
	log.InfoContext(t.Context(), "后台日志")
	decoder := json.NewDecoder(&out)
	var traced, background map[string]any
	if err := decoder.Decode(&traced); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&background); err != nil {
		t.Fatal(err)
	}
	if traced["trace_id"] != "video-request-1" || traced["module"] != "video" {
		t.Fatalf("请求日志为 %v", traced)
	}
	if _, exists := background["trace_id"]; exists {
		t.Fatalf("后台日志为 %v", background)
	}
}
