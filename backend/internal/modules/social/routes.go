package social

import "github.com/gin-gonic/gin"

func RegisterRoutes(group *gin.RouterGroup, h *Handler, auth, optionalAuth, limit, writeLimit gin.HandlerFunc) {
	group.POST("/users/:id/follow", auth, writeLimit, h.follow(true))
	group.DELETE("/users/:id/follow", auth, writeLimit, h.follow(false))
	group.GET("/users/:id/follow-status", optionalAuth, h.followStatus)
	group.GET("/users/:id/following", optionalAuth, h.followList(false))
	group.GET("/users/:id/followers", optionalAuth, h.followList(true))
	group.GET("/users/:id/dynamics", optionalAuth, h.userDynamics)
	group.POST("/dynamics", auth, limit, h.createDynamic)
	group.DELETE("/dynamics/:id", auth, h.deleteDynamic)
	group.GET("/dynamics/feed", auth, h.feed)
	group.GET("/notifications/unread-count", auth, h.unread)
	group.GET("/notifications", auth, h.notifications)
	group.POST("/notifications/read", auth, h.read)
}
