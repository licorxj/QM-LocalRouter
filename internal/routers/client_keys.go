// client_keys.go 对应 Python app/routers/client_keys.py（虚拟 key 管理 + 端点注册表）。
package routers

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/accessauth"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/settings"
)

// endpointDescriptions 与 Python 端 ENDPOINT_DESCRIPTIONS 一致。
var endpointDescriptions = map[string][2]string{ // "(group,method,path)": (zh, en)
	"(openai,POST,/v1/chat/completions)":        {"OpenAI 兼容对话（核心端点，按策略名或直连模型路由）", "OpenAI-compatible chat completions (core)"},
	"(openai,POST,/v1/responses)":               {"OpenAI Responses API（Codex/Cline 客户端可直接接入，无状态）", "OpenAI Responses API (Codex-compatible, stateless)"},
	"(openai,POST,/v1/messages)":                {"Anthropic Messages API（Claude 官方 SDK 改 base_url 即可接入）", "Anthropic Messages API (Claude SDK, point base_url here)"},
	"(openai,POST,/v1beta/models/{rest:path})":  {"Gemini GenerateContent（官方 SDK 改 base_url 即可接入）", "Gemini GenerateContent (Gemini SDK, point base_url here)"},
	"(openai,GET,/v1beta/models)":               {"Gemini 风格模型列表（平台分组模型 + 策略组合）", "Gemini-style model list (platform groups + strategy group)"},
	"(openai,POST,/v1/completions)":             {"OpenAI 兼容文本补全（旧版接口）", "OpenAI-compatible text completions (legacy)"},
	"(openai,GET,/v1/models)":                   {"模型目录：按平台分组的模型 + 策略组合（owned_by 标识分组，模型名可直接调用）", "Model catalog: platform-grouped models + strategy group (grouped via owned_by, listed ids are directly callable)"},
	"(openai,POST,/v1/embeddings)":              {"文本向量化（openai/gemini 协议）", "Text embeddings (openai/gemini protocols)"},
	"(media,POST,/v1/audio/transcriptions)":     {"音频转文字（Whisper 类模型，multipart 上传）", "Audio transcription (Whisper-style models, multipart upload)"},
	"(media,POST,/v1/images/generations)":       {"图像生成", "Image generation"},
	"(media,POST,/v1/audio/speech)":             {"语音合成（TTS）", "Text-to-speech"},
	"(media,POST,/v1/videos)":                   {"视频生成任务", "Video generation task"},
	"(media,GET,/v1/videos/{task_id})":          {"查询视频生成任务状态", "Query video task status"},
	"(multi,POST,/v1/multi/chat/completions)":   {"多模型并发对话（聚合多个策略/模型结果）", "Multi-model concurrent chat (aggregated)"},
	"(multi,POST,/v1/multi/stream/chat/completions)": {"多模型并发流式对话", "Multi-model concurrent streaming chat"},
	"(alias,POST,/k/{client_key}/v1/chat/completions)":     {"Key 内嵌路径别名：供无法携带 Header 的客户端使用", "Key-in-path alias for clients that cannot send headers"},
	"(alias,POST,/k/{client_key}/v1/responses)":            {"Key 内嵌路径别名：Responses API", "Key-in-path alias: Responses API"},
	"(alias,POST,/k/{client_key}/v1/messages)":             {"Key 内嵌路径别名：Messages API", "Key-in-path alias: Messages API"},
	"(alias,POST,/k/{client_key}/v1beta/models/{rest:path})": {"Key 内嵌路径别名：Gemini GenerateContent", "Key-in-path alias: Gemini GenerateContent"},
	"(alias,GET,/k/{client_key}/v1/models)":                {"Key 内嵌路径别名：模型目录", "Key-in-path alias: model catalog"},
	"(alias,GET,/k/{client_key}/v1beta/models)":            {"Key 内嵌路径别名：Gemini 风格模型列表", "Key-in-path alias: Gemini-style model list"},
}

var groupLabels = map[string][2]string{
	"openai": {"OpenAI 兼容", "OpenAI compatible"},
	"media":  {"多模态生成", "Media generation"},
	"multi":  {"多模型聚合", "Multi-model"},
	"alias":  {"路径别名", "Path aliases"},
}

func clientKeyToOut(k *models.ClientKey) gin.H {
	masked := "****"
	if len(k.KeyValue) > 12 {
		masked = k.KeyValue[:8] + "****" + k.KeyValue[len(k.KeyValue)-4:]
	}
	return gin.H{
		"id": k.ID, "name": k.Name, "key_value": k.KeyValue, "key_masked": masked,
		"is_active": k.IsActive, "created_at": k.CreatedAt, "last_used_at": k.LastUsedAt,
	}
}

// RegisterClientKeys 注册 /api/client-keys 与 /api/endpoints。
func RegisterClientKeys(r *gin.Engine, db *gorm.DB) {
	g := r.Group("/api/client-keys")

	g.GET("", func(c *gin.Context) {
		var list []models.ClientKey
		if err := db.Order("id ASC").Find(&list).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]gin.H, 0, len(list))
		for i := range list {
			out = append(out, clientKeyToOut(&list[i]))
		}
		c.JSON(http.StatusOK, out)
	})

	g.POST("", func(c *gin.Context) {
		var in struct {
			Name string `json:"name"`
		}
		_ = c.ShouldBindJSON(&in)
		raw := make([]byte, 20)
		_, _ = rand.Read(raw)
		key := models.ClientKey{
			Name:     truncateStr(strings.TrimSpace(in.Name), 100),
			KeyValue: "sk-lr-" + hex.EncodeToString(raw),
			IsActive: true,
		}
		if err := db.Create(&key).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusCreated, clientKeyToOut(&key))
	})

	g.PATCH("/:keyID", func(c *gin.Context) {
		var key models.ClientKey
		if err := db.First(&key, c.Param("keyID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Client key not found")
			return
		}
		var in struct {
			IsActive *bool   `json:"is_active"`
			Name     *string `json:"name"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if in.IsActive != nil {
			key.IsActive = *in.IsActive
		}
		if in.Name != nil {
			key.Name = truncateStr(strings.TrimSpace(*in.Name), 100)
		}
		db.Save(&key)
		c.JSON(http.StatusOK, clientKeyToOut(&key))
	})

	g.DELETE("/:keyID", func(c *gin.Context) {
		var key models.ClientKey
		if err := db.First(&key, c.Param("keyID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Client key not found")
			return
		}
		db.Delete(&key)
		c.Status(http.StatusNoContent)
	})

	// 端点注册表（前端「接入说明」页的唯一数据源）
	r.GET("/api/endpoints", func(c *gin.Context) {
		data := settings.Get()
		items := []gin.H{}
		for _, group := range []string{"openai", "media", "multi", "alias"} {
			endpoints := accessauth.EndpointGroups[group]
			for _, ep := range endpoints {
				desc := endpointDescriptions[fmt.Sprintf("(%s,%s,%s)", group, ep[0], ep[1])]
				label := groupLabels[group]
				items = append(items, gin.H{
					"group":       group,
					"group_label": gin.H{"zh": label[0], "en": label[1]},
					"method":      ep[0],
					"path":        ep[1],
					"desc":        gin.H{"zh": desc[0], "en": desc[1]},
				})
			}
		}
		enabledGroups, _ := data["enabled_groups"].(map[string]any)
		c.JSON(http.StatusOK, gin.H{
			"auth_mode":      settings.GetString(data, "auth_mode", "open"),
			"enabled_groups": enabledGroups,
			"endpoints":      items,
		})
	})
}
