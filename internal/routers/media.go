// media.go 对应 Python routers/proxy.py 的媒体代理端点。
package routers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/adapter"
	"github.com/licorxj/localrouter/internal/balancer"
	"github.com/licorxj/localrouter/internal/forward"
	"github.com/licorxj/localrouter/internal/models"
)

// resolveMediaModel 对应 _find_provider_and_model_for_* 的公共逻辑。
func resolveMediaModel(db *gorm.DB, modelName string, providerID int, types []string) (*models.Provider, *models.ModelRow, error) {
	if providerID > 0 {
		var provider models.Provider
		if err := db.First(&provider, providerID).Error; err != nil || !provider.IsActive {
			return nil, nil, fmt.Errorf("Provider '%d' not found or inactive", providerID)
		}
		var model models.ModelRow
		if err := db.Where("provider_id = ? AND (model_id = ? OR display_name = ?)", provider.ID, modelName, modelName).
			First(&model).Error; err != nil {
			return nil, nil, fmt.Errorf("Model '%s' not found for provider %s", modelName, provider.Name)
		}
		return &provider, &model, nil
	}

	// 优先处理 "平台/模型id" 直连形式。
	if prefix, suffix, ok := strings.Cut(modelName, "/"); ok && suffix != "" {
		var provider models.Provider
		query := db.Where("name = ?", prefix)
		if id, err := strconv.Atoi(prefix); err == nil {
			query = db.Where("id = ? OR name = ?", id, prefix)
		}
		if err := query.First(&provider).Error; err == nil && provider.IsActive {
			var model models.ModelRow
			if err := db.Where("provider_id = ? AND is_active = ? AND (model_id = ? OR display_name = ?)",
				provider.ID, true, suffix, suffix).First(&model).Error; err == nil && modelMatchesTypes(&model, types) {
				return &provider, &model, nil
			}
		}
	}

	var model models.ModelRow
	if err := db.Where("is_active = ? AND (model_id = ? OR display_name = ?)", true, modelName, modelName).
		Order("id ASC").Find(&model).Error; err != nil {
		return nil, nil, err
	}
	if model.ID == 0 || !modelMatchesTypes(&model, types) {
		return nil, nil, fmt.Errorf("Model '%s' not found in any active provider", modelName)
	}
	var provider models.Provider
	if err := db.First(&provider, model.ProviderID).Error; err != nil || !provider.IsActive {
		return nil, nil, fmt.Errorf("Provider for model '%s' is not active", modelName)
	}
	return &provider, &model, nil
}

func modelMatchesTypes(model *models.ModelRow, types []string) bool {
	if len(types) == 0 {
		return true
	}
	parts := append([]string{model.ModelType}, strings.Split(model.ModelTypes, ",")...)
	for _, want := range types {
		for _, got := range parts {
			if strings.TrimSpace(got) == want {
				return true
			}
		}
	}
	return false
}

func mediaKeyForProvider(db *gorm.DB, providerID int) (*models.ApiKey, error) {
	key, err := balancer.SelectKeyForProvider(db, providerID, nil, "", "", 0, 0)
	if err != nil || key == nil {
		return nil, fmt.Errorf("No active API key for provider %d", providerID)
	}
	return key, nil
}

func mediaDirectID(body adapter.M) int {
	if v, ok := body["_direct_provider_id"]; ok {
		if f, ok := v.(float64); ok {
			return int(f)
		}
		if s, ok := v.(string); ok {
			n, _ := strconv.Atoi(s)
			return n
		}
	}
	return 0
}

func upstreamJSONError(c *gin.Context, status int, raw []byte) {
	text := string(raw)
	if len(text) > 500 {
		text = text[:500]
	}
	var parsed any
	if json.Unmarshal(raw, &parsed) != nil || parsed == nil {
		parsed = adapter.M{"error": adapter.M{"message": text}}
	}
	c.JSON(status, parsed)
}

// embeddingsEndpoint 对应 /v1/embeddings。
func embeddingsEndpoint(c *gin.Context, db *gorm.DB) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	modelName, _ := body["model"].(string)
	provider, model, err := resolveMediaModel(db, modelName, mediaDirectID(body), []string{"embedding"})
	if err != nil {
		apiError(c, http.StatusNotFound, err.Error())
		return
	}
	key, err := mediaKeyForProvider(db, provider.ID)
	if err != nil {
		apiError(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	inputs := []string{}
	switch v := body["input"].(type) {
	case string:
		if v != "" {
			inputs = append(inputs, v)
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				inputs = append(inputs, s)
			} else {
				inputs = append(inputs, fmt.Sprint(item))
			}
		}
	}
	if len(inputs) == 0 {
		apiError(c, http.StatusBadRequest, "input must be a string or a list of strings")
		return
	}
	vectors, err := forward.ForwardEmbeddings(provider, model, key, inputs)
	if err != nil {
		apiError(c, http.StatusBadGateway, err.Error())
		return
	}
	data := make([]any, 0, len(vectors))
	for i, vec := range vectors {
		data = append(data, adapter.M{"object": "embedding", "index": i, "embedding": vec})
	}
	c.JSON(http.StatusOK, adapter.M{
		"object": "list", "data": data, "model": model.ModelID,
		"usage": adapter.M{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0},
	})
}

// imageGenerationsEndpoint 对应 /v1/images/generations。
func imageGenerationsEndpoint(c *gin.Context, db *gorm.DB) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	modelName, _ := body["model"].(string)
	provider, model, err := resolveMediaModel(db, modelName, mediaDirectID(body), []string{"image"})
	if err != nil {
		apiError(c, http.StatusNotFound, err.Error())
		return
	}
	key, err := mediaKeyForProvider(db, provider.ID)
	if err != nil {
		apiError(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	status, raw, err := forward.ForwardImage(provider, model, key, body)
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if status != 200 {
		upstreamJSONError(c, status, raw)
		return
	}
	var data adapter.M
	if json.Unmarshal(raw, &data) != nil {
		upstreamJSONError(c, http.StatusBadGateway, raw)
		return
	}
	if provider.Protocol == "gemini" {
		prompt, _ := body["prompt"].(string)
		c.JSON(http.StatusOK, adapter.GeminiImageResponseToOpenai(data, model.ModelID, prompt))
		return
	}
	c.Data(http.StatusOK, "application/json", raw)
}

// transcriptionsEndpoint 对应 /v1/audio/transcriptions（multipart）。
func transcriptionsEndpoint(c *gin.Context, db *gorm.DB) {
	if err := c.Request.ParseMultipartForm(64 << 20); err != nil {
		apiError(c, http.StatusBadRequest, "multipart field 'file' is required")
		return
	}
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		apiError(c, http.StatusBadRequest, "multipart field 'file' is required")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 128<<20))
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	modelName := c.Request.FormValue("model")
	if modelName == "" {
		apiError(c, http.StatusBadRequest, "model is required")
		return
	}
	providerID := 0
	if v := c.Request.FormValue("_direct_provider_id"); v != "" {
		providerID, _ = strconv.Atoi(v)
	}
	provider, model, err := resolveMediaModel(db, modelName, providerID, []string{"tts", "audio"})
	if err != nil {
		apiError(c, http.StatusNotFound, err.Error())
		return
	}
	key, err := mediaKeyForProvider(db, provider.ID)
	if err != nil {
		apiError(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	fields := map[string]string{}
	for _, k := range []string{"language", "prompt", "response_format", "temperature"} {
		if v := c.Request.FormValue(k); v != "" {
			fields[k] = v
		}
	}
	result, err := forward.ForwardTranscription(provider, model, key, header.Filename, raw, header.Header.Get("Content-Type"), fields)
	if err != nil {
		apiError(c, http.StatusBadGateway, err.Error())
		return
	}
	c.JSON(http.StatusOK, result)
}

// speechEndpoint 对应 /v1/audio/speech（返回原始音频字节）。
func speechEndpoint(c *gin.Context, db *gorm.DB) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	modelName, _ := body["model"].(string)
	provider, model, err := resolveMediaModel(db, modelName, mediaDirectID(body), []string{"tts"})
	if err != nil {
		apiError(c, http.StatusNotFound, err.Error())
		return
	}
	key, err := mediaKeyForProvider(db, provider.ID)
	if err != nil {
		apiError(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	status, audio, ctype, err := forward.ForwardTTS(provider, model, key, body)
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if status != 200 {
		upstreamJSONError(c, status, audio)
		return
	}
	c.Data(http.StatusOK, ctype, audio)
}

// videosEndpoint 对应 POST /v1/videos。
func videosEndpoint(c *gin.Context, db *gorm.DB) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	modelName, _ := body["model"].(string)
	provider, model, err := resolveMediaModel(db, modelName, mediaDirectID(body), []string{"video"})
	if err != nil {
		apiError(c, http.StatusNotFound, err.Error())
		return
	}
	key, err := mediaKeyForProvider(db, provider.ID)
	if err != nil {
		apiError(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	status, raw, err := forward.ForwardVideo(provider, model, key, body)
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if status != 200 && status != 201 && status != 202 {
		upstreamJSONError(c, status, raw)
		return
	}
	var data adapter.M
	if json.Unmarshal(raw, &data) != nil {
		upstreamJSONError(c, http.StatusBadGateway, raw)
		return
	}
	c.JSON(http.StatusOK, adapter.VideoResponseToOpenai(data, ""))
}

// videoStatusEndpoint 对应 GET /v1/videos/{task_id}?_provider_id=...。
func videoStatusEndpoint(c *gin.Context, db *gorm.DB) {
	providerID, err := strconv.Atoi(c.Query("_provider_id"))
	if err != nil || providerID <= 0 {
		apiError(c, http.StatusBadRequest, "Missing _provider_id query parameter")
		return
	}
	var provider models.Provider
	if err := db.First(&provider, providerID).Error; err != nil || !provider.IsActive {
		apiError(c, http.StatusNotFound, fmt.Sprintf("Provider '%d' not found or inactive", providerID))
		return
	}
	key, err := mediaKeyForProvider(db, provider.ID)
	if err != nil {
		apiError(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	status, raw, err := forward.ForwardVideoGet(&provider, key, c.Param("taskID"))
	if err != nil {
		apiError(c, http.StatusBadGateway, err.Error())
		return
	}
	if status != 200 {
		upstreamJSONError(c, status, raw)
		return
	}
	var data adapter.M
	if json.Unmarshal(raw, &data) != nil {
		upstreamJSONError(c, http.StatusBadGateway, raw)
		return
	}
	c.JSON(http.StatusOK, adapter.VideoResponseToOpenai(data, c.Param("taskID")))
}
