// models_api.go 对应 Python app/routers/models.py（933 行）。
// fetch/sync 从上游 /models 拉取模型目录；test 走真实转发链路。
package routers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/adapter"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/forward"
	"github.com/licorxj/localrouter/internal/knownmodels"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/pluginhost"
	"github.com/licorxj/localrouter/internal/providers/cline"
	"github.com/licorxj/localrouter/internal/providers/opencode"
	"github.com/licorxj/localrouter/internal/providers/qoder"
	"github.com/licorxj/localrouter/internal/providers/workbuddy"
	"github.com/licorxj/localrouter/internal/providers/zcode"
)

const modelTestConcurrency = 5

// typeFields 对应 Python _type_fields：类型 + 能力的统一计算。
func typeFields(modelID string, raw map[string]any, isMultimodal bool) gin.H {
	known, hasKnown := knownmodels.GetKnownModelParams(modelID)
	types := knownmodels.InferModelTypes(modelID, raw)
	if hasKnown && known.ModelType != "" && !containsStr(types, known.ModelType) {
		types = knownmodels.NormalizeModelTypes(append([]string{known.ModelType}, types...))
	}
	caps := knownmodels.InferModelCapabilities(modelID, raw, isMultimodal || (hasKnown && known.IsMultimodal))
	return gin.H{
		"model_types":     strings.Join(types, ","),
		"model_type":      knownmodels.PrimaryModelType(types),
		"is_multimodal":   caps.SupportsVision,
		"supports_vision": caps.SupportsVision,
		"supports_search": caps.SupportsSearch,
		"supports_tools":  caps.SupportsTools,
	}
}

func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// fetchCatalog 拉取上游模型目录（openai/custom + gemini），对齐 Python fetch_models/sync_models
// 的主分支。WorkBuddy/OpenCode/Cline/ZCode 专用目录属于阶段 3，暂返回空。
func fetchCatalog(db *gorm.DB, provider *models.Provider, key *models.ApiKey) ([]map[string]any, error) {
	// Qoder / QoderCN 原生账号：从 oauth_refresh 取 EchoBird 凭据，走专用目录。
	authType := strings.ToLower(provider.AuthType)
	profile := ""
	if key != nil {
		profile = strings.ToLower(key.OAuthProfile)
	}
	if strings.HasPrefix(authType, "qoder") || strings.HasPrefix(profile, "qoder") {
		return fetchQoderCatalog(provider, key)
	}
	// WorkBuddy / CodeBuddy：官方 /v3/config 目录（而非 OpenAI /models）。
	if strings.HasPrefix(authType, "workbuddy") || strings.HasPrefix(profile, "workbuddy") ||
		strings.HasPrefix(profile, "codebuddy") {
		cred := workbuddyCatalogCredential(key)
		region := workbuddy.ResolveRegion(cred, provider.BaseURL)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		items, e := workbuddy.ListModels(ctx, region, cred)
		pluginManaged := key != nil && strings.HasPrefix(key.Alias, "plugin:")
		if e != nil {
			if pluginManaged {
				return pluginCatalog(db, provider.ID, key), nil
			}
			return nil, e
		}
		out := make([]map[string]any, 0, len(items))
		for _, m := range items {
			mid := ""
			if v, ok := m["model_id"].(string); ok {
				mid = v
			}
			if mid == "" {
				continue
			}
			item := gin.H{"model_id": mid}
			for k, v := range knownFields(mid, m) {
				item[k] = v
			}
			out = append(out, map[string]any(item))
		}
		if len(out) == 0 && pluginManaged {
			return pluginCatalog(db, provider.ID, key), nil
		}
		return out, nil
	}
	// OpenCode CLI 账号（opencode serve 动态目录）。
	if key != nil && key.OAuthProfile == "opencode" {
		plain, e := crypto.DecryptValue(key.KeyValue)
		if e != nil {
			return nil, e
		}
		client := opencode.NewClient(provider.BaseURL, plain, 20*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		models, e := client.ListModels(ctx)
		if e != nil {
			return nil, e
		}
		out := make([]map[string]any, 0, len(models))
		for _, m := range models {
			mid, _ := m["id"].(string)
			if mid == "" {
				continue
			}
			item := gin.H{"model_id": mid}
			for k, v := range knownFields(mid, m) {
				item[k] = v
			}
			out = append(out, map[string]any(item))
		}
		return out, nil
	}

	// Cline 官方 /models + recommended-models 目录（只保留免费模型）。
	if authType == "cline" || strings.HasPrefix(authType, "cline-") || profile == "cline" {
		token := ""
		if key != nil && key.KeyValue != "" {
			token, _ = crypto.DecryptValue(key.KeyValue)
		}
		client := cline.NewClient(provider.BaseURL, token, 20*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		items, e := client.ListModels(ctx)
		if e != nil {
			return nil, e
		}
		out := make([]map[string]any, 0, len(items))
		for _, m := range items {
			mid, _ := m["id"].(string)
			if mid == "" {
				continue
			}
			item := gin.H{"model_id": mid}
			for k, v := range knownFields(mid, m) {
				item[k] = v
			}
			out = append(out, map[string]any(item))
		}
		return out, nil
	}

	// ZCode 静态目录（不请求上游）。
	if authType == "zcode" || strings.HasPrefix(authType, "zcode-") ||
		profile == "zcode" || strings.HasPrefix(profile, "zcode") {
		out := make([]map[string]any, 0)
		for _, m := range zcode.DefaultModels() {
			mid := ""
			if v, ok := m["model_id"].(string); ok {
				mid = v
			}
			if mid == "" {
				continue
			}
			item := gin.H{"model_id": mid}
			for k, v := range knownFields(mid, m) {
				item[k] = v
			}
			out = append(out, map[string]any(item))
		}
		return out, nil
	}

	client := &http.Client{Timeout: 15 * time.Second}
	switch provider.Protocol {
	case "openai", "custom":
		headers := map[string]string{"Content-Type": "application/json"}
		// auth_type="none" 免密上游不接受伪造 Bearer
		if key != nil && provider.AuthType != "none" {
			plain, err := crypto.DecryptValue(key.KeyValue)
			if err == nil {
				headers["Authorization"] = "Bearer " + plain
			}
		}
		req, _ := http.NewRequest(http.MethodGet, strings.TrimRight(provider.BaseURL, "/")+"/models", nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		var data struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(data.Data))
		for _, m := range data.Data {
			mid, _ := m["id"].(string)
			item := gin.H{"model_id": mid}
			for k, v := range knownFields(mid, m) {
				item[k] = v
			}
			out = append(out, map[string]any(item))
		}
		return out, nil

	case "gemini":
		if key == nil {
			return nil, fmt.Errorf("No active API key for this provider")
		}
		plain, err := crypto.DecryptValue(key.KeyValue)
		if err != nil {
			return nil, err
		}
		resp, err := client.Get(fmt.Sprintf("%s/models?key=%s", strings.TrimRight(provider.BaseURL, "/"), plain))
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		var data struct {
			Models []map[string]any `json:"models"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(data.Models))
		for _, m := range data.Models {
			name, _ := m["name"].(string)
			name = strings.TrimPrefix(name, "models/")
			isMulti := false
			for _, k := range []string{"vision", "pro", "flash", "ultra"} {
				if strings.Contains(strings.ToLower(name), k) {
					isMulti = true
				}
			}
			item := gin.H{"model_id": name}
			for k, v := range knownFields(name, m) {
				item[k] = v
			}
			_ = isMulti
			out = append(out, map[string]any(item))
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported protocol %q", provider.Protocol)
}

// catalogFromDB 在插件账号无法直连官方目录时，用已登记的模型行构造可显示目录。
func catalogFromDB(db *gorm.DB, providerID int) []map[string]any {
	var rows []models.ModelRow
	if db == nil || db.Where("provider_id = ?", providerID).Order("id ASC").Find(&rows).Error != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, m := range rows {
		if m.ModelID == "" {
			continue
		}
		item := gin.H{"model_id": m.ModelID, "already_added": true}
		for k, v := range knownFields(m.ModelID, nil) {
			item[k] = v
		}
		out = append(out, map[string]any(item))
	}
	return out
}

// pluginCatalog 先走 EchoBird 引擎 models operation（对应 Python
// account_routing._sync_plugin_models），拿不到时再回退本地已登记模型。
func pluginCatalog(db *gorm.DB, providerID int, key *models.ApiKey) []map[string]any {
	if key != nil && key.OAuthProfile != "" && strings.HasPrefix(key.Alias, "plugin:") {
		accountID := strings.TrimSpace(strings.TrimPrefix(key.Alias, "plugin:"))
		if accountID != "" {
			ids, err := pluginhost.Models(key.OAuthProfile, accountID)
			if err == nil && len(ids) > 0 {
				out := make([]map[string]any, 0, len(ids))
				for _, id := range ids {
					item := gin.H{"model_id": id}
					for k, v := range knownFields(id, nil) {
						item[k] = v
					}
					out = append(out, map[string]any(item))
				}
				return out
			}
		}
	}
	return catalogFromDB(db, providerID)
}

// workbuddyCatalogCredential 从加密 oauth_refresh + key_value 组装 WorkBuddy 凭据。
func workbuddyCatalogCredential(key *models.ApiKey) workbuddy.M {
	cred := workbuddy.M{}
	if key == nil {
		return cred
	}
	if key.OAuthRefresh != "" {
		if blob, err := crypto.DecryptValue(key.OAuthRefresh); err == nil {
			var obj workbuddy.M
			if json.Unmarshal([]byte(blob), &obj) == nil {
				cred = obj
			}
		}
	}
	if key.KeyValue != "" {
		if plain, err := crypto.DecryptValue(key.KeyValue); err == nil && plain != "" {
			cred["access_token"] = plain
			cred["device_token"] = plain
		}
	}
	return cred
}

// fetchQoderCatalog 拉取 Qoder / QoderCN 原生账号模型目录。
func fetchQoderCatalog(provider *models.Provider, key *models.ApiKey) ([]map[string]any, error) {
	if key == nil {
		return nil, fmt.Errorf("No active API key for this provider")
	}
	plain, err := crypto.DecryptValue(key.KeyValue)
	if err != nil {
		return nil, err
	}
	creds := map[string]any{}
	if key.OAuthRefresh != "" {
		if blob, e := crypto.DecryptValue(key.OAuthRefresh); e == nil {
			var obj map[string]any
			if json.Unmarshal([]byte(blob), &obj) == nil {
				creds = obj
			}
		}
	}
	if plain != "" {
		creds["device_token"] = plain
		creds["access_token"] = plain
	}
	platform := strings.ToLower(strings.TrimSpace(key.OAuthProfile))
	if platform != "qoder" && platform != "qodercn" {
		platform = "qodercn"
		low := strings.ToLower(provider.AuthType + " " + provider.Name)
		if !strings.Contains(low, "cn") {
			platform = "qoder"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	rows, err := qoder.ListModels(ctx, creds, platform)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		mid := ""
		if v, ok := row["key"].(string); ok {
			mid = v
		}
		if mid == "" {
			continue
		}
		item := gin.H{"model_id": mid}
		for k, v := range knownFields(mid, row) {
			item[k] = v
		}
		out = append(out, map[string]any(item))
	}
	return out, nil
}

// knownFields 应用已知模型库元数据 + 类型推断（返回可直接展开进 gin.H 的键值）。
func knownFields(modelID string, raw map[string]any) gin.H {
	known, hasKnown := knownmodels.GetKnownModelParams(modelID)
	display := modelID
	if hasKnown && known.DisplayName != "" {
		display = known.DisplayName
	}
	fields := typeFields(modelID, raw, false)
	fields["display_name"] = display
	fields["context_window"] = nil
	fields["temperature"] = nil
	fields["price_input"] = nil
	fields["price_output"] = nil
	if hasKnown {
		fields["context_window"] = known.ContextWindow
		fields["temperature"] = known.Temperature
		fields["price_input"] = known.PriceInput
		fields["price_output"] = known.PriceOutput
	}
	return fields
}

// RegisterModels 注册 /api/models 与 /api/providers/:id/models。
func RegisterModels(r *gin.Engine, db *gorm.DB) {
	r.GET("/api/providers/:id/models", func(c *gin.Context) {
		var list []models.ModelRow
		if err := db.Where("provider_id = ?", c.Param("id")).Order("id ASC").Find(&list).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, list)
	})

	r.POST("/api/models", func(c *gin.Context) {
		var in models.ModelRow
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		var provider models.Provider
		if err := db.First(&provider, in.ProviderID).Error; err != nil {
			apiError(c, http.StatusNotFound, "Provider not found")
			return
		}
		// 与 Python 一致：应用类型/能力推断覆盖用户未指定的字段
		for k, v := range typeFields(in.ModelID, nil, in.IsMultimodal) {
			switch k {
			case "model_types":
				in.ModelTypes = v.(string)
			case "model_type":
				in.ModelType = v.(string)
			case "is_multimodal":
				in.IsMultimodal = v.(bool)
			case "supports_vision":
				in.SupportsVision = v.(bool)
			case "supports_search":
				in.SupportsSearch = v.(bool)
			case "supports_tools":
				in.SupportsTools = v.(bool)
			}
		}
		if err := db.Create(&in).Error; err != nil {
			apiError(c, http.StatusBadRequest, err.Error())
			return
		}
		c.JSON(http.StatusCreated, in)
	})

	r.PUT("/api/models/:modelID", func(c *gin.Context) {
		var m models.ModelRow
		if err := db.First(&m, c.Param("modelID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Model not found")
			return
		}
		var in map[string]any
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		applyModelUpdate(&m, in)
		if err := db.Save(&m).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, m)
	})

	r.DELETE("/api/models/:modelID", func(c *gin.Context) {
		var m models.ModelRow
		if err := db.First(&m, c.Param("modelID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Model not found")
			return
		}
		db.Delete(&m)
		c.Status(http.StatusNoContent)
	})

	// ---- 拉取上游目录 ----
	r.POST("/api/models/fetch/:id", func(c *gin.Context) {
		provider, key := providerWithKey(c, db)
		if provider == nil {
			return
		}
		catalog, err := fetchCatalog(db, provider, key)
		if err != nil {
			c.JSON(http.StatusOK, []any{})
			return
		}
		var existing []models.ModelRow
		db.Where("provider_id = ?", provider.ID).Find(&existing)
		have := map[string]bool{}
		for _, m := range existing {
			have[m.ModelID] = true
		}
		for _, item := range catalog {
			mid, _ := item["model_id"].(string)
			item["already_added"] = have[mid]
		}
		c.JSON(http.StatusOK, catalog)
	})

	r.POST("/api/models/sync/:id", func(c *gin.Context) {
		provider, key := providerWithKey(c, db)
		if provider == nil {
			return
		}
		catalog, err := fetchCatalog(db, provider, key)
		if err != nil {
			apiError(c, http.StatusBadGateway, err.Error())
			return
		}
		created := []models.ModelRow{}
		for _, item := range catalog {
			mid, _ := item["model_id"].(string)
			if mid == "" {
				continue
			}
			var count int64
			db.Model(&models.ModelRow{}).Where("provider_id = ? AND model_id = ?", provider.ID, mid).Count(&count)
			if count > 0 {
				continue
			}
			m := models.ModelRow{ProviderID: provider.ID, ModelID: mid, IsActive: true, CapVersion: 2}
			if v, ok := item["display_name"].(string); ok {
				m.DisplayName = v
			}
			if v, ok := item["model_type"].(string); ok {
				m.ModelType = v
			}
			if v, ok := item["model_types"].(string); ok {
				m.ModelTypes = v
			}
			if v, ok := item["supports_vision"].(bool); ok {
				m.SupportsVision = v
			}
			if v, ok := item["supports_search"].(bool); ok {
				m.SupportsSearch = v
			}
			if v, ok := item["supports_tools"].(bool); ok {
				m.SupportsTools = v
			}
			if v, ok := item["is_multimodal"].(bool); ok {
				m.IsMultimodal = v
			}
			db.Create(&m)
			created = append(created, m)
		}
		c.JSON(http.StatusOK, created)
	})

	// ---- 批量删除 ----
	r.DELETE("/api/providers/:id/models/invalid", func(c *gin.Context) {
		res := db.Where("provider_id = ? AND status = 'inactive'", c.Param("id")).Delete(&models.ModelRow{})
		c.JSON(http.StatusOK, gin.H{"deleted": res.RowsAffected})
	})
	r.DELETE("/api/providers/:id/models", func(c *gin.Context) {
		res := db.Where("provider_id = ?", c.Param("id")).Delete(&models.ModelRow{})
		c.JSON(http.StatusOK, gin.H{"deleted": res.RowsAffected})
	})

	// ---- 测试（轻量 HTTP 探测；阶段 2 接入真实转发链路）----
	r.POST("/api/models/:modelID/test", func(c *gin.Context) {
		var m models.ModelRow
		if err := db.First(&m, c.Param("modelID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Model not found")
			return
		}
		provider, key := providerWithKeyByID(db, m.ProviderID, c)
		if provider == nil {
			return
		}
		ok, msg, latency := probeModel(db, provider, &m, key)
		m.Status = "inactive"
		if ok {
			m.Status = "active"
			m.LastError = ""
		} else {
			m.LastError = truncateStr(msg, 500)
		}
		db.Save(&m)
		c.JSON(http.StatusOK, gin.H{"model_id": m.ModelID, "success": ok, "message": msg, "latency_ms": latency})
	})

	r.POST("/api/providers/:id/models/test-all", func(c *gin.Context) {
		var provider models.Provider
		if err := db.First(&provider, c.Param("id")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Provider not found")
			return
		}
		var ms []models.ModelRow
		db.Where("provider_id = ? AND is_active = 1", provider.ID).Find(&ms)
		if len(ms) == 0 {
			c.JSON(http.StatusOK, gin.H{"total": 0, "success": 0, "failed": 0, "results": []any{}})
			return
		}
		_, key := providerWithKeyByID(db, provider.ID, c)
		sem := make(chan struct{}, modelTestConcurrency)
		results := make([]gin.H, len(ms))
		var wg sync.WaitGroup
		for i := range ms {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				sem <- struct{}{}
				ok, msg, latency := probeModel(db, &provider, &ms[i], key)
				results[i] = gin.H{"model_id": ms[i].ModelID, "success": ok, "message": msg, "latency_ms": latency}
				<-sem
			}(i)
		}
		wg.Wait()
		successCount := 0
		for i := range ms {
			if results[i]["success"].(bool) {
				ms[i].Status = "active"
				ms[i].LastError = ""
				successCount++
			} else {
				ms[i].Status = "inactive"
				ms[i].LastError = truncateStr(results[i]["message"].(string), 500)
			}
			db.Save(&ms[i])
		}
		c.JSON(http.StatusOK, gin.H{
			"total": len(ms), "success": successCount, "failed": len(ms) - successCount, "results": results,
		})
	})
}

// providerWithKey 从 :id 路由参数解析 provider + 首个 active key。
func providerWithKey(c *gin.Context, db *gorm.DB) (*models.Provider, *models.ApiKey) {
	return providerWithKeyByID(db, 0, c)
}

func providerWithKeyByID(db *gorm.DB, id int, c *gin.Context) (*models.Provider, *models.ApiKey) {
	var provider models.Provider
	pid := id
	if pid == 0 {
		// 从 gin 参数解析
		fmt.Sscanf(c.Param("id"), "%d", &pid)
	}
	if err := db.First(&provider, pid).Error; err != nil {
		apiError(c, http.StatusNotFound, "Provider not found")
		return nil, nil
	}
	var key models.ApiKey
	q := db.Where("provider_id = ?", provider.ID)
	// 优先 active，没有则回退任意 key（诊断用途）
	if err := q.Where("status = 'active'").Order("id ASC").First(&key).Error; err != nil {
		db.Where("provider_id = ?", provider.ID).Order("id ASC").First(&key)
	}
	return &provider, &key
}

// probeModel 轻量探测：向 base_url 发一个最小 chat 请求（对齐 Python _probe_model）。
func probeModel(db *gorm.DB, provider *models.Provider, m *models.ModelRow, key *models.ApiKey) (bool, string, int) {
	// 走与真实对话完全一致的转发链路（含 WorkBuddy/Qoder/ZCode/OpenCode/Cline
	// 等非标准协议分支），避免测试成功但对话失败。
	plain := ""
	if key != nil {
		plain, _ = crypto.DecryptValue(key.KeyValue)
	}
	body := adapter.M{
		"model": m.ModelID, "max_tokens": 1,
		"messages": []any{adapter.M{"role": "user", "content": "hi"}},
	}
	start := time.Now()
	result, err := forward.ForwardOnce(context.Background(), db, provider, m, key, plain, body, 0)
	latency := int(time.Since(start).Milliseconds())
	if err != nil {
		return false, truncateStr(err.Error(), 200), latency
	}
	if result.StatusCode >= 400 {
		return false, truncateStr(fmt.Sprintf("HTTP %d: %s", result.StatusCode, truncate(string(result.Body), 160)), 200), latency
	}
	return true, "OK", latency
}

func applyModelUpdate(m *models.ModelRow, in map[string]any) {
	getStr := func(k string, dst *string) {
		if v, ok := in[k].(string); ok {
			*dst = v
		}
	}
	getBool := func(k string, dst *bool) {
		if v, ok := in[k].(bool); ok {
			*dst = v
		}
	}
	getInt := func(k string, dst *int) {
		if v, ok := in[k].(float64); ok {
			*dst = int(v)
		}
	}
	getFloatPtr := func(k string, dst **float64) {
		if v, ok := in[k].(float64); ok {
			*dst = &v
		}
	}
	getStr("model_id", &m.ModelID)
	getStr("display_name", &m.DisplayName)
	getStr("model_type", &m.ModelType)
	getStr("model_types", &m.ModelTypes)
	getStr("status", &m.Status)
	getStr("last_error", &m.LastError)
	getBool("is_active", &m.IsActive)
	getBool("is_multimodal", &m.IsMultimodal)
	getBool("supports_vision", &m.SupportsVision)
	getBool("supports_search", &m.SupportsSearch)
	getBool("supports_tools", &m.SupportsTools)
	getInt("cap_version", &m.CapVersion)
	if v, ok := in["context_window"].(float64); ok {
		n := int(v)
		m.ContextWindow = &n
	}
	getFloatPtr("temperature", &m.Temperature)
	getFloatPtr("price_input", &m.PriceInput)
	getFloatPtr("price_output", &m.PriceOutput)
}
