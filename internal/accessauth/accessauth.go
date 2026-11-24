// Package accessauth 对应 Python 端 app/services/access_auth.py：
// 入站访问鉴权（虚拟 key / JWT）+ 端点分组注册表。
package accessauth

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/browserauth"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/settings"
	"github.com/licorxj/localrouter/internal/types"
)

// EndpointGroups 与 Python 端 ENDPOINT_GROUPS 一致（组 -> [方法, 路径模式]）。
var EndpointGroups = map[string][][2]string{
	"openai": {
		{"POST", "/v1/chat/completions"},
		{"POST", "/v1/responses"},
		{"POST", "/v1/messages"},
		{"POST", "/v1beta/models/{rest:path}"},
		{"GET", "/v1beta/models"},
		{"POST", "/v1/completions"},
		{"GET", "/v1/models"},
		{"POST", "/v1/embeddings"},
	},
	"media": {
		{"POST", "/v1/audio/transcriptions"},
		{"POST", "/v1/images/generations"},
		{"POST", "/v1/audio/speech"},
		{"POST", "/v1/videos"},
		{"GET", "/v1/videos/{task_id}"},
	},
	"multi": {
		{"POST", "/v1/multi/chat/completions"},
		{"POST", "/v1/multi/stream/chat/completions"},
	},
	"alias": {
		{"POST", "/k/{client_key}/v1/chat/completions"},
		{"POST", "/k/{client_key}/v1/responses"},
		{"POST", "/k/{client_key}/v1/messages"},
		{"POST", "/k/{client_key}/v1beta/models/{rest:path}"},
		{"GET", "/k/{client_key}/v1/models"},
		{"GET", "/k/{client_key}/v1beta/models"},
	},
}

// matchPattern 匹配 /v1/videos/{task_id} 之类模式；尾部 {name:path} 吞掉剩余段。
func matchPattern(pattern, path string) bool {
	pParts := strings.Split(strings.Trim(pattern, "/"), "/")
	aParts := strings.Split(strings.Trim(path, "/"), "/")
	for i, pp := range pParts {
		if strings.HasPrefix(pp, "{") && strings.HasSuffix(pp, ":path}") {
			return i == len(pParts)-1 && i < len(aParts)
		}
		if i >= len(aParts) || !(strings.HasPrefix(pp, "{") || pp == aParts[i]) {
			return false
		}
	}
	return len(pParts) == len(aParts)
}

// ResolveEndpointGroup 返回请求命中的端点组，未命中返回 ""。
func ResolveEndpointGroup(method, path string) string {
	for group, endpoints := range EndpointGroups {
		for _, ep := range endpoints {
			if ep[0] == method && matchPattern(ep[1], path) {
				return group
			}
		}
	}
	return ""
}

func extractBearerToken(c *gin.Context) string {
	auth := c.GetHeader("Authorization")
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if xkey := c.GetHeader("x-api-key"); xkey != "" {
		return strings.TrimSpace(xkey)
	}
	return strings.TrimSpace(c.Query("key"))
}

// authError 输出 OpenAI 风格错误包（FastAPI 会把 detail 包成 {"detail": ...}）。
func authError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"detail": gin.H{
		"error": gin.H{"message": message, "type": "invalid_request_error", "code": "invalid_api_key"},
	}})
	c.Abort()
}

func findActiveClientKey(db *gorm.DB, keyValue string) *models.ClientKey {
	var k models.ClientKey
	if err := db.Where("key_value = ? AND is_active = 1", keyValue).First(&k).Error; err != nil {
		return nil
	}
	return &k
}

// touchKey 更新 last_used_at，60s 节流（对齐 Python _touch_key）。
func touchKey(key *models.ClientKey, db *gorm.DB) {
	if key.LastUsedAt != nil && time.Since(key.LastUsedAt.Time) < 60*time.Second {
		return
	}
	n := types.Now()
	key.LastUsedAt = &n
	_ = db.Save(key).Error
}

// Verify 对应 Python verify_client_auth，作为 /v1 转发面的中间件。
func Verify(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		data := settings.Get()

		if group := ResolveEndpointGroup(c.Request.Method, c.Request.URL.Path); group != "" {
			if !settings.GetGroupEnabled(data, group) {
				authError(c, 404, "This endpoint is disabled in endpoint settings")
				return
			}
		}

		mode := settings.GetString(data, "auth_mode", "open")
		if mode == "open" {
			c.Next()
			return
		}

		token := extractBearerToken(c)
		if token == "" {
			if mode == "oauth" {
				authError(c, 401, "Missing credentials. Pass a virtual key via 'Authorization: Bearer <key>' or log in at /oauth/authorize.")
			} else {
				authError(c, 401, "Missing API key. Pass it via 'Authorization: Bearer <key>' or 'x-api-key' header.")
			}
			return
		}

		// 1) 静态虚拟 key（oauth 模式同样认可）
		if key := findActiveClientKey(db, token); key != nil {
			touchKey(key, db)
			c.Next()
			return
		}

		// 2) 浏览器登录签发的 JWT（/oauth/token 或 /api/auth/login）
		if browserauth.VerifyAccessToken(token) != nil {
			c.Next()
			return
		}

		authError(c, 401, "Invalid or disabled API key.")
	}
}

// VerifyAliasKey 对应 verify_alias_client_key：key 本身即凭据。
func VerifyAliasKey(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := findActiveClientKey(db, c.Param("clientKey"))
		if key == nil {
			authError(c, 401, "Invalid or disabled API key.")
			return
		}
		touchKey(key, db)
		c.Next()
	}
}
