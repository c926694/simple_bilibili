package middleware

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"simple_bilibili/backend/internal/pkg/response"
)

func AccessLog(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if path == "/metrics" || path == "/healthz" {
			c.Next()
			return
		}
		start := time.Now()
		defer func() {
			logger.InfoContext(c.Request.Context(), "HTTP 请求", "method", c.Request.Method,
				"route", requestRoute(c), "code", requestCode(c),
				"latency_ms", float64(time.Since(start))/float64(time.Millisecond), "client_ip", c.ClientIP())
		}()
		c.Next()
	}
}

func requestRoute(c *gin.Context) string {
	if route := c.FullPath(); route != "" {
		return route
	}
	return "unmatched"
}

func requestCode(c *gin.Context) int {
	if value, exists := c.Get(response.BizCodeKey); exists {
		if code, ok := value.(int); ok {
			return code
		}
	}
	return c.Writer.Status()
}
