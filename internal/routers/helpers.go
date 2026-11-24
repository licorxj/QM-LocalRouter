// helpers.go 路由层公共辅助。
package routers

import (
	"time"

	"github.com/gin-gonic/gin"
)

// apiError 输出 FastAPI 风格错误体 {"detail": "..."}。
// 前端（axios）按 detail 字段读取错误信息，键名必须与 Python 端一致。
func apiError(c *gin.Context, code int, detail string) {
	c.JSON(code, gin.H{"detail": detail})
}

// nowUnix 返回当前 Unix 秒（proxy 模型列表用）。
func nowUnix() int64 { return time.Now().Unix() }
