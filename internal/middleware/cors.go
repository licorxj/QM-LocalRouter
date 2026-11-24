// Package middleware 对应 Python 端 app/main.py 的 DynamicCORSMiddleware。
//
// 语义逐条对齐：lan_access 开启（或请求无 Origin）时放通 "*"，否则仅放行
// CORS_ORIGINS 白名单；预检请求直接短路返回。
package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/licorxj/localrouter/internal/settings"
)

// DynamicCORS 每请求动态读取 lan_access 设置（Python 版行为一致）。
func DynamicCORS(allowedOrigins []string) gin.HandlerFunc {
	whitelist := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		whitelist[o] = true
	}

	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		lanAccess := settings.GetBool(settings.Get(), "lan_access", false)

		var allow string
		if lanAccess || origin == "" {
			allow = "*"
		} else if whitelist[origin] {
			allow = origin
		}

		// 预检：短路返回（Python 版返回空 200）
		if c.Request.Method == http.MethodOptions {
			if allow != "" {
				c.Header("Access-Control-Allow-Origin", allow)
			}
			c.Header("Access-Control-Allow-Methods", "*")
			c.Header("Access-Control-Allow-Headers", "*")
			c.Header("Access-Control-Allow-Credentials", "true")
			c.AbortWithStatus(http.StatusOK)
			return
		}

		if allow != "" {
			c.Header("Access-Control-Allow-Origin", allow)
		}
		c.Header("Access-Control-Allow-Methods", "*")
		c.Header("Access-Control-Allow-Headers", "*")
		c.Header("Access-Control-Allow-Credentials", "true")
		c.Next()
	}
}
