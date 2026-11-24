// Package peripherals 对应 Python 的周边端点（provider 模板 / 在线平台 /
// 免费模型 / 云端元数据 / 自更新 / 监控）。
package peripherals

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed data/supported_providers.json
var supportedRaw []byte

//go:embed data/hot_providers.json
var hotRaw []byte

//go:embed data/online_providers.json
var onlineRaw []byte

func decodeArray(raw []byte) []map[string]any {
	var out []map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return []map[string]any{}
	}
	return out
}

// Supported 返回支持平台模板（可按 protocol / search 过滤）。
func Supported(protocol, search string) []map[string]any {
	out := []map[string]any{}
	for _, item := range decodeArray(supportedRaw) {
		if protocol != "" && str(item["protocol"]) != protocol {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(str(item["name"])+" "+str(item["id"])), strings.ToLower(search)) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// SupportedDetail 返回单个平台模板。
func SupportedDetail(id string) (map[string]any, bool) {
	for _, item := range decodeArray(supportedRaw) {
		if str(item["id"]) == id {
			return item, true
		}
	}
	return nil, false
}

// HotProviders 返回热门平台清单。
func HotProviders() any {
	var out any
	_ = json.Unmarshal(hotRaw, &out)
	return out
}

// OnlineProviders 返回内置在线平台缓存。
func OnlineProviders() map[string]any {
	var out map[string]any
	if json.Unmarshal(onlineRaw, &out) != nil {
		return map[string]any{"source": "", "updated_at": "", "count": 0, "providers": []any{}}
	}
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return s
}
