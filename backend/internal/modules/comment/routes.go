package comment

import "github.com/gin-gonic/gin"

func RegisterRoutes(api *gin.RouterGroup, h *Handler, auth, optionalAuth, limit gin.HandlerFunc) {
	api.GET("/videos/:bvid/comments", optionalAuth, h.list)
	api.POST("/videos/:bvid/comments", auth, limit, h.create)
	group := api.Group("/comments/:id")
	group.GET("/replies", optionalAuth, h.replies)
	group.DELETE("", auth, h.remove)
	group.POST("/reaction", auth, h.react)
	group.POST("/pin", auth, h.pin(true))
	group.DELETE("/pin", auth, h.pin(false))
}
