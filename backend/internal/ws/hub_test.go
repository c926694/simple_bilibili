package ws

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"simple_bilibili/backend/internal/infra/metrics"
)

func TestHubMetrics(t *testing.T) {
	recorder := metrics.New(nil)
	hub := NewHub(recorder)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.Serve(w, r, 7, 17)
	}))
	defer server.Close()
	defer hub.Close()

	conn, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	scrape := func() string {
		out := httptest.NewRecorder()
		recorder.Handler().ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return out.Body.String()
	}
	before := scrape()
	for _, line := range []string{"bilibili_ws_connections_active 1", "bilibili_ws_rooms_active 1"} {
		if !strings.Contains(before, line+"\n") {
			t.Errorf("连接建立后缺少 %q", line)
		}
	}
	if err := hub.BroadcastVideo(7, "danmaku", "测试弹幕"); err != nil {
		t.Fatal(err)
	}
	var item frame
	if err := conn.ReadJSON(&item); err != nil || item.Type != "danmaku" {
		t.Fatalf("收到的帧为 %+v，错误 %v", item, err)
	}
	hub.Close()
	after := scrape()
	for _, line := range []string{"bilibili_ws_connections_active 0", "bilibili_ws_rooms_active 0", "bilibili_ws_danmaku_broadcast_total 1"} {
		if !strings.Contains(after, line+"\n") {
			t.Errorf("连接关闭后缺少 %q", line)
		}
	}
}
