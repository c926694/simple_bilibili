package recommend

import (
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"simple_bilibili/backend/internal/middleware"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/response"
)

const maxFeedSize = 30
const maxExcludedIDs = 100

type Handler struct {
	service *Service
	logger  *slog.Logger
}

func NewHandler(service *Service, logger *slog.Logger) *Handler {
	return &Handler{service: service, logger: logger}
}

func (h *Handler) rankings(c *gin.Context) {
	limit, ok := readSize(c, "limit", "20", 100)
	if !ok {
		return
	}
	categoryID, err := strconv.ParseInt(c.DefaultQuery("category_id", "0"), 10, 32)
	if err != nil || categoryID < 0 {
		response.Fail(c, errcode.InvalidParams, "")
		return
	}
	items, err := h.service.Rankings(c.Request.Context(), int32(categoryID), limit)
	h.respond(c, items, err)
}

func (h *Handler) feed(c *gin.Context) {
	size, ok := readSize(c, "page_size", "12", maxFeedSize)
	if !ok {
		return
	}
	excluded, err := readExclusions(c.Query("exclude_ids"))
	if err != nil {
		h.respond(c, nil, err)
		return
	}
	items, err := h.service.Feed(c.Request.Context(), c.GetInt64(middleware.UserIDKey), size, excluded)
	h.respond(c, items, err)
}

func (h *Handler) related(c *gin.Context) {
	limit, ok := readSize(c, "limit", "8", 20)
	if !ok {
		return
	}
	items, err := h.service.Related(c.Request.Context(), c.Param("bvid"), c.GetInt64(middleware.UserIDKey), limit)
	h.respond(c, gin.H{"items": items}, err)
}

func (h *Handler) dislike(c *gin.Context) {
	err := h.service.Dislike(c.Request.Context(), c.GetInt64(middleware.UserIDKey), c.Param("bvid"))
	h.respond(c, gin.H{"disliked": true}, err)
}

func (h *Handler) banners(c *gin.Context) {
	items, err := h.service.Banners(c.Request.Context())
	h.respond(c, items, err)
}

func readSize(c *gin.Context, key, defaultSize string, maxSize int) (int, bool) {
	value, err := strconv.Atoi(c.DefaultQuery(key, defaultSize))
	if err != nil || value < 1 || value > maxSize {
		response.Fail(c, errcode.InvalidParams, "")
		return 0, false
	}
	return value, true
}

func readExclusions(raw string) (map[int64]bool, error) {
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > maxExcludedIDs {
		return nil, errcode.InvalidParams
	}
	ids := make(map[int64]bool, len(parts))
	for _, part := range parts {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			return nil, errcode.InvalidParams
		}
		ids[id] = true
	}
	return ids, nil
}

func (h *Handler) respond(c *gin.Context, data any, err error) {
	if err == nil {
		response.OK(c, data)
		return
	}
	var code errcode.Code
	if errors.As(err, &code) {
		response.Fail(c, code, "")
		return
	}
	h.logger.ErrorContext(c.Request.Context(), "处理推荐请求", "path", c.FullPath(), "error", err)
	response.Fail(c, errcode.InternalError, "")
}
