// Package cline 对应 Python app/services/cline.py。
//
// Cline 不是标准 OpenAI 端点：需要 workos Bearer + 客户端指纹头，
// 免费通道必须强制上游 stream 再聚合，且请求体禁止携带 max_tokens。
package cline

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/licorxj/localrouter/internal/adapter"
)

type M = adapter.M

const (
	// APIBase 是 cline2api 的真实端点（含 /api/v1）。
	APIBase = "https://api.cline.bot/api/v1"
	// DefaultModel 是官方免费通道默认模型。
	DefaultModel = "cline-free/deepseek-v4.1-flash"
)

var forceStreamPrefixes = []string{"deepseek/", "cline-free/", "cline-pass/"}

var freeWhitelist = []string{
	"deepseek/deepseek-v4-flash",
	"deepseek/deepseek-v4-flash-0731",
	"z-ai/glm-5.3-flash",
	"z-ai/glm-5.2:free",
	"xiaomi/mimo-v2.5",
	"minimax/minimax-m3",
	"poolside/laguna-s-2.1",
	"cline-free/deepseek-v4.1-flash",
	"cline-free/muse-spark-1.3-contributor",
	"cline-free/solar-pro4",
}

var (
	nowUnix    = func() int64 { return time.Now().Unix() }
	newShortID = func() string {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		return hex.EncodeToString(b)
	}
)

// ClineError 对应 Python ClineError。
type ClineError struct {
	Status  int
	Message string
	Code    string
}

func (e *ClineError) Error() string { return e.Message }

// ShortID / SessionID 对应 _short_id / _session_id。
func ShortID() string   { return newShortID() }
func SessionID() string { return "sess_" + newShortID() }

// Unwrap 剥掉上游偶发的 {data:{...}} 包装，只在 data 看起来像 completion 时剥。
func Unwrap(obj any) any {
	m := asM(obj)
	if m == nil {
		return obj
	}
	d := asM(m["data"])
	if d == nil {
		return obj
	}
	if truthy(d["choices"]) || truthy(d["id"]) || truthy(d["usage"]) {
		return d
	}
	return obj
}

// Headers 返回 Cline 客户端指纹头（免费模型缺这些头会 403）。
func Headers(accessToken, sessionID string) M {
	return M{
		"Authorization":      "Bearer workos:" + accessToken,
		"Content-Type":       "application/json",
		"User-Agent":         "Cline/3.0.47",
		"HTTP-Referer":       "https://cline.bot",
		"X-Title":            "Cline",
		"X-IS-MULTIROOT":     "false",
		"X-CLIENT-TYPE":      "cline-sdk",
		"X-CLIENT-VERSION":   "3.0.47",
		"X-PLATFORM":         "terminal",
		"X-PLATFORM-VERSION": "3.0.47",
		"X-CORE-VERSION":     "0.0.66",
		"X-Task-ID":          sessionID,
	}
}

// ForceStream 判断非流式请求是否要强制上游 stream（免费通道非流式被限流）。
func ForceStream(modelID string, stream bool) bool {
	if stream {
		return false
	}
	for _, p := range forceStreamPrefixes {
		if strings.HasPrefix(modelID, p) {
			return true
		}
	}
	return false
}

// BuildBody 对应 _build_body：构造请求体并剥离 max_tokens。
func BuildBody(messages []any, modelID string, stream bool, temperature *float64, reasoningEffort string, extra M) M {
	if messages == nil {
		messages = []any{}
	}
	effort := reasoningEffort
	if effort == "" {
		effort = "high"
	}
	body := M{
		"model":            modelID,
		"session_id":       SessionID(),
		"reasoning_effort": effort,
		"messages":         messages,
	}
	for _, k := range []string{"temperature", "top_p", "tools", "tool_choice", "stop",
		"presence_penalty", "frequency_penalty", "response_format",
		"user", "n", "seed"} {
		if v, ok := extra[k]; ok && v != nil {
			body[k] = v
		}
	}
	if temperature != nil {
		body["temperature"] = *temperature
	}
	if stream {
		body["stream"] = true
	}
	delete(body, "max_tokens")
	delete(body, "max_completion_tokens")
	return body
}

// FilterModels 对应 list_models 的过滤/补字段逻辑（纯函数，便于黄金样本对照）。
func FilterModels(dataObj, recommendedObj any) []M {
	out := []M{}
	seen := map[string]bool{}
	data := asM(dataObj)
	if data != nil {
		for _, item := range asList(data["data"]) {
			m := asM(item)
			if m == nil {
				// Python 在 m.get("id") 处抛异常，整个 try 块提前结束（保留已收集项）。
				break
			}
			mid := asStr(m["id"])
			if mid == "" || strings.HasSuffix(mid, ":batch") {
				continue
			}
			if !strings.HasSuffix(mid, ":free") && !containsStr(freeWhitelist, mid) {
				continue
			}
			if seen[mid] {
				continue
			}
			seen[mid] = true
			out = append(out, M{"id": mid, "owned_by": "cline"})
		}
	}
	rec := asM(recommendedObj)
	if rec != nil {
		for _, item := range asList(rec["free"]) {
			m := asM(item)
			if m == nil {
				break // 同上：非字典项会让 Python 的 try 块提前结束
			}
			mid := asStr(m["id"])
			if mid == "" || seen[mid] {
				continue
			}
			seen[mid] = true
			out = append(out, M{"id": mid, "owned_by": "cline"})
		}
	}
	for _, m := range out {
		m["object"] = "model"
		m["created"] = 1704067200
		m["name"] = m["id"]
	}
	return out
}

// HealthOK 对应 health() 的状态码判定。
func HealthOK(status int) bool { return status == 200 }

// DefaultModels 返回 Python _FREE_WHITELIST 的静态副本（目录拉取失败时的参考）。
func DefaultModels() []M {
	out := make([]M, 0, len(freeWhitelist))
	for _, id := range freeWhitelist {
		out = append(out, M{
			"id": id, "object": "model", "created": 1704067200,
			"name": id, "owned_by": "cline",
		})
	}
	return out
}

// NormalizeCompletion 对应 _normalize_completion（非流式 JSON 分支）。
func NormalizeCompletion(data M, modelID string) M {
	generated := "chatcmpl-" + newShortID()
	choices := make([]any, 0)
	for _, raw := range asList(data["choices"]) {
		ch := asM(raw)
		if ch == nil {
			ch = M{}
		}
		ch = cloneM(ch)
		if msg := asM(ch["message"]); msg != nil {
			if v, ok := msg["reasoning"]; ok {
				if _, exists := msg["reasoning_content"]; !exists {
					msg["reasoning_content"] = v
					delete(msg, "reasoning")
				}
			}
		}
		choices = append(choices, ch)
	}
	id, ok := data["id"]
	if !ok {
		id = generated
	}
	usage := data["usage"]
	if !truthy(usage) {
		usage = zeroUsage()
	}
	return M{
		"id":      id,
		"object":  "chat.completion",
		"created": nowUnix(),
		"model":   modelID,
		"choices": choices,
		"usage":   usage,
	}
}

// ParseSSELines 把 SSE 文本行解析成 JSON 对象并 unwrap，跳过空行/[DONE]/坏 JSON。
func ParseSSELines(lines []string) []M {
	out := make([]M, 0)
	for _, line := range lines {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		obj := Unwrap(parseJSON(payload))
		if m := asM(obj); m != nil {
			out = append(out, m)
		}
	}
	return out
}

// StreamChunkObjects 对应 stream_chunks 的逐帧产出（含 model 覆盖）。
func StreamChunkObjects(lines []string, modelID string) []M {
	_ = newShortID() // Python 在流开始处计算 completion_id（未使用但消耗 uuid）
	out := make([]M, 0)
	for _, obj := range ParseSSELines(lines) {
		obj["model"] = modelID
		out = append(out, obj)
	}
	return out
}

// AggregateSSE 对应 _aggregate_sse：把免费通道强制流式响应聚合为一条 completion。
func AggregateSSE(lines []string, modelID string) M {
	content := ""
	reasoning := ""
	toolCalls := map[int]M{}
	finishReason := ""
	for _, obj := range ParseSSELines(lines) {
		var choice M
		if list := asList(obj["choices"]); len(list) > 0 {
			choice = asM(list[0])
		} else {
			choice = M{}
		}
		if choice == nil {
			continue
		}
		delta := asM(choice["delta"])
		if delta == nil {
			delta = M{}
		}
		if s, ok := delta["content"].(string); ok {
			content += s
		}
		if s, ok := delta["reasoning"].(string); ok {
			reasoning += s
		}
		for _, raw := range asList(delta["tool_calls"]) {
			tc := asM(raw)
			if tc == nil {
				continue
			}
			idx := intNum(tc["index"])
			slot, ok := toolCalls[idx]
			if !ok {
				slot = M{
					"index":    idx,
					"id":       "",
					"type":     "function",
					"function": M{"name": "", "arguments": ""},
				}
				toolCalls[idx] = slot
			}
			if truthy(tc["id"]) {
				slot["id"] = tc["id"]
			}
			fn := asM(tc["function"])
			if fn == nil {
				continue
			}
			target := asM(slot["function"])
			if s, ok := fn["name"].(string); ok && s != "" {
				target["name"] = asStr(target["name"]) + s
			}
			if s, ok := fn["arguments"].(string); ok && s != "" {
				target["arguments"] = asStr(target["arguments"]) + s
			}
		}
		if s, ok := choice["finish_reason"].(string); ok && s != "" {
			finishReason = s
		}
	}

	msg := M{"role": "assistant"}
	var contentValue any
	if content != "" {
		contentValue = content
	}
	msg["content"] = contentValue
	if reasoning != "" {
		msg["reasoning_content"] = reasoning
	}
	if len(toolCalls) > 0 {
		keys := make([]int, 0, len(toolCalls))
		for k := range toolCalls {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		calls := make([]any, 0, len(keys))
		for _, k := range keys {
			calls = append(calls, toolCalls[k])
		}
		msg["tool_calls"] = calls
	}
	if content == "" && reasoning != "" {
		msg["content"] = reasoning
		delete(msg, "reasoning_content")
	}
	if finishReason == "" {
		finishReason = "stop"
	}
	return M{
		"id":      "chatcmpl-" + newShortID(),
		"object":  "chat.completion",
		"created": nowUnix(),
		"model":   modelID,
		"choices": []any{M{
			"index":                0,
			"message":              msg,
			"finish_reason":        finishReason,
			"logprobs":             nil,
			"native_finish_reason": finishReason,
		}},
		"usage": zeroUsage(),
	}
}

func zeroUsage() M {
	return M{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}
}

func parseJSON(raw string) any {
	var obj any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil
	}
	return obj
}

func asM(v any) M {
	if m, ok := v.(M); ok {
		return m
	}
	return nil
}

func asList(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case []M:
		out := make([]any, len(x))
		for i, m := range x {
			out[i] = m
		}
		return out
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	}
	return nil
}

func asStr(v any) string {
	s, _ := v.(string)
	return s
}

func intNum(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	}
	return 0
}

func truthy(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case []any:
		return len(x) > 0
	case []M:
		return len(x) > 0
	case M:
		return len(x) > 0
	}
	return true
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func cloneM(m M) M {
	b, _ := json.Marshal(m)
	var out M
	_ = json.Unmarshal(b, &out)
	if out == nil {
		return M{}
	}
	return out
}
