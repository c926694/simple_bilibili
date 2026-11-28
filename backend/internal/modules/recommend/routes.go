package recommend

import "github.com/gin-gonic/gin"

func RegisterRoutes(group *gin.RouterGroup, handler *Handler, auth, optionalAuth gin.HandlerFunc) {
	group.GET("/rankings", handler.rankings)
	group.GET("/recommendations/feed", optionalAuth, handler.feed)
	group.GET("/videos/:bvid/related", optionalAuth, handler.related)
	group.POST("/videos/:bvid/dislike", auth, handler.dislike)
	group.GET("/home/banners", handler.banners)
}
