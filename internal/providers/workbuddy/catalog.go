package workbuddy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ListModels 对应 Python workbuddy.list_models：GET /v3/config → 可见模型 → 带区域前缀的目录项。
func ListModels(ctx context.Context, region string, credential M) ([]M, error) {
	region = NormalizeRegion(region)
	endpoint := strings.TrimRight(config(region)["endpoint"], "/") + "/v3/config"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers(region, credential) {
		req.Header.Set(k, v)
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Pragma", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, &WorkBuddyError{Status: resp.StatusCode, Message: errorText(readN(resp), resp.StatusCode)}
	}
	var payload any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	product, _ := payload.(map[string]any)
	if product == nil {
		return nil, fmt.Errorf("catalog_visibility_unavailable")
	}
	return catalogModels(region, product), nil
}

func readN(resp *http.Response) []byte {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	return b
}

func catalogModels(region string, product map[string]any) []M {
	prefix := "cn"
	if NormalizeRegion(region) == "intl" {
		prefix = "gl"
	}
	ids := map[string]bool{}
	available := map[string]bool{}
	if list, ok := product["availableModels"].([]any); ok {
		for _, raw := range list {
			if s, ok := raw.(string); ok {
				available[s] = true
			}
		}
	}
	var agent map[string]any
	agents, _ := product["agents"].([]any)
	for _, raw := range agents {
		a, _ := raw.(map[string]any)
		if a == nil {
			continue
		}
		if asStr(a["name"]) == "craft" {
			agent = a
			break
		}
		if agent == nil && containsTag(a["tags"], "default") {
			agent = a
		}
		if agent == nil && asStr(a["name"]) == "cli" {
			agent = a
		}
	}
	if agent != nil {
		if models, ok := agent["models"].([]any); ok {
			for _, raw := range models {
				if s, ok := raw.(string); ok {
					ids[s] = true
				}
			}
		}
	} else {
		for id := range available {
			ids[id] = true
		}
	}
	if len(ids) == 0 {
		return []M{}
	}
	excluded := map[string]bool{"text-to-image": true, "text-to-video": true, "image-to-video": true}
	seen := map[string]bool{}
	out := []M{}
	rows, _ := product["models"].([]any)
	for _, raw := range rows {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		id := asStr(m["id"])
		if id == "" || !ids[id] || (len(available) > 0 && !available[id]) || seen[id] {
			continue
		}
		if m["local"] == true || asStr(m["url"]) != "" || m["disabled"] == true || m["hidden"] == true || m["enabled"] == false {
			continue
		}
		if tags, ok := m["tags"].([]any); ok {
			skip := false
			for _, tag := range tags {
				if s, ok := tag.(string); ok && excluded[s] {
					skip = true
				}
			}
			if skip {
				continue
			}
		}
		seen[id] = true
		reasoning := asMap(m["reasoning"])
		efforts := []string{}
		allowed := map[string]bool{"minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true}
		if list, ok := reasoning["supportedEfforts"].([]any); ok {
			for _, raw := range list {
				if s, ok := raw.(string); ok && allowed[s] {
					efforts = append(efforts, s)
				}
			}
		}
		window := asMap(m["contextWindow"])
		maxInput := numOrZero(m["maxInputTokens"])
		out = append(out, M{
			"model_id": prefix + "/" + id, "upstream_model": id,
			"display_name": firstNonEmpty(asStr(m["name"]), id),
			"region":       prefix, "is_multimodal": m["supportsImages"] == true,
			"context_window": maxInput, "max_output_tokens": numOrZero(window["maxOutputTokens"]),
			"supports_tools":    m["supportsTools"] == true,
			"reasoning_efforts": efforts,
		})
	}
	return out
}

func containsTag(v any, tag string) bool {
	if list, ok := v.([]any); ok {
		for _, item := range list {
			if s, ok := item.(string); ok && s == tag {
				return true
			}
		}
	}
	return false
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func numOrZero(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
