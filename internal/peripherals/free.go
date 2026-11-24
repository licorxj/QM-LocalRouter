package peripherals

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
)

var (
	freeMu    sync.Mutex
	freeCache []map[string]any
	freeAt    time.Time
)

var peripheralHTTP = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		Proxy:           nil,
		DialContext:     (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	},
}

func fetchJSON(rawURL string) (any, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "LocalRouter/1.0")
	resp, err := peripheralHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var data any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&data); err != nil {
		return nil, err
	}
	return data, nil
}

func asM(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func modelList(data any, freeOnly bool) []map[string]any {
	out := []map[string]any{}
	root := asM(data)
	if root == nil {
		return out
	}
	rows, _ := root["data"].([]any)
	for _, raw := range rows {
		m := asM(raw)
		if m == nil {
			continue
		}
		if freeOnly {
			if free, ok := m["isFree"].(bool); !ok || !free {
				continue
			}
		}
		id := str(m["id"])
		if id == "" {
			continue
		}
		out = append(out, map[string]any{
			"model_id": id, "display_name": firstStr(m["name"], id),
			"context_window": m["context_length"], "model_type": "text",
		})
	}
	return out
}

func firstStr(v any, def string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return def
}

// FreeChannels 返回免费渠道清单（10 分钟缓存，失败时退回上次缓存）。
func FreeChannels(force bool) []map[string]any {
	freeMu.Lock()
	defer freeMu.Unlock()
	if !force && freeCache != nil && time.Since(freeAt) < 10*time.Minute {
		return freeCache
	}
	meta := []map[string]any{
		{
			"id": "opencode-free", "name": "OpenCode Zen 免费车道",
			"base_url": "https://opencode.ai/inference/openai/v1", "protocol": "openai",
			"auth_type": "none", "requires_gateway": true,
			"default_gateway_url": "http://127.0.0.1:12005/v1", "default_gateway_key": "admin",
			"description": "OpenCode Zen 公共网关的免费车道（需本地 opencode2api 网关）",
			"notice":      "上游对 TLS 指纹敏感，免费额度按出口网段计",
			"homepage":    "https://github.com/jasonxu114514/opencode2api",
		},
		{
			"id": "kilo-free", "name": "Kilo 免费池",
			"base_url": "https://api.kilo.ai/api/gateway", "protocol": "openai",
			"auth_type": "none", "requires_gateway": false,
			"description": "Kilo AI 公共网关免费模型池，免密直连",
			"notice":      "上游声明 prompt 可能被记录用于改进服务，请勿发送敏感内容",
			"homepage":    "https://kilo.ai",
		},
	}
	urls := []string{
		"https://opencode.ai/inference/v1/models",
		"https://api.kilo.ai/api/gateway/models",
	}
	built := []map[string]any{}
	for i, m := range meta {
		item := map[string]any{}
		for k, v := range m {
			item[k] = v
		}
		data, err := fetchJSON(urls[i])
		models := modelList(data, i == 1)
		item["models"] = models
		item["models_count"] = len(models)
		item["ok"] = err == nil
		item["updated_at"] = time.Now().UTC().Format(time.RFC3339)
		built = append(built, item)
	}
	if len(built) > 0 {
		freeCache, freeAt = built, time.Now()
	} else if freeCache != nil {
		return freeCache
	}
	return built
}

// FindFreeChannel 按 id 查找渠道。
func FindFreeChannel(id string) (map[string]any, bool) {
	for _, ch := range FreeChannels(false) {
		if str(ch["id"]) == id {
			return ch, true
		}
	}
	return nil, false
}

// JoinFreeChannel 把免费渠道加入平台管理（幂等）。
func JoinFreeChannel(db *gorm.DB, channel map[string]any, gatewayURL, gatewayKey string) error {
	baseURL := str(channel["base_url"])
	keyValue := "free"
	if needsGateway, _ := channel["requires_gateway"].(bool); needsGateway {
		gatewayURL = strings.TrimSpace(gatewayURL)
		if gatewayURL == "" {
			gatewayURL = str(channel["default_gateway_url"])
		}
		if gatewayURL == "" {
			return fmt.Errorf("未找到本地网关：请填写网关地址（gateway_base_url）")
		}
		if gatewayKey == "" {
			gatewayKey = str(channel["default_gateway_key"])
		}
		baseURL = strings.TrimRight(gatewayURL, "/")
		if gatewayKey != "" {
			keyValue = gatewayKey
		}
	}
	channelID := str(channel["id"])
	var provider models.Provider
	if err := db.Where("name = ?", channel["name"]).First(&provider).Error; err != nil {
		provider = models.Provider{
			Name: firstStr(channel["name"], channelID), Protocol: "openai", BaseURL: baseURL,
			AuthType: "none", Description: "Joined free channel: " + channelID, IsActive: true,
		}
		if err := db.Create(&provider).Error; err != nil {
			return err
		}
	} else {
		provider.BaseURL = baseURL
		if err := db.Save(&provider).Error; err != nil {
			return err
		}
	}
	var key models.ApiKey
	if err := db.Where("provider_id = ?", provider.ID).First(&key).Error; err != nil {
		enc, err := crypto.EncryptValue(keyValue)
		if err != nil {
			return err
		}
		key = models.ApiKey{
			ProviderID: provider.ID, KeyValue: enc, Alias: "free-" + channelID,
			Status: "active", Weight: 1,
		}
		if err := db.Create(&key).Error; err != nil {
			return err
		}
	}
	rows, _ := channel["models"].([]map[string]any)
	for _, m := range rows {
		mid := str(m["model_id"])
		if mid == "" {
			continue
		}
		var existing models.ModelRow
		if db.Where("provider_id = ? AND model_id = ?", provider.ID, mid).First(&existing).Error == nil {
			continue
		}
		_ = db.Create(&models.ModelRow{
			ProviderID: provider.ID, ModelID: mid,
			DisplayName: firstStr(m["display_name"], mid), ModelType: "text", IsActive: true,
		}).Error
	}
	return nil
}
