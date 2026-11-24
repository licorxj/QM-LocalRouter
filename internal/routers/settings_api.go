// settings_api.go 对应 Python app/routers/settings.py 的设置端点。
// 语义对齐：GET 附 runtime 字段（backend_port），PUT 按出现的键合并；
// auto-start / repository 端点在阶段 4 接入。
package routers

import (
	"net"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/settings"
)

var sensitiveSettings = []string{"jwt_secret", "admin_password_hash"}

// withRuntimeFields 附加 runtime-only 字段并剔除敏感键（对齐 _with_runtime_fields）。
func withRuntimeFields(data map[string]any) map[string]any {
	out := make(map[string]any, len(data)+1)
	for k, v := range data {
		skip := false
		for _, s := range sensitiveSettings {
			if k == s {
				skip = true
				break
			}
		}
		if !skip {
			out[k] = v
		}
	}
	out["backend_port"] = config.BACKEND_PORT
	return out
}

// RegisterSettings 注册 /api/settings 系列。
func RegisterSettings(r *gin.Engine) {
	g := r.Group("/api/settings")

	g.GET("", func(c *gin.Context) {
		c.JSON(http.StatusOK, withRuntimeFields(settings.Get()))
	})

	g.PUT("", func(c *gin.Context) {
		var in map[string]any
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		// output_protocol 枚举校验（pydantic pattern 等价）
		if v, ok := in["output_protocol"]; ok {
			s, _ := v.(string)
			switch s {
			case "openai", "responses", "claude", "gemini":
			default:
				apiError(c, http.StatusUnprocessableEntity, "output_protocol 必须是 openai/responses/claude/gemini 之一")
				return
			}
		}
		current := settings.Get()
		for k, v := range in {
			current[k] = v
		}
		if err := settings.SaveMap(current); err != nil {
			apiError(c, http.StatusInternalServerError, "保存设置失败: "+err.Error())
			return
		}
		c.JSON(http.StatusOK, withRuntimeFields(settings.Get()))
	})

	g.GET("/lan-ip", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ip": detectLANIP()})
	})
}

// detectLANIP 用 UDP 拨号探测本机出口 IP（不真正发包）。
func detectLANIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return "127.0.0.1"
}
