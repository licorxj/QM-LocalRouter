// proxy.go 对应 Python app/routers/proxy.py 的 /v1 转发面。
//
// 所有 chat 类端点统一走 forward.HandleCompletion；入站格式差异
// （Responses / Anthropic Messages / Gemini）由 adapter 转成 chat body。
package routers

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/accessauth"
	"github.com/licorxj/localrouter/internal/adapter"
	"github.com/licorxj/localrouter/internal/forward"
	"github.com/licorxj/localrouter/internal/models"
)

// RegisterProxy 注册转发面。
func RegisterProxy(r *gin.Engine, db *gorm.DB) {
	// 入站鉴权中间件（auth_mode=open 时直通）
	auth := accessauth.Verify(db)

	// OpenAI 协议族
	r.POST("/v1/chat/completions", auth, func(c *gin.Context) { forward.HandleCompletion(c, db, "openai") })
	r.POST("/v1/completions", auth, func(c *gin.Context) { legacyCompletions(c, db) })
	r.POST("/v1/responses", auth, func(c *gin.Context) { responsesEndpoint(c, db) })
	r.POST("/v1/messages", auth, func(c *gin.Context) { messagesEndpoint(c, db) })
	r.POST("/v1beta/models/*rest", auth, func(c *gin.Context) { geminiEndpoint(c, db) })
	r.GET("/v1beta/models", auth, func(c *gin.Context) { geminiListModels(c, db) })

	// 媒体类（T-08）
	r.POST("/v1/embeddings", auth, func(c *gin.Context) { embeddingsEndpoint(c, db) })
	r.POST("/v1/images/generations", auth, func(c *gin.Context) { imageGenerationsEndpoint(c, db) })
	r.POST("/v1/audio/transcriptions", auth, func(c *gin.Context) { transcriptionsEndpoint(c, db) })
	r.POST("/v1/audio/speech", auth, func(c *gin.Context) { speechEndpoint(c, db) })
	r.POST("/v1/videos", auth, func(c *gin.Context) { videosEndpoint(c, db) })
	r.GET("/v1/videos/:taskID", auth, func(c *gin.Context) { videoStatusEndpoint(c, db) })

	// 多模型聚合（阶段 3）
	r.POST("/v1/multi/chat/completions", auth, func(c *gin.Context) {
		notPorted(c, "/v1/multi/chat/completions", "多策略扇出（阶段 3）")
	})
	r.POST("/v1/multi/stream/chat/completions", auth, func(c *gin.Context) {
		notPorted(c, "/v1/multi/stream/chat/completions", "多策略扇出（阶段 3）")
	})

	// 模型列表
	r.GET("/v1/models", auth, func(c *gin.Context) { modelsEndpoint(c, db) })

	// /k/{client_key}/ 别名路由（key 在路径中，自带鉴权）
	k := r.Group("/k/:clientKey", accessauth.VerifyAliasKey(db))
	k.POST("/v1/chat/completions", func(c *gin.Context) { forward.HandleCompletion(c, db, "openai") })
	k.POST("/v1/responses", func(c *gin.Context) { responsesEndpoint(c, db) })
	k.POST("/v1/messages", func(c *gin.Context) { messagesEndpoint(c, db) })
	k.POST("/v1beta/models/*rest", func(c *gin.Context) { geminiEndpoint(c, db) })
	k.GET("/v1beta/models", func(c *gin.Context) { geminiListModels(c, db) })
	k.GET("/v1/models", func(c *gin.Context) { modelsEndpoint(c, db) })
	k.POST("/v1/embeddings", func(c *gin.Context) { embeddingsEndpoint(c, db) })
	k.POST("/v1/images/generations", func(c *gin.Context) { imageGenerationsEndpoint(c, db) })
	k.POST("/v1/audio/transcriptions", func(c *gin.Context) { transcriptionsEndpoint(c, db) })
	k.POST("/v1/audio/speech", func(c *gin.Context) { speechEndpoint(c, db) })
	k.POST("/v1/videos", func(c *gin.Context) { videosEndpoint(c, db) })
	k.GET("/v1/videos/:taskID", func(c *gin.Context) { videoStatusEndpoint(c, db) })
}

// readBody 读取并解析 JSON body。
func readBody(c *gin.Context) (adapter.M, bool) {
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		apiError(c, http.StatusBadRequest, "读取请求体失败: "+err.Error())
		return nil, false
	}
	var body adapter.M
	if err := json.Unmarshal(raw, &body); err != nil {
		apiError(c, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return nil, false
	}
	return body, true
}

// rewriteBody 把转换后的 chat body 写回 c.Request.Body，供 HandleCompletion 读取。
func rewriteBody(c *gin.Context, body adapter.M) {
	b, _ := json.Marshal(body)
	c.Request.Body = io.NopCloser(strings.NewReader(string(b)))
}

// legacyCompletions 对应 /v1/completions：prompt → messages 转换。
func legacyCompletions(c *gin.Context, db *gorm.DB) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	prompt, _ := body["prompt"].(string)
	chat := adapter.M{
		"model":    body["model"],
		"messages": adapter.S{adapter.M{"role": "user", "content": prompt}},
	}
	if v, exists := body["max_tokens"]; exists {
		chat["max_tokens"] = v
	} else {
		chat["max_tokens"] = 1024
	}
	if v, exists := body["stream"]; exists {
		chat["stream"] = v
	}
	rewriteBody(c, chat)
	forward.HandleCompletion(c, db, "openai")
}

// responsesEndpoint 对应 /v1/responses：Responses 请求 → chat，输出转回 Responses。
func responsesEndpoint(c *gin.Context, db *gorm.DB) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	chat := adapter.ResponsesRequestToChat(body)
	if !hasMessages(chat) {
		apiError(c, http.StatusBadRequest, "'input' is required (string or non-empty array)")
		return
	}
	rewriteBody(c, chat)
	forward.HandleCompletion(c, db, "responses")
}

// messagesEndpoint 对应 /v1/messages：Anthropic 请求 → chat，输出转回 Claude。
func messagesEndpoint(c *gin.Context, db *gorm.DB) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	chat := adapter.ClaudeRequestToChat(body)
	if !hasMessages(chat) {
		apiError(c, http.StatusBadRequest, "'messages' is required")
		return
	}
	rewriteBody(c, chat)
	forward.HandleCompletion(c, db, "claude")
}

// splitGeminiPath 拆分 /v1beta/models/{model}:{action}。
func splitGeminiPath(rest string) (string, string, bool) {
	rest = strings.Trim(rest, "/")
	i := strings.LastIndex(rest, ":")
	if i < 0 {
		return "", "", false
	}
	model, action := strings.TrimSpace(rest[:i]), rest[i+1:]
	if model == "" || action == "" {
		return "", "", false
	}
	return model, action, true
}

// geminiEndpoint 对应 Gemini GenerateContent。
func geminiEndpoint(c *gin.Context, db *gorm.DB) {
	model, action, ok := splitGeminiPath(c.Param("rest"))
	if !ok {
		apiError(c, http.StatusNotFound, "Not found. Use /v1beta/models/{model}:generateContent")
		return
	}
	if action != "generateContent" && action != "streamGenerateContent" {
		apiError(c, http.StatusBadRequest, "Unsupported action '"+action+"'")
		return
	}
	body, ok := readBody(c)
	if !ok {
		return
	}
	chat := adapter.GeminiRequestToChat(body, model)
	if !hasMessages(chat) {
		apiError(c, http.StatusBadRequest, "'contents' is required")
		return
	}
	if action == "streamGenerateContent" {
		chat["stream"] = true
	}
	rewriteBody(c, chat)
	forward.HandleCompletion(c, db, "gemini")
}

// modelsEndpoint 对应 /v1/models：平台模型 + 策略组合，owned_by 分组。
func modelsEndpoint(c *gin.Context, db *gorm.DB) {
	var ms []models.ModelRow
	db.Where("is_active = 1 AND model_id != ''").Order("id ASC").Find(&ms)
	var ps []models.Provider
	db.Where("is_active = 1").Order("id ASC").Find(&ps)
	providerNames := map[int]string{}
	for _, p := range ps {
		providerNames[p.ID] = p.Name
	}
	data := []gin.H{}
	for _, m := range ms {
		prefix := providerNames[m.ProviderID]
		if prefix == "" {
			prefix = itoa(m.ProviderID)
		}
		data = append(data, gin.H{
			"id": prefix + "/" + m.ModelID, "object": "model",
			"created": nowUnix(), "owned_by": providerNames[m.ProviderID],
		})
	}
	var strategies []models.Strategy
	db.Where("is_active = 1").Find(&strategies)
	for _, s := range strategies {
		created := int64(0)
		if !s.CreatedAt.IsZero() {
			created = s.CreatedAt.Unix()
		}
		data = append(data, gin.H{
			"id": s.Name, "object": "model", "created": created, "owned_by": "策略组合",
		})
	}
	c.JSON(http.StatusOK, gin.H{"object": "list", "data": data})
}

// geminiListModels 对应 /v1beta/models（Gemini 风格模型列表）。
func geminiListModels(c *gin.Context, db *gorm.DB) {
	var strategies []models.Strategy
	db.Where("is_active = 1").Find(&strategies)
	out := []gin.H{}
	for _, s := range strategies {
		out = append(out, gin.H{
			"name": "models/" + s.Name, "id": s.Name, "object": "model",
			"displayName":                s.Name,
			"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent"},
		})
	}
	c.JSON(http.StatusOK, gin.H{"models": out})
}

// notPorted 返回结构化的 501。
func notPorted(c *gin.Context, endpoint, module string) {
	c.JSON(http.StatusNotImplemented, gin.H{
		"detail": "该端点尚未移植到 Go 版", "endpoint": endpoint, "python_module": module,
	})
}

// hasMessages 判断 chat body 的 messages 数组非空（兼容 adapter.S 与 []any）。
func hasMessages(body adapter.M) bool {
	switch msgs := body["messages"].(type) {
	case adapter.S:
		return len(msgs) > 0
	case []adapter.M:
		return len(msgs) > 0
	}
	return false
}
