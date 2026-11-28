package middleware

import (
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"simple_bilibili/backend/internal/infra/metrics"
)

func HTTPMetrics(recorder *metrics.Recorder) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if recorder == nil || path == "/metrics" || path == "/healthz" || strings.HasPrefix(path, "/ws/") {
			c.Next()
			return
		}
		start := time.Now()
		recorder.HTTPStarted()
		defer func() {
			recorder.HTTPFinished(c.Request.Method, requestRoute(c), strconv.Itoa(requestCode(c)), time.Since(start))
		}()
		c.Next()
	}
}
