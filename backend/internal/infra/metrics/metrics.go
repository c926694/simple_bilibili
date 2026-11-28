package metrics

import (
	"net/http"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	TranscodeSuccess = "success"
	TranscodeRetry   = "retry"
	TranscodeFailed  = "failed"
)

type Recorder struct {
	registry            *prometheus.Registry
	httpRequests        *prometheus.CounterVec
	httpDuration        *prometheus.HistogramVec
	httpInFlight        prometheus.Gauge
	wsConnections       prometheus.Gauge
	wsRooms             prometheus.Gauge
	wsDanmakuBroadcasts prometheus.Counter
	wsDroppedClients    prometheus.Counter
	transcodeInFlight   prometheus.Gauge
	transcodeDuration   prometheus.Histogram
	transcodeTotal      *prometheus.CounterVec
	mqConsumeTotal      *prometheus.CounterVec
	mqConsumeDuration   *prometheus.HistogramVec
	hotRefreshDuration  prometheus.Histogram
	hotRefreshTotal     *prometheus.CounterVec
	cacheLookups        *prometheus.CounterVec
}

func New(db *sqlx.DB) *Recorder {
	recorder := &Recorder{
		registry: prometheus.NewRegistry(),
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bilibili_http_requests_total", Help: "完成的 HTTP 请求数。",
		}, []string{"method", "route", "code"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "bilibili_http_request_duration_seconds", Help: "HTTP 请求处理耗时。", Buckets: prometheus.DefBuckets,
		}, []string{"method", "route"}),
		httpInFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "bilibili_http_requests_in_flight", Help: "正在处理的 HTTP 请求数。",
		}),
		wsConnections: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "bilibili_ws_connections_active", Help: "当前 WebSocket 连接数。",
		}),
		wsRooms: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "bilibili_ws_rooms_active", Help: "当前 WebSocket 房间数。",
		}),
		wsDanmakuBroadcasts: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "bilibili_ws_danmaku_broadcast_total", Help: "弹幕广播调用次数。",
		}),
		wsDroppedClients: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "bilibili_ws_dropped_clients_total", Help: "因发送队列已满被移除的 WebSocket 连接数。",
		}),
		transcodeInFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "bilibili_video_transcode_in_flight", Help: "已领取且正在处理的转码任务数。",
		}),
		transcodeDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "bilibili_video_transcode_duration_seconds", Help: "从领取到结束的单次转码耗时。",
			Buckets: []float64{1, 3, 5, 10, 30, 60, 120, 300, 600},
		}),
		transcodeTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bilibili_video_transcode_total", Help: "各结果对应的转码尝试次数。",
		}, []string{"result"}),
		mqConsumeTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bilibili_mq_consume_total", Help: "按处理结果统计的 RocketMQ 消息数，包含重试。",
		}, []string{"topic", "group", "result"}),
		mqConsumeDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "bilibili_mq_consume_duration_seconds", Help: "单次 RocketMQ 消息处理耗时，拉取消费按批次记录。",
		}, []string{"topic", "group"}),
		hotRefreshDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "bilibili_recommend_hot_refresh_duration_seconds", Help: "视频热度和排行榜的刷新耗时。",
		}),
		hotRefreshTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bilibili_recommend_hot_refresh_total", Help: "各结果对应的视频热度刷新次数。",
		}, []string{"result"}),
		cacheLookups: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bilibili_cache_lookup_total", Help: "缓存的命中与未命中次数。",
		}, []string{"cache", "result"}),
	}
	recorder.registry.MustRegister(
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		recorder.httpRequests, recorder.httpDuration, recorder.httpInFlight,
		recorder.wsConnections, recorder.wsRooms, recorder.wsDanmakuBroadcasts, recorder.wsDroppedClients,
		recorder.transcodeInFlight, recorder.transcodeDuration, recorder.transcodeTotal,
		recorder.mqConsumeTotal, recorder.mqConsumeDuration, recorder.hotRefreshDuration, recorder.hotRefreshTotal,
		recorder.cacheLookups,
	)
	if db != nil {
		recorder.registry.MustRegister(collectors.NewDBStatsCollector(db.DB, "simple_bilibili"))
	}
	return recorder
}

func (r *Recorder) Handler() http.Handler {
	if r == nil {
		return http.NotFoundHandler()
	}
	return promhttp.HandlerFor(r.registry, promhttp.HandlerOpts{})
}

func (r *Recorder) HTTPStarted() {
	if r != nil {
		r.httpInFlight.Inc()
	}
}

func (r *Recorder) HTTPFinished(method, route, code string, elapsed time.Duration) {
	if r != nil {
		r.httpInFlight.Dec()
		r.httpRequests.WithLabelValues(method, route, code).Inc()
		r.httpDuration.WithLabelValues(method, route).Observe(elapsed.Seconds())
	}
}

func (r *Recorder) AddWSConnections(delta int) {
	if r != nil {
		r.wsConnections.Add(float64(delta))
	}
}

func (r *Recorder) AddWSRooms(delta int) {
	if r != nil {
		r.wsRooms.Add(float64(delta))
	}
}

func (r *Recorder) DanmakuBroadcast() {
	if r != nil {
		r.wsDanmakuBroadcasts.Inc()
	}
}

func (r *Recorder) WSDroppedClient() {
	if r != nil {
		r.wsDroppedClients.Inc()
	}
}

func (r *Recorder) TranscodeStarted() {
	if r != nil {
		r.transcodeInFlight.Inc()
	}
}

func (r *Recorder) TranscodeFinished(result string, elapsed time.Duration) {
	if r != nil {
		r.transcodeInFlight.Dec()
		r.transcodeDuration.Observe(elapsed.Seconds())
		r.transcodeTotal.WithLabelValues(result).Inc()
	}
}

func (r *Recorder) RecordMQConsume(topic, group string, count int, elapsed time.Duration, err error) {
	if r != nil {
		r.mqConsumeTotal.WithLabelValues(topic, group, outcome(err)).Add(float64(count))
		r.mqConsumeDuration.WithLabelValues(topic, group).Observe(elapsed.Seconds())
	}
}

func (r *Recorder) RecordHotRefresh(elapsed time.Duration, err error) {
	if r != nil {
		r.hotRefreshDuration.Observe(elapsed.Seconds())
		r.hotRefreshTotal.WithLabelValues(outcome(err)).Inc()
	}
}

func (r *Recorder) RecordCacheLookup(cache string, hit bool) {
	r.AddCacheLookups(cache, hit, 1)
}

func (r *Recorder) AddCacheLookups(cache string, hit bool, count int) {
	if r == nil || count == 0 {
		return
	}
	result := "miss"
	if hit {
		result = "hit"
	}
	r.cacheLookups.WithLabelValues(cache, result).Add(float64(count))
}

func outcome(err error) string {
	if err != nil {
		return "error"
	}
	return "success"
}
