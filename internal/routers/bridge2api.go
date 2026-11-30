package routers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/bridge2api"
)

// RegisterBridge2API 注册 2api release 插件管理端点。
func RegisterBridge2API(r *gin.Engine, db *gorm.DB) {
	r.GET("/api/bridge2api/specs", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"specs": bridge2api.All()})
	})
	r.GET("/api/bridge2api/plugins", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"plugins": bridge2api.List(), "runtime": bridge2api.StatusAll(),
		})
	})
	r.POST("/api/bridge2api/plugins/:id/install", func(c *gin.Context) {
		item, err := bridge2api.Install(c.Param("id"))
		if err != nil {
			apiError(c, http.StatusBadGateway, err.Error())
			return
		}
		rt, err := bridge2api.Start(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"installed": item, "started": false, "error": err.Error()})
			return
		}
		registered, regErr := bridge2api.Register(db, item)
		payload := gin.H{"installed": item, "started": true, "runtime": rt, "registered": registered}
		if regErr != nil {
			payload["register_error"] = regErr.Error()
		}
		c.JSON(http.StatusOK, payload)
	})
	r.POST("/api/bridge2api/plugins/:id/start", func(c *gin.Context) {
		rt, err := bridge2api.Start(c.Param("id"))
		if err != nil {
			apiError(c, http.StatusBadGateway, err.Error())
			return
		}
		item, _ := bridge2api.GetInstalled(c.Param("id"))
		registered, _ := bridge2api.Register(db, item)
		c.JSON(http.StatusOK, gin.H{"runtime": rt, "registered": registered})
	})
	r.POST("/api/bridge2api/plugins/:id/stop", func(c *gin.Context) {
		if err := bridge2api.Stop(c.Param("id")); err != nil {
			apiError(c, http.StatusBadGateway, err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.POST("/api/bridge2api/plugins/:id/register", func(c *gin.Context) {
		item, ok := bridge2api.GetInstalled(c.Param("id"))
		if !ok {
			apiError(c, http.StatusNotFound, "插件未安装")
			return
		}
		registered, err := bridge2api.Register(db, item)
		if err != nil {
			apiError(c, http.StatusBadGateway, err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{"registered": registered})
	})
	r.GET("/api/bridge2api/plugins/:id/models", func(c *gin.Context) {
		item, ok := bridge2api.GetInstalled(c.Param("id"))
		if !ok {
			apiError(c, http.StatusNotFound, "插件未安装")
			return
		}
		ids, err := bridge2api.FetchModels(item)
		if err != nil {
			apiError(c, http.StatusBadGateway, err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{"models": ids})
	})
}
