// api_keys.go 对应 Python app/routers/api_keys.py（424 行）。
package routers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/keyhealth"
	"github.com/licorxj/localrouter/internal/localcli"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/oauth"
	"github.com/licorxj/localrouter/internal/providers/cline"
	"github.com/licorxj/localrouter/internal/providers/opencode"
	"github.com/licorxj/localrouter/internal/providers/qoder"
	"github.com/licorxj/localrouter/internal/providers/zcode"
	"github.com/licorxj/localrouter/internal/types"
)

// 批量测试并发上限（对齐 KEY_TEST_CONCURRENCY）
const keyTestConcurrency = 10

// keyToOut 对应 _key_to_out：解密出 masked 与明文（管理 UI 需要回显明文）。
func keyToOut(k *models.ApiKey) gin.H {
	masked := ""
	plain := ""
	if k.KeyValue != "" {
		if real, err := crypto.DecryptValue(k.KeyValue); err == nil {
			masked = crypto.MaskKey(real)
			plain = real
		} else {
			masked = "****"
		}
	}
	return gin.H{
		"id":                k.ID,
		"provider_id":       k.ProviderID,
		"key_masked":        masked,
		"key_value":         plain,
		"alias":             k.Alias,
		"status":            defaultStr(k.Status, "active"),
		"weight":            defaultInt(k.Weight, 1),
		"oauth_profile":     k.OAuthProfile,
		"oauth_expires_at":  k.OAuthExpiresAt,
		"last_used_at":      k.LastUsedAt,
		"last_error":        k.LastError,
		"fail_count":        k.FailCount,
		"last_failure_kind": k.LastFailureKind,
		"cooldown_until":    k.CooldownUntil,
		"created_at":        k.CreatedAt,
	}
}

func defaultStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func defaultInt(n, def int) int {
	if n == 0 {
		return def
	}
	return n
}

// RegisterApiKeys 注册 /api 键管理端点。
func RegisterApiKeys(r *gin.Engine, db *gorm.DB) {
	// 历史兼容：部分路由最初注册时漏了 /api 前缀，前端一律使用 /api/...。
	// 这里双注册，保证前端契约与旧调用方都不破。
	reg := func(method, path string, h gin.HandlerFunc) {
		r.Handle(method, path, h)
		if !strings.HasPrefix(path, "/api/") {
			r.Handle(method, "/api"+path, h)
		}
	}

	reg(http.MethodGet, "/api/providers/:id/keys", func(c *gin.Context) {
		var keys []models.ApiKey
		if err := db.Where("provider_id = ?", c.Param("id")).Order("id ASC").Find(&keys).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]gin.H, 0, len(keys))
		for i := range keys {
			out = append(out, keyToOut(&keys[i]))
		}
		c.JSON(http.StatusOK, out)
	})

	reg(http.MethodPost, "/api-keys", func(c *gin.Context) {
		var in struct {
			ProviderID int    `json:"provider_id"`
			KeyValue   string `json:"key_value" binding:"max=500"`
			Alias      string `json:"alias"`
			Weight     int    `json:"weight"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		var provider models.Provider
		if err := db.First(&provider, in.ProviderID).Error; err != nil {
			apiError(c, http.StatusNotFound, "Provider not found")
			return
		}
		enc, err := crypto.EncryptValue(in.KeyValue)
		if err != nil {
			apiError(c, http.StatusInternalServerError, "加密失败: "+err.Error())
			return
		}
		key := models.ApiKey{ProviderID: in.ProviderID, KeyValue: enc, Alias: in.Alias, Weight: in.Weight, Status: "untested"}
		if err := db.Create(&key).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusCreated, keyToOut(&key))
	})

	reg(http.MethodPost, "/providers/:id/keys/batch", func(c *gin.Context) {
		var provider models.Provider
		if err := db.First(&provider, c.Param("id")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Provider not found")
			return
		}
		var in struct {
			Keys        []string `json:"keys" binding:"min=1"`
			AliasPrefix string   `json:"alias_prefix"`
			Weight      int      `json:"weight"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		providerID := provider.ID

		// 清洗输入：去空白、去重（保序）
		cleaned := []string{}
		seen := map[string]bool{}
		for _, raw := range in.Keys {
			k := strings.TrimSpace(raw)
			if k != "" && !seen[k] {
				cleaned = append(cleaned, k)
				seen[k] = true
			}
		}
		if len(cleaned) == 0 {
			apiError(c, http.StatusBadRequest, "No valid keys provided")
			return
		}

		// 跳过与存量重复的 key（需解密比对）
		var existing []models.ApiKey
		db.Where("provider_id = ?", providerID).Find(&existing)
		existingValues := map[string]bool{}
		for _, ek := range existing {
			if plain, err := crypto.DecryptValue(ek.KeyValue); err == nil {
				existingValues[plain] = true
			}
		}
		newKeys := []string{}
		for _, k := range cleaned {
			if !existingValues[k] {
				newKeys = append(newKeys, k)
			}
		}
		duplicates := len(cleaned) - len(newKeys)
		if len(newKeys) == 0 {
			c.JSON(http.StatusCreated, gin.H{"created": []any{}, "duplicates": duplicates})
			return
		}

		var existingCount int64
		db.Model(&models.ApiKey{}).Where("provider_id = ?", providerID).Count(&existingCount)
		prefix := strings.TrimSpace(in.AliasPrefix)
		if prefix == "" {
			prefix = "Key"
		}
		created := make([]gin.H, 0, len(newKeys))
		weight := in.Weight
		if weight == 0 {
			weight = 1
		}
		for i, kv := range newKeys {
			enc, err := crypto.EncryptValue(kv)
			if err != nil {
				continue
			}
			key := models.ApiKey{
				ProviderID: providerID,
				KeyValue:   enc,
				Alias:      fmt.Sprintf("%s-%d", prefix, int(existingCount)+i+1),
				Weight:     weight,
				Status:     "untested",
			}
			if err := db.Create(&key).Error; err != nil {
				continue
			}
			created = append(created, keyToOut(&key))
		}
		c.JSON(http.StatusCreated, gin.H{"created": created, "duplicates": duplicates})
	})

	reg(http.MethodPut, "/api-keys/:keyID", func(c *gin.Context) {
		var key models.ApiKey
		if err := db.First(&key, c.Param("keyID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "API Key not found")
			return
		}
		// exclude_unset 语义：只有出现的字段才更新
		var in map[string]any
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if v, ok := in["alias"].(string); ok {
			key.Alias = v
		}
		if v, ok := in["status"].(string); ok {
			key.Status = v
		}
		if v, ok := in["weight"].(float64); ok {
			key.Weight = int(v)
		}
		// 手动启用/复位时一并清掉失败计数与冷却
		if status, ok := in["status"].(string); ok && (status == "active" || status == "untested") {
			key.FailCount = 0
			key.CooldownUntil = 0
			key.LastFailureKind = ""
			key.LastError = nil
		}
		if err := db.Save(&key).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, keyToOut(&key))
	})

	reg(http.MethodDelete, "/api-keys/:keyID", func(c *gin.Context) {
		var key models.ApiKey
		if err := db.First(&key, c.Param("keyID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "API Key not found")
			return
		}
		db.Delete(&key)
		c.Status(http.StatusNoContent)
	})

	reg(http.MethodDelete, "/providers/:id/keys/invalid", func(c *gin.Context) {
		res := db.Where("provider_id = ? AND status IN ?", c.Param("id"),
			[]string{"inactive", "expired", "rate_limited"}).Delete(&models.ApiKey{})
		c.JSON(http.StatusOK, gin.H{"deleted": res.RowsAffected})
	})

	reg(http.MethodPost, "/providers/:id/keys/test-all", func(c *gin.Context) {
		testAllKeys(c, db)
	})

	reg(http.MethodPost, "/providers/:id/keys/recover", func(c *gin.Context) {
		now := types.Now()
		res := db.Model(&models.ApiKey{}).
			Where("provider_id = ? AND status IN ?", c.Param("id"), []string{"inactive", "rate_limited"}).
			Updates(map[string]any{
				"status": "untested", "fail_count": 0, "cooldown_until": 0,
				"last_failure_kind": "", "last_error": nil, "last_check_at": now,
			})
		c.JSON(http.StatusOK, gin.H{"recovered": res.RowsAffected})
	})

	reg(http.MethodPost, "/api-keys/:keyID/test", func(c *gin.Context) {
		var key models.ApiKey
		if err := db.First(&key, c.Param("keyID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "API Key not found")
			return
		}
		var provider models.Provider
		if err := db.First(&provider, key.ProviderID).Error; err != nil {
			apiError(c, http.StatusNotFound, "Provider not found")
			return
		}
		probe := probeKey(db, &provider, &key)
		applyKeyProbe(db, &key, probe)
		c.JSON(http.StatusOK, gin.H{
			"success": probe["success"], "message": probe["message"], "latency_ms": probe["latency_ms"],
		})
	})
}

// testAllKeys 对应 test_all_keys：并发探测 + 串行记账。
func testAllKeys(c *gin.Context, db *gorm.DB) {
	var keys []models.ApiKey
	if err := db.Where("provider_id = ?", c.Param("id")).Order("id ASC").Find(&keys).Error; err != nil || len(keys) == 0 {
		c.JSON(http.StatusOK, gin.H{"total": 0, "success": 0, "failed": 0, "results": []any{}})
		return
	}
	var provider models.Provider
	if err := db.First(&provider, c.Param("id")).Error; err != nil {
		apiError(c, http.StatusNotFound, "Provider not found")
		return
	}

	sem := make(chan struct{}, keyTestConcurrency)
	results := make([]gin.H, len(keys))
	var wg sync.WaitGroup
	for i := range keys {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			results[i] = probeKey(db, &provider, &keys[i])
			<-sem
		}(i)
	}
	wg.Wait()

	successCount, failedCount := 0, 0
	for i := range keys {
		applyKeyProbe(db, &keys[i], results[i])
		results[i] = gin.H{
			"key_id": results[i]["key_id"], "alias": results[i]["alias"],
			"success": results[i]["success"], "message": results[i]["message"],
			"latency_ms": results[i]["latency_ms"],
		}
		if results[i]["success"].(bool) {
			successCount++
		} else {
			failedCount++
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"total": len(keys), "success": successCount, "failed": failedCount, "results": results,
	})
}

// probeQoderCreds 从加密 oauth_refresh（EchoBird Credentials）构造 Qoder 探测凭据。
func probeQoderCreds(key *models.ApiKey, plainKey string) map[string]any {
	cred := map[string]any{}
	if key.OAuthRefresh != "" {
		if blob, err := crypto.DecryptValue(key.OAuthRefresh); err == nil {
			var obj map[string]any
			if json.Unmarshal([]byte(blob), &obj) == nil {
				cred = obj
			}
		}
	}
	if plainKey != "" {
		cred["device_token"] = plainKey
		cred["access_token"] = plainKey
	}
	return cred
}

// probeKey 对应 _probe_single_key：纯 HTTP 探测（可并发），不写库。
// 返回 key_id/alias/success/message/latency_ms/kind/status_code；
// WorkBuddy/Qoder/ZCode/OpenCode/Cline 专用分支在下方分派。
func probeKey(db *gorm.DB, provider *models.Provider, key *models.ApiKey) gin.H {
	realKey, err := crypto.DecryptValue(key.KeyValue)
	if err != nil {
		return gin.H{"key_id": key.ID, "alias": key.Alias, "success": false,
			"message": "密钥解密失败（加密密钥不匹配）", "latency_ms": 0, "kind": keyhealth.KindAuth, "status_code": nil}
	}
	start := time.Now()
	res := func(success bool, message string, kind string, statusCode int) gin.H {
		p := gin.H{
			"key_id": key.ID, "alias": key.Alias, "success": success,
			"message": message, "latency_ms": time.Since(start).Milliseconds(),
		}
		if kind != "" {
			p["kind"] = kind
		}
		if statusCode != 0 {
			p["status_code"] = statusCode
		}
		return p
	}

	// ---- Qoder / QoderCN（EchoBird 原生账号，COSY 签名鉴权）----
	if key.OAuthProfile == "qoder" || key.OAuthProfile == "qodercn" ||
		provider.AuthType == "qoder-g" || provider.AuthType == "qodercn-g" ||
		strings.HasPrefix(strings.ToLower(key.OAuthProfile), "qoder") {
		creds := probeQoderCreds(key, realKey)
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
		models, err := qoder.ListModels(ctx, creds, platform)
		if err != nil {
			qe, ok := err.(*qoder.QoderError)
			kind := keyhealth.ClassifyError(err)
			status := 0
			if ok {
				status = qe.Status
				if qe.LoginRequired {
					kind = keyhealth.KindAuth
				}
			}
			return res(false, truncateStr(err.Error(), 200), kind, status)
		}
		return res(true, fmt.Sprintf("Key is valid（%d 个模型）", len(models)), "", 0)
	}

	// ---- ZCode（zcode.z.ai · 静态目录，本地 JWT 校验不消耗配额）----
	if provider.AuthType == "zcode" || strings.HasPrefix(provider.AuthType, "zcode-") ||
		key.OAuthProfile == "zcode" || strings.HasPrefix(key.OAuthProfile, "zcode") {
		if err := zcode.ValidateJWT(realKey); err != nil {
			status := 401
			if ze, ok := err.(*zcode.ZcodeError); ok && ze.Status > 0 {
				status = ze.Status
			}
			return res(false, err.Error(), keyhealth.KindAuth, status)
		}
		return res(true, "Key is valid（2 个静态模型）", "", 0)
	}

	// ---- OpenCode CLI 账号（opencode serve，Basic + health）----
	if key.OAuthProfile == "opencode" || provider.AuthType == "opencode" {
		client := opencode.NewClient(provider.BaseURL, realKey, 15*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		healthy, err := client.Health(ctx)
		if err != nil || !healthy {
			msg := "OpenCode health 检查失败"
			if err != nil {
				msg = err.Error()
			}
			return res(false, truncateStr(msg, 200), keyhealth.KindNetwork, 0)
		}
		return res(true, "Key is valid（OpenCode serve 健康）", "", 0)
	}

	// ---- Cline（GET /models 可达性探测，不消耗对话配额）----
	if provider.AuthType == "cline" || strings.HasPrefix(provider.AuthType, "cline-") ||
		key.OAuthProfile == "cline" {
		client := cline.NewClient(provider.BaseURL, realKey, 15*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		healthy, err := client.Health(ctx)
		if err != nil || !healthy {
			msg := "Cline 上游不可达"
			if err != nil {
				msg = truncateStr(err.Error(), 200)
			}
			return res(false, msg, keyhealth.KindNetwork, 0)
		}
		return res(true, "Key is valid", "", 0)
	}

	httpClient := &http.Client{Timeout: 15 * time.Second}
	switch provider.Protocol {
	case "openai":
		req, reqErr := http.NewRequest(http.MethodGet,
			strings.TrimRight(provider.BaseURL, "/")+"/models", nil)
		if reqErr != nil {
			return res(false, truncateStr(reqErr.Error(), 200), keyhealth.KindOther, 0)
		}
		for k, v := range oauthProbeHeaders(provider, key, realKey) {
			req.Header.Set(k, v)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return res(false, truncateStr(err.Error(), 200), keyhealth.ClassifyError(err), 0)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == 200 {
			return res(true, "Key is valid", "", 0)
		}
		return res(false, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncateStr(string(body), 200)),
			keyhealth.ClassifyStatusCode(resp.StatusCode), resp.StatusCode)

	case "claude":
		payload, _ := json.Marshal(map[string]any{
			"model": "claude-3-haiku-20240307", "max_tokens": 1,
			"messages": []map[string]any{{"role": "user", "content": "hi"}},
		})
		req, _ := http.NewRequest(http.MethodPost, strings.TrimRight(provider.BaseURL, "/")+"/messages", strings.NewReader(string(payload)))
		req.Header.Set("x-api-key", realKey)
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("content-type", "application/json")
		resp, err := httpClient.Do(req)
		if err != nil {
			return res(false, truncateStr(err.Error(), 200), keyhealth.ClassifyError(err), 0)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == 200 {
			return res(true, "Key is valid", "", 0)
		}
		return res(false, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncateStr(string(body), 200)),
			keyhealth.ClassifyStatusCode(resp.StatusCode), resp.StatusCode)

	case "gemini":
		resp, err := httpClient.Get(fmt.Sprintf("%s/models?key=%s", strings.TrimRight(provider.BaseURL, "/"), realKey))
		if err != nil {
			return res(false, truncateStr(err.Error(), 200), keyhealth.ClassifyError(err), 0)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == 200 {
			return res(true, "Key is valid", "", 0)
		}
		return res(false, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncateStr(string(body), 200)),
			keyhealth.ClassifyStatusCode(resp.StatusCode), resp.StatusCode)

	default:
		return res(false, "Test not supported for custom protocol", "", 0)
	}
}

// oauthProbeHeaders 对应 Python oauth_probe_headers：带上平台指纹头与 Bearer。
// 专用 provider 分支（Qoder/ZCode/OpenCode/Cline）在此之前已经返回，不会走到这里。
func oauthProbeHeaders(provider *models.Provider, key *models.ApiKey, realKey string) map[string]string {
	h := map[string]string{}
	addExtra := func(extra map[string]any) {
		for k, v := range extra {
			if s, ok := v.(string); ok && s != "" {
				h[k] = s
			}
		}
	}
	profileID := key.OAuthProfile
	if platform, ok := localcli.Get(profileID); ok {
		if extra, ok := platform.Upstream["extra_headers"].(map[string]any); ok {
			addExtra(extra)
		}
	}
	if profile := oauth.GetProfile(profileID); profile != nil {
		if upstream, ok := profile["upstream"].(map[string]any); ok {
			if extra, ok := upstream["extra_headers"].(map[string]any); ok {
				addExtra(extra)
			}
		}
	}
	if !strings.EqualFold(provider.AuthType, "none") && realKey != "" {
		h["Authorization"] = "Bearer " + realKey
	}
	return h
}

// applyKeyProbe 对应 _apply_key_probe：探测结果记账。
func applyKeyProbe(db *gorm.DB, key *models.ApiKey, probe gin.H) {
	if probe["success"].(bool) {
		keyhealth.RecordSuccess(key, db)
		return
	}
	kind, _ := probe["kind"].(string)
	if kind == "" {
		return
	}
	statusCode := 0
	if sc, ok := probe["status_code"].(int); ok {
		statusCode = sc
	}
	msg, _ := probe["message"].(string)
	keyhealth.RecordFailure(key, db, kind, msg, statusCode)
}

func truncateStr(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
