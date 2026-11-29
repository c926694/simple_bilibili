package social

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"simple_bilibili/backend/internal/middleware"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/response"
)

func RegisterPrivateRoutes(router *gin.Engine, api *gin.RouterGroup, h *Handler, auth gin.HandlerFunc) {
	group := api.Group("/private", auth)
	group.GET("/conversations", h.privateConversations)
	group.POST("/messages", h.sendPrivate)
	group.GET("/conversations/:id/messages", h.privateHistory)
	group.PUT("/conversations/:id/read", h.readPrivate)
	router.GET("/ws/private-messages", middleware.WebsocketCredentials, auth, func(c *gin.Context) {
		h.service.hub.Serve(c.Writer, c.Request, 0, viewer(c))
	})
}

func privatePageInput(c *gin.Context) (int64, int, bool) {
	size, err := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if err != nil || size < 1 || size > 50 {
		response.Fail(c, errcode.InvalidParams, "")
		return 0, 0, false
	}
	raw := c.Query("cursor")
	if raw == "" {
		return 0, size, true
	}
	cursor, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || cursor <= 0 {
		response.Fail(c, errcode.InvalidParams, "")
		return 0, 0, false
	}
	return cursor, size, true
}

func (h *Handler) privateConversations(c *gin.Context) {
	if cursor, size, ok := privatePageInput(c); ok {
		data, err := h.service.privateConversations(c.Request.Context(), viewer(c), cursor, size)
		h.respond(c, data, err)
	}
}

func (h *Handler) sendPrivate(c *gin.Context) {
	var input privateSend
	if err := c.ShouldBindJSON(&input); err != nil {
		response.Fail(c, errcode.InvalidParams, "")
		return
	}
	input.Content = strings.TrimSpace(input.Content)
	input.ClientID = strings.TrimSpace(input.ClientID)
	if input.RecipientID <= 0 || input.Content == "" || utf8.RuneCountInString(input.Content) > 1000 ||
		input.ClientID == "" || utf8.RuneCountInString(input.ClientID) > 64 {
		response.Fail(c, errcode.InvalidParams, "")
		return
	}
	data, err := h.service.sendPrivate(c.Request.Context(), viewer(c), input)
	h.respond(c, data, err)
}

func (h *Handler) privateHistory(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if cursor, size, ok := privatePageInput(c); ok {
		data, err := h.service.privateHistory(c.Request.Context(), viewer(c), id, cursor, size)
		h.respond(c, data, err)
	}
}

func (h *Handler) readPrivate(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var input struct {
		MessageID int64 `json:"last_read_message_id,string"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.MessageID <= 0 {
		response.Fail(c, errcode.InvalidParams, "")
		return
	}
	data, err := h.service.readPrivate(c.Request.Context(), viewer(c), id, input.MessageID)
	h.respond(c, data, err)
}
