// multi.go 对应 Python proxy.py 的 /v1/multi/* 多目标转发。
package routers

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/adapter"
	"github.com/licorxj/localrouter/internal/balancer"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/forward"
	"github.com/licorxj/localrouter/internal/models"
)

type multiTarget struct {
	Strategy   string
	ProviderID int
	ModelID    string
}

func parseMultiTargets(raw any) []multiTarget {
	out := []multiTarget{}
	for _, item := range asSliceAny(raw) {
		m, ok := item.(adapter.M)
		if !ok {
			m, ok = item.(map[string]any)
		}
		if !ok {
			continue
		}
		t := multiTarget{}
		if s, ok := m["strategy"].(string); ok {
			t.Strategy = s
		}
		if v, ok := m["provider_id"]; ok {
			switch n := v.(type) {
			case float64:
				t.ProviderID = int(n)
			case int:
				t.ProviderID = n
			case string:
				t.ProviderID, _ = strconv.Atoi(n)
			}
		}
		t.ModelID, _ = m["model_id"].(string)
		if t.ModelID == "" {
			t.ModelID, _ = m["model"].(string)
		}
		out = append(out, t)
	}
	return out
}

func asSliceAny(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	}
	return nil
}

func multiLabel(t multiTarget) string {
	if t.Strategy != "" {
		return t.Strategy
	}
	return "provider_id:" + strconv.Itoa(t.ProviderID)
}

func resolveMultiTarget(db *gorm.DB, t multiTarget) (*models.Provider, *models.ModelRow, *models.Strategy, string, error) {
	if t.Strategy != "" {
		var strategy models.Strategy
		if err := db.Where("name = ? AND is_active = ?", t.Strategy, true).First(&strategy).Error; err != nil {
			return nil, nil, nil, multiLabel(t), fmt.Errorf("Strategy '%s' not found", t.Strategy)
		}
		rule := balancer.SelectRule(db, &strategy, nil)
		if rule == nil {
			return nil, nil, nil, multiLabel(t), fmt.Errorf("No active rules in strategy")
		}
		var provider models.Provider
		var model models.ModelRow
		if err := db.First(&provider, rule.ProviderID).Error; err != nil ||
			db.First(&model, rule.ModelID).Error != nil {
			return nil, nil, nil, multiLabel(t), fmt.Errorf("Provider or model not found")
		}
		return &provider, &model, &strategy, t.Strategy, nil
	}
	if t.ProviderID <= 0 {
		return nil, nil, nil, "invalid", fmt.Errorf("Invalid target format")
	}
	var provider models.Provider
	if err := db.First(&provider, t.ProviderID).Error; err != nil || !provider.IsActive {
		return nil, nil, nil, multiLabel(t), fmt.Errorf("Provider not found or inactive")
	}
	var model models.ModelRow
	if err := db.Where("provider_id = ? AND is_active = ? AND (model_id = ? OR display_name = ?)",
		provider.ID, true, t.ModelID, t.ModelID).First(&model).Error; err != nil {
		return nil, nil, nil, multiLabel(t), fmt.Errorf("Model '%s' not found", t.ModelID)
	}
	return &provider, &model, nil, provider.Name + "/" + model.ModelID, nil
}

func multiKey(db *gorm.DB, provider *models.Provider, strategy *models.Strategy) (*models.ApiKey, string, error) {
	var key *models.ApiKey
	var err error
	if strategy != nil {
		key, err = balancer.SelectKeyForProvider(db, provider.ID, strategy,
			provider.KeyStrategy, provider.KeySwitchMode, provider.KeyRPMThreshold, provider.KeyCountThreshold)
	} else {
		key, err = balancer.SelectKeyForProvider(db, provider.ID, nil,
			provider.KeyStrategy, provider.KeySwitchMode, provider.KeyRPMThreshold, provider.KeyCountThreshold)
	}
	if err != nil || key == nil {
		return nil, "", fmt.Errorf("No active API key for %s", provider.Name)
	}
	plain, err := crypto.DecryptValue(key.KeyValue)
	if err != nil {
		return nil, "", fmt.Errorf("密钥解密失败: %v", err)
	}
	return key, plain, nil
}

func multiRequestBody(body adapter.M) adapter.M {
	out := adapter.M{}
	if messages := body["messages"]; messages != nil {
		out["messages"] = messages
	}
	if options := asMapAny(body["options"]); options != nil {
		for k, v := range options {
			out[k] = v
		}
	}
	return out
}

func asMapAny(v any) adapter.M {
	if m, ok := v.(adapter.M); ok {
		return m
	}
	return nil
}

func multiTimeout(strategy *models.Strategy) int {
	if strategy != nil && strategy.Timeout > 0 {
		return strategy.Timeout
	}
	return 120
}

func multiContent(result *forward.UpstreamResult) string {
	choices, _ := result.Completion["choices"].([]any)
	if len(choices) == 0 {
		return ""
	}
	m, _ := choices[0].(adapter.M)
	msg := asMapAny(m["message"])
	s, _ := msg["content"].(string)
	return s
}

// multiChatEndpoint 对应 /v1/multi/chat/completions：逐目标聚合结果（不并行）。
func multiChatEndpoint(c *gin.Context, db *gorm.DB) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	targets := parseMultiTargets(body["targets"])
	if len(targets) == 0 {
		apiError(c, http.StatusBadRequest, "No targets specified")
		return
	}
	if len(asSliceAny(body["messages"])) == 0 {
		apiError(c, http.StatusBadRequest, "No messages provided")
		return
	}
	forwardBody := multiRequestBody(body)
	results := []any{}
	for _, target := range targets {
		provider, model, strategy, label, err := resolveMultiTarget(db, target)
		if err != nil {
			results = append(results, adapter.M{"target": multiLabel(target), "success": false, "error": truncateStr(err.Error(), 500)})
			continue
		}
		key, plain, err := multiKey(db, provider, strategy)
		if err != nil {
			results = append(results, adapter.M{"target": multiLabel(target), "success": false, "error": truncateStr(err.Error(), 500)})
			continue
		}
		result, err := forward.ForwardOnce(c.Request.Context(), db, provider, model, key, plain, forwardBody, multiTimeout(strategy))
		if err != nil {
			results = append(results, adapter.M{"target": multiLabel(target), "success": false, "error": truncateStr(err.Error(), 500)})
			continue
		}
		if result.StatusCode >= 400 {
			results = append(results, adapter.M{
				"target": multiLabel(target), "success": false,
				"error": truncateStr(string(result.Body), 500),
			})
			continue
		}
		results = append(results, adapter.M{
			"target": label, "success": true, "provider": provider.Name,
			"model": model.ModelID, "content": multiContent(result),
		})
	}
	c.JSON(http.StatusOK, adapter.M{"results": results})
}

// multiStreamEndpoint 对应 /v1/multi/stream/chat/completions：返回第一个成功目标的 SSE。
func multiStreamEndpoint(c *gin.Context, db *gorm.DB) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	targets := parseMultiTargets(body["targets"])
	if len(targets) == 0 {
		apiError(c, http.StatusBadRequest, "No targets specified")
		return
	}
	if len(asSliceAny(body["messages"])) == 0 {
		apiError(c, http.StatusBadRequest, "No messages provided")
		return
	}
	forwardBody := multiRequestBody(body)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Minute)
	defer cancel()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	flusher, _ := c.Writer.(http.Flusher)

	for _, target := range targets {
		provider, model, strategy, label, err := resolveMultiTarget(db, target)
		if err != nil {
			continue
		}
		key, plain, err := multiKey(db, provider, strategy)
		if err != nil {
			continue
		}
		var buf bytes.Buffer
		_, _, err = forward.ForwardStream(ctx, &buf, provider, model, key, plain, forwardBody, multiTimeout(strategy))
		if err != nil || buf.Len() == 0 {
			continue
		}
		_, _ = c.Writer.Write([]byte("target: " + label + "\n"))
		_, _ = c.Writer.Write(buf.Bytes())
		_, _ = c.Writer.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		return
	}
	_, _ = c.Writer.Write([]byte(`data: {"error": "All targets failed"}` + "\n\n"))
	_, _ = c.Writer.Write([]byte("data: [DONE]\n\n"))
	if flusher != nil {
		flusher.Flush()
	}
}
