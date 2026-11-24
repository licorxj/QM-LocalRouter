// system.go 对应 Python routers/service.py + settings 的 auto-start 端点。
package routers

import (
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/licorxj/localrouter/internal/system"
	"github.com/licorxj/localrouter/internal/version"
)

// RegisterSystem 注册 /api/ping、/api/health、/api/version（探活）。
func RegisterSystem(r *gin.Engine) {
	r.GET("/api/ping", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"pong": true}) })
	r.GET("/api/health", func(c *gin.Context) {
		info := version.Info()
		c.JSON(http.StatusOK, gin.H{
			"status": "ok", "version": info["version"], "git_tag": info["git_tag"],
			"git_commit": info["git_commit"], "git_dirty": info["git_dirty"],
			"build_type": info["build_type"],
		})
	})
	r.GET("/api/version", func(c *gin.Context) { c.JSON(http.StatusOK, version.Info()) })
}

// RegisterSystemExtras 注册 /api/service、/api/settings/auto-start。
func RegisterSystemExtras(r *gin.Engine) {
	r.POST("/api/service/start", func(c *gin.Context) {
		// Go 版单进程模型：服务随主进程启动，无需拉起子进程
		c.JSON(http.StatusOK, gin.H{"status": "already_running", "pid": os.Getpid()})
	})
	r.POST("/api/service/stop", func(c *gin.Context) {
		// 优雅停机由信号处理器负责，此处不主动杀进程
		c.JSON(http.StatusOK, gin.H{"status": "not_running", "message": "Go 版通过命令行 Ctrl+C 或服务管理器停止"})
	})

	r.GET("/api/settings/auto-start", func(c *gin.Context) {
		c.JSON(http.StatusOK, system.Status())
	})
	r.POST("/api/settings/auto-start", func(c *gin.Context) {
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if !system.IsSupported() {
			apiError(c, http.StatusBadRequest, "Auto start is only supported on Windows")
			return
		}
		var ok bool
		if in.Enabled {
			ok = system.Enable()
		} else {
			ok = system.Disable()
		}
		if !ok {
			apiError(c, http.StatusInternalServerError, "Failed to update auto start setting")
			return
		}
		c.JSON(http.StatusOK, system.Status())
	})
}
