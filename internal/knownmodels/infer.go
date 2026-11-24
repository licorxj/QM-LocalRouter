// Package knownmodels 对应 Python 端 app/utils/known_models.py（能力推断纯函数）。
// 数据文件 data.go 由脚本从 Python 源码生成，确保 84 条模型元数据零偏差。
package knownmodels

import "strings"

// GetKnownModelParams 对应 get_known_model_params：精确命中 → 前缀包含 → 空。
func GetKnownModelParams(modelID string) (KnownParams, bool) {
	if p, ok := KNOWN_MODELS[modelID]; ok {
		return p, true
	}
	base := modelID
	if i := strings.Index(base, "-0"); i >= 0 {
		base = base[:i]
	}
	for knownID, params := range KNOWN_MODELS {
		if strings.HasPrefix(modelID, knownID) || strings.HasPrefix(knownID, base) {
			return params, true
		}
	}
	return KnownParams{}, false
}

// DetectModelType 对应 detect_model_type。
func DetectModelType(modelID string) string {
	mid := strings.ToLower(modelID)
	if containsAny(mid, "embedding", "embed") {
		return "embedding"
	}
	if containsAny(mid, "dall-e", "image", "flux", "stable-diffusion", "midjourney") {
		return "image"
	}
	if containsAny(mid, "tts", "whisper", "speech") {
		return "tts"
	}
	if containsAny(mid, "video", "sora", "kling", "veo") {
		return "video"
	}
	return "text"
}

var modelTypes = []string{"text", "image", "video", "tts", "embedding"}

var typeAliases = map[string]string{
	"audio": "tts", "speech": "tts", "embeddings": "embedding", "vision": "text",
}

// visionHints / searchHints / nonToolHints 与 Python 端同名常量逐项一致。
var visionHints = []string{
	"vision", "-vl", "vl-", "omni", "llava", "pixtral", "internvl", "glm-4v", "4v-",
	"gpt-4o", "gpt-4.1", "gemini", "claude-3", "claude-sonnet", "claude-opus",
	"qwen2-vl", "qwen2.5-vl", "qvq", "molmo", "minicpm-v",
}
var searchHints = []string{"search", "sonar", "perplexity"}
var nonToolHints = []string{
	"rerank", "bge", "jina", "chirp", "whisper", "tts", "speech", "music",
	"image", "video", "sora", "kling", "veo", "flux", "dall-e",
	"stable-diffusion", "midjourney", "midi", "separation", "embedding", "embed",
}

// NormalizeModelTypes 对应 normalize_model_types。
func NormalizeModelTypes(value any) []string {
	var raw []string
	switch v := value.(type) {
	case string:
		v = strings.ReplaceAll(v, "，", ",")
		raw = strings.Split(v, ",")
	case []string:
		raw = v
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				raw = append(raw, s)
			}
		}
	}
	out := []string{}
	seen := map[string]bool{}
	for _, item := range raw {
		t := strings.ToLower(strings.TrimSpace(item))
		if alias, ok := typeAliases[t]; ok {
			t = alias
		}
		if containsStr(modelTypes, t) && !seen[t] {
			out = append(out, t)
			seen[t] = true
		}
	}
	if len(out) == 0 {
		return []string{"text"}
	}
	return out
}

// upstreamModalities 对应 _upstream_modalities：读取上游声明的输入/输出模态。
func upstreamModalities(item map[string]any) ([]string, []string) {
	toStringSlice := func(v any) []string {
		out := []string{}
		switch x := v.(type) {
		case []string:
			for _, s := range x {
				out = append(out, strings.ToLower(s))
			}
		case []any:
			for _, e := range x {
				if s, ok := e.(string); ok {
					out = append(out, strings.ToLower(s))
				}
			}
		}
		return out
	}
	arch, _ := item["architecture"].(map[string]any)
	mods, _ := item["modalities"].(map[string]any)
	inputs := toStringSlice(arch["input_modalities"])
	if len(inputs) == 0 {
		inputs = toStringSlice(item["input_modalities"])
	}
	if len(inputs) == 0 {
		inputs = toStringSlice(mods["input"])
	}
	outputs := toStringSlice(arch["output_modalities"])
	if len(outputs) == 0 {
		outputs = toStringSlice(item["output_modalities"])
	}
	if len(outputs) == 0 {
		outputs = toStringSlice(mods["output"])
	}
	return inputs, outputs
}

// InferModelTypes 对应 infer_model_types。
func InferModelTypes(modelID string, item map[string]any) []string {
	_, outputs := upstreamModalities(item)
	methods := []string{}
	if raw, ok := item["supportedGenerationMethods"].([]any); ok {
		for _, m := range raw {
			if s, ok := m.(string); ok {
				methods = append(methods, strings.ToLower(s))
			}
		}
	}
	types := []string{}
	if anyContains(methods, "embed") || anyContains(outputs, "embed") {
		types = append(types, "embedding")
	}
	if containsStr(outputs, "image") {
		types = append(types, "image")
	}
	if containsStr(outputs, "video") {
		types = append(types, "video")
	}
	for _, o := range outputs {
		if o == "audio" || o == "speech" || o == "tts" {
			types = append(types, "tts")
			break
		}
	}
	if containsStr(outputs, "text") {
		types = append(types, "text")
	}
	if len(types) == 0 {
		types = []string{DetectModelType(modelID)}
	}
	return NormalizeModelTypes(types)
}

// Capabilities 对应 infer_model_capabilities 的返回值。
type Capabilities struct {
	SupportsVision bool `json:"supports_vision"`
	SupportsSearch bool `json:"supports_search"`
	SupportsTools  bool `json:"supports_tools"`
}

// InferModelCapabilities 对应 infer_model_capabilities。
func InferModelCapabilities(modelID string, item map[string]any, isMultimodal bool) Capabilities {
	inputs, _ := upstreamModalities(item)
	caps, _ := item["capabilities"].(map[string]any)
	params := []string{}
	if raw, ok := item["supported_parameters"].([]any); ok {
		for _, p := range raw {
			if s, ok := p.(string); ok {
				params = append(params, strings.ToLower(s))
			}
		}
	}
	if len(params) == 0 {
		if raw, ok := item["parameters"].([]any); ok {
			for _, p := range raw {
				if s, ok := p.(string); ok {
					params = append(params, strings.ToLower(s))
				}
			}
		}
	}
	mid := strings.ToLower(modelID)

	vision := isMultimodal || containsStr(inputs, "image") ||
		boolValue(item["supports_images"]) || boolValue(caps["vision"]) ||
		containsStr(params, "vision") || containsAny(mid, visionHints...)

	declaredTools := nestedBool(caps["tools"], "supported") ||
		boolValue(item["supports_tools"]) || containsStr(params, "tools") || containsStr(params, "tool_choice")
	types := InferModelTypes(modelID, item)
	textChat := containsStr(types, "text") && !containsAnySlice(types, "image", "video", "tts", "embedding")
	tools := declaredTools || (textChat && !containsAny(mid, nonToolHints...))

	search := nestedBool(caps["web_search"], "supported") || boolValue(item["supports_search"]) ||
		containsAnyStr(params, "web_search", "search", "search_preview") || containsAny(mid, searchHints...)

	// 纯嵌入模型没有识图语义（命名兜底会误判）
	if vision && equalSlice(InferModelTypes(modelID, item), []string{"embedding"}) {
		vision = false
	}
	return Capabilities{SupportsVision: vision, SupportsSearch: search, SupportsTools: tools}
}

// PrimaryModelType 对应 primary_model_type：媒体类型优先。
func PrimaryModelType(types []string) string {
	for _, t := range []string{"image", "video", "tts", "embedding"} {
		if containsStr(types, t) {
			return t
		}
	}
	return "text"
}

// ---- helpers ----

func containsAny(s string, hints ...string) bool {
	for _, h := range hints {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func containsAnyStr(list []string, vals ...string) bool {
	for _, v := range vals {
		if containsStr(list, v) {
			return true
		}
	}
	return false
}

func containsAnySlice(list []string, vals ...string) bool { return containsAnyStr(list, vals...) }

func anyContains(list []string, substr string) bool {
	for _, x := range list {
		if strings.Contains(x, substr) {
			return true
		}
	}
	return false
}

func equalSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func boolValue(v any) bool {
	b, _ := v.(bool)
	return b
}

func nestedBool(v any, key string) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	return boolValue(m[key])
}
