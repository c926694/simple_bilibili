package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"
)

type httpAPI struct {
	base   string
	client *http.Client
}

func (a httpAPI) call(ctx context.Context, method, path, access, ip string, input, output any) error {
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	if ip != "" {
		req.Header.Set("X-Forwarded-For", ip)
	}
	res, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var reply struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
		Msg  string          `json:"msg"`
	}
	if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
		return fmt.Errorf("%s %s HTTP %d: %w", method, path, res.StatusCode, err)
	}
	if reply.Code == nil {
		return fmt.Errorf("%s %s HTTP %d 缺少业务状态码", method, path, res.StatusCode)
	}
	if res.StatusCode != http.StatusOK || *reply.Code != 0 {
		return fmt.Errorf("%s %s HTTP %d 业务状态码 %d: %s", method, path, res.StatusCode, *reply.Code, reply.Msg)
	}
	if output != nil {
		return json.Unmarshal(reply.Data, output)
	}
	return nil
}

type loadMetrics struct {
	Event       string   `json:"event"`
	Scene       string   `json:"scene"`
	Total       int      `json:"total"`
	OK          int      `json:"ok"`
	Fail        int      `json:"fail"`
	Concurrency int      `json:"concurrency"`
	Elapsed     float64  `json:"elapsed"`
	QPS         float64  `json:"QPS"`
	Avg         float64  `json:"avg"`
	P50         float64  `json:"P50"`
	P95         float64  `json:"P95"`
	P99         float64  `json:"P99"`
	Max         float64  `json:"Max"`
	Errors      []string `json:"errors,omitempty"`
}

type loadTiming struct {
	start time.Time
	end   time.Time
}

func (s *suite) load(ctx context.Context, scene string, total, concurrency int, work func(worker, index int) error) (loadTiming, error) {
	type requestResult struct {
		duration time.Duration
		err      error
	}
	results := make([]requestResult, total)
	var workers sync.WaitGroup
	start := make(chan struct{})
	for worker := range concurrency {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			for index := worker; index < total; index += concurrency {
				begin := time.Now()
				err := ctx.Err()
				if err == nil {
					err = work(worker, index)
				}
				results[index] = requestResult{time.Since(begin), err}
			}
		}()
	}
	timing := loadTiming{start: time.Now()}
	close(start)
	workers.Wait()
	timing.end = time.Now()

	durations := make([]time.Duration, 0, total)
	metrics := loadMetrics{Event: "http", Scene: scene, Total: total, Concurrency: concurrency,
		Elapsed: timing.end.Sub(timing.start).Seconds()}
	var sum time.Duration
	for index, result := range results {
		if result.err != nil {
			metrics.Fail++
			if len(metrics.Errors) < 5 {
				metrics.Errors = append(metrics.Errors, fmt.Sprintf("请求 %d: %v", index+1, result.err))
			}
		}
		sum += result.duration
		durations = append(durations, result.duration)
	}
	slices.Sort(durations)
	metrics.OK = total - metrics.Fail
	metrics.QPS = round(float64(total) / metrics.Elapsed)
	metrics.Elapsed = round(metrics.Elapsed)
	metrics.Avg = milliseconds(sum / time.Duration(total))
	metrics.P50 = percentile(durations, 0.50)
	metrics.P95 = percentile(durations, 0.95)
	metrics.P99 = percentile(durations, 0.99)
	metrics.Max = milliseconds(durations[len(durations)-1])
	if err := s.report.Encode(metrics); err != nil {
		return timing, err
	}
	if metrics.Fail != 0 {
		return timing, fmt.Errorf("%s 有 %d 个请求失败: %v", scene, metrics.Fail, metrics.Errors)
	}
	return timing, nil
}

func percentile(sorted []time.Duration, fraction float64) float64 {
	return milliseconds(sorted[int(math.Ceil(float64(len(sorted))*fraction))-1])
}

func milliseconds(d time.Duration) float64 { return round(float64(d) / float64(time.Millisecond)) }
func round(value float64) float64          { return math.Round(value*1000) / 1000 }

func waitFor(ctx context.Context, timeout time.Duration, label string, ready func() (bool, error)) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		ok, err := ready()
		if err != nil || ok {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("等待 %s 超过 %s", label, timeout)
		case <-ticker.C:
		}
	}
}

func (s *suite) count(ctx context.Context, query string, args ...any) (int, error) {
	var count int
	err := s.db.GetContext(ctx, &count, query, args...)
	return count, err
}

func (s *suite) expectCount(ctx context.Context, expected int, query string, args ...any) error {
	count, err := s.count(ctx, query, args...)
	if err != nil {
		return err
	}
	return verify(count == expected, "查询 %q 得到 %d，期望 %d", query, count, expected)
}

func (s *suite) awaitCount(ctx context.Context, label string, expected int, query string, args ...any) error {
	var observed int
	err := waitFor(ctx, 90*time.Second, label, func() (bool, error) {
		var err error
		observed, err = s.count(ctx, query, args...)
		if err != nil {
			return false, err
		}
		if observed > expected {
			return false, fmt.Errorf("%s 得到 %d，期望 %d", label, observed, expected)
		}
		return observed == expected, nil
	})
	if err != nil {
		return fmt.Errorf("%s 当前 %d，期望 %d: %w", label, observed, expected, err)
	}
	return nil
}

func verify(ok bool, message string, args ...any) error {
	if !ok {
		return fmt.Errorf(message, args...)
	}
	return nil
}

func (s *suite) assertion(scene string, counts map[string]int, err error) error {
	row := map[string]any{"event": "assertion", "scene": scene, "passed": err == nil, "counts": counts}
	if err != nil {
		row["error"] = err.Error()
	}
	return errors.Join(err, s.report.Encode(row))
}

func (s *suite) async(scene string, timing loadTiming, finished time.Time, rows int) error {
	duration := finished.Sub(timing.start)
	return s.report.Encode(map[string]any{
		"event": "async", "scene": scene, "end_to_end_s": round(duration.Seconds()),
		"after_http_s": round(max(0, finished.Sub(timing.end).Seconds())),
		"rows":         rows, "rows_per_s": round(float64(rows) / duration.Seconds()),
	})
}
