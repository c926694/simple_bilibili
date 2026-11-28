package middleware

import (
	"crypto/rand"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"simple_bilibili/backend/internal/infra/rocketmq"
)

const requestIDHeader = "X-Request-ID"

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func TraceID(c *gin.Context) {
	id := strings.TrimSpace(c.GetHeader(requestIDHeader))
	if !requestIDPattern.MatchString(id) {
		id = rand.Text()
	}
	c.Request = c.Request.WithContext(rocketmq.WithTraceID(c.Request.Context(), id))
	c.Header(requestIDHeader, id)
	c.Next()
}
