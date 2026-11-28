package interaction

import "github.com/gin-gonic/gin"

func RegisterRoutes(api *gin.RouterGroup, h *Handler, auth, optionalAuth, writeLimit gin.HandlerFunc) {
	videos := api.Group("/videos/:bvid")
	videos.GET("/interaction", auth, h.state)
	videos.POST("/like", auth, writeLimit, h.like(true))
	videos.DELETE("/like", auth, writeLimit, h.like(false))
	videos.POST("/coin", auth, writeLimit, h.coin)
	videos.POST("/triple", auth, writeLimit, h.triple)
	videos.POST("/share", optionalAuth, h.share)
	videos.POST("/play", optionalAuth, h.play)
	videos.PUT("/favorites", auth, writeLimit, h.setFavorites)
	videos.POST("/progress", auth, h.progress)
	folders := api.Group("/favorite-folders")
	folders.GET("", optionalAuth, h.folders)
	folders.POST("", auth, writeLimit, h.createFolder)
	folders.PUT("/:id", auth, writeLimit, h.editFolder)
	folders.DELETE("/:id", auth, writeLimit, h.deleteFolder)
	folders.GET("/:id/videos", optionalAuth, h.folderVideos)
	api.GET("/history", auth, h.history)
	api.DELETE("/history", auth, h.deleteHistory)
	api.DELETE("/history/:bvid", auth, h.deleteHistory)
	api.GET("/users/me/checkin", auth, h.checkinStatus)
	api.POST("/users/me/checkin", auth, h.checkinStatus)
}
