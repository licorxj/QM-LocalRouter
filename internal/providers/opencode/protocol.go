// Package opencode 对应 Python app/services/opencode.py。
//
// OpenCode 自带本地 HTTP 服务端（opencode serve，默认 127.0.0.1:4096），
// 走 session / message / SSE event 协议，不是标准 OpenAI 端点。
// SSE 是嵌套 payload，每个事件推送两次（sync 重复），delta 不带 type
// 需靠 partID 回查，工具执行期间会发中间态 finish:stop——这些坑都在 collect 里处理。
package opencode

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/licorxj/localrouter/internal/adapter"
)

type M = adapter.M

const (
	defaultBaseURL = "http://127.0.0.1:4096"
	defaultModel   = "opencode/ling-3.1-flash-free"
	firstDeltaTimeout = 120 * time.Second
	idleTimeout       = 45 * time.Second
)

var (
	effortMap = map[string]string{
		"none": "none", "minimal": "none", "low": "low",
		"medium": "medium", "high": "high", "xhigh": "high",
	}
	toolCallRE = regexp.MustCompile(`(?s)<tool_call>\s*(.*?)\s*</tool_call>`)
)

var (
	nowUnix  = func() int64 { return time.Now().Unix() }
	newUUID  = func() string { return strings.ToLower(uuid.NewString()) }
)

// OpenCodeError 对应 OpenCodeError。
type OpenCodeError struct {
	Status  int
	Message string
	Code    string
}

func (e *OpenCodeError) Error() string { return e.Message }

func errorMessage(err any) string {
	switch e := err.(type) {
	case string:
		return e
	case M:
		data := asM(e["data"])
		if data != nil {
			if msg := asStr(data["message"]); msg != "" {
				return msg
			}
		}
		if msg := asStr(e["message"]); msg != "" {
			return msg
		}
		b, _ := json.Marshal(e)
		return string(b)
	default:
		if err == nil {
			return "None" // Python str(None)
		}
		return fmt.Sprint(err)
	}
}

// AuthHeader 对应 _auth_header。
func AuthHeader(password string) M {
	if password == "" {
		return M{}
	}
	token := base64.StdEncoding.EncodeToString([]byte("opencode:" + password))
	return M{"Authorization": "Basic " + token}
}

func normalizeEffort(v string) any {
	if v == "" {
		return nil
	}
	if mapped, ok := effortMap[strings.ToLower(v)]; ok {
		return mapped
	}
	return nil
}

func shortID() string {
	h := strings.ReplaceAll(newUUID(), "-", "")
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func toolCallID() string {
	h := strings.ReplaceAll(newUUID(), "-", "")
	if len(h) > 16 {
		return h[:16]
	}
	return h
}

// normalizeText 对应 _normalize_text。
func normalizeText(content any) string {
	switch c := content.(type) {
	case nil:
		return ""
	case string:
		return c
	case []any:
		parts := []string{}
		for _, p := range c {
			switch v := p.(type) {
			case string:
				parts = append(parts, v)
			case M:
				if v["type"] == "text" || v["type"] == "input_text" {
					if t, ok := v["text"].(string); ok {
						parts = append(parts, t)
					}
				}
			}
		}
		out := []string{}
		for _, p := range parts {
			if p != "" {
				out = append(out, p)
			}
		}
		return strings.Join(out, "\n")
	default:
		return fmt.Sprint(content)
	}
}

// extractImageParts 对应 _extract_image_parts。
func extractImageParts(content any) []M {
	parts, ok := content.([]any)
	if !ok {
		return []M{}
	}
	out := []M{}
	for _, raw := range parts {
		b := asM(raw)
		if b == nil {
			continue
		}
		switch asStr(b["type"]) {
		case "image_url":
			url := ""
			if iu := asM(b["image_url"]); iu != nil {
				url = asStr(iu["url"])
			} else if s, ok := b["image_url"].(string); ok {
				url = s
			}
			if url == "" {
				continue
			}
			mime := "image/png"
			if strings.HasPrefix(url, "data:") {
				seg := strings.SplitN(url[5:], ";", 2)[0]
				seg = strings.SplitN(seg, ",", 2)[0]
				if seg != "" {
					mime = seg
				}
			}
			out = append(out, M{"type": "file", "mime": mime, "filename": "image.png", "url": url})
		case "image":
			src := asM(b["source"])
			if src == nil {
				continue
			}
			media := asStr(src["media_type"])
			if media == "" {
				media = "image/png"
			}
			url := ""
			if asStr(src["type"]) == "base64" {
				url = "data:" + media + ";base64," + asStr(src["data"])
			} else {
				url = asStr(src["url"])
			}
			if url != "" {
				out = append(out, M{"type": "file", "mime": media, "filename": "image.png", "url": url})
			}
		}
	}
	if len(out) == 0 {
		return []M{} // Python 返回 []
	}
	return out
}

// ResolveModel 对应 _resolve_model。
func ResolveModel(modelID string) M {
	if modelID == "" || !strings.Contains(modelID, "/") {
		mid := modelID
		if mid == "" {
			mid = strings.Split(defaultModel, "/")[1]
		}
		return M{"providerID": "opencode", "modelID": mid}
	}
	parts := strings.SplitN(modelID, "/", 2)
	return M{"providerID": parts[0], "modelID": parts[1]}
}

// ToolRegistry 对应 _tool_registry。
func ToolRegistry(tools []any) []M {
	registry := []M{}
	for _, raw := range tools {
		t := asM(raw)
		if t == nil {
			continue
		}
		fn := asM(t["function"])
		if fn == nil {
			fn = M{}
		}
		name := asStr(fn["name"])
		if name == "" {
			name = asStr(t["name"])
		}
		if name == "" {
			continue
		}
		params := fn["parameters"]
		if params == nil {
			params = M{}
		}
		desc := asStr(fn["description"])
		if desc == "" {
			desc = asStr(t["description"])
		}
		registry = append(registry, M{
			"name": name, "namespaced_name": "ext_" + name,
			"description": desc, "parameters": params,
		})
	}
	return registry
}

// ToolSystemSection 对应 _tool_system_section。
func ToolSystemSection(registry []M, forced string) string {
	if len(registry) == 0 {
		return ""
	}
	lines := []string{
		"你可以使用以下工具。需要调用工具时，必须输出如下格式的块（可多个，块外不要写其它内容）：",
		"",
		"<tool_call>",
		`{"name": "<工具名>", "arguments": {<参数 JSON 对象>}}`,
		"</tool_call>",
		"",
		"可用工具：",
	}
	for _, item := range registry {
		schema := jsonDumpsPy(item["parameters"])
		desc := asStr(item["description"])
		if desc == "" {
			desc = "（无描述）"
		}
		lines = append(lines, fmt.Sprintf("- %s：%s", asStr(item["name"]), desc))
		lines = append(lines, fmt.Sprintf("  参数 schema：%s", schema))
	}
	if forced != "" {
		lines = append(lines, "")
		lines = append(lines, fmt.Sprintf("本次必须调用工具 `%s`，直接输出对应的 <tool_call> 块，不要回答其它内容。", forced))
	}
	return strings.Join(lines, "\n")
}

// jsonDumpsPy 对应 json.dumps(obj, ensure_ascii=False)（默认带空格）。
func jsonDumpsPy(v any) string {
	if v == nil {
		return "{}"
	}
	if s, ok := v.(string); ok {
		b, _ := json.Marshal(s)
		return string(b)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	// Python json.dumps 保插入序，schema 通常 {"type":..., "properties":...}；
	// Go map 会按字母序，把 type 提前以匹配。
	if m, ok := v.(M); ok {
		if _, hasType := m["type"]; hasType && len(m) > 1 {
			var parts []string
			parts = append(parts, `"type": `+jsonDumpsPy(m["type"]))
			keys := []string{}
			for k := range m {
				if k != "type" {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				parts = append(parts, jsonDumpsPy(k)+`: `+jsonDumpsPy(m[k]))
			}
			return "{" + strings.Join(parts, ", ") + "}"
		}
	}
	return spacedJSON(b)
}

func spacedJSON(raw []byte) string {
	var b strings.Builder
	inStr, escaped := false, false
	for _, c := range string(raw) {
		if inStr {
			b.WriteRune(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
			b.WriteRune(c)
		case ':':
			b.WriteString(": ")
		case ',':
			b.WriteString(", ")
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// ParseToolCalls 对应 _parse_tool_calls（返回剩余正文 + tool_calls）。
func ParseToolCalls(text string, registry []M) (string, []M) {
	if text == "" || len(registry) == 0 {
		return text, nil
	}
	valid := map[string]bool{}
	for _, item := range registry {
		valid[asStr(item["name"])] = true
	}
	calls := []M{}
	for _, match := range toolCallRE.FindAllStringSubmatch(text, -1) {
		if len(match) < 2 {
			continue
		}
		var obj any
		if json.Unmarshal([]byte(strings.TrimSpace(match[1])), &obj) != nil {
			continue
		}
		var objs []any
		switch v := obj.(type) {
		case []any:
			objs = v
		case M:
			objs = []any{v}
		default:
			continue
		}
		for _, raw := range objs {
			one := asM(raw)
			if one == nil {
				continue
			}
			name := asStr(one["name"])
			if !valid[name] {
				continue
			}
			args := one["arguments"]
			var argStr string
			if s, ok := args.(string); ok {
				argStr = s
			} else {
				argStr = jsonDumpsPy(args)
			}
			calls = append(calls, M{
				"index": len(calls), "id": "call_" + toolCallID(), "type": "function",
				"function": M{"name": name, "arguments": argStr},
			})
		}
	}
	clean := text
	if len(calls) > 0 {
		clean = strings.TrimSpace(toolCallRE.ReplaceAllString(clean, ""))
	}
	return clean, calls
}

// BuildParts 对应 _build_parts（返回 system + parts）。
func BuildParts(messages []any) (any, []M) {
	systemChunks := []string{}
	parts := []M{}
	for _, raw := range messages {
		m := asM(raw)
		if m == nil {
			continue
		}
		role := strings.ToLower(asStr(m["role"]))
		if role == "" {
			role = "user"
		}
		content := m["content"]
		if role == "system" {
			if text := normalizeText(content); text != "" {
				systemChunks = append(systemChunks, text)
			}
			continue
		}
		if role == "tool" {
			name := asStr(m["name"])
			if name == "" {
				name = asStr(m["tool_call_id"])
			}
			if name == "" {
				name = "tool"
			}
			if text := normalizeText(content); text != "" {
				parts = append(parts, M{"type": "text", "text": "TOOL_RESULT[" + name + "]: " + text})
			}
			continue
		}
		text := normalizeText(content)
		images := extractImageParts(content)
		if text == "" && len(images) == 0 {
			continue
		}
		if text != "" {
			parts = append(parts, M{"type": "text", "text": strings.ToUpper(role) + ": " + text})
		}
		parts = append(parts, images...)
	}
	var system any
	if len(systemChunks) > 0 {
		system = strings.Join(systemChunks, "\n\n")
	}
	return system, parts
}

// PollSnapshot 对应 _poll_snapshot。
func PollSnapshot(data any) M {
	var messages []any
	switch d := data.(type) {
	case []any:
		messages = d
	case M:
		if arr, ok := d["messages"].([]any); ok {
			messages = arr
		}
	}
	content, reasoning := "", ""
	var errVal any = nil
	finish := ""
	completed := false
	for i := len(messages) - 1; i >= 0; i-- {
		entry := asM(messages[i])
		if entry == nil {
			continue
		}
		info := asM(entry["info"])
		if info == nil || asStr(info["role"]) != "assistant" {
			continue
		}
		for _, p := range asS(entry["parts"]) {
			pm := asM(p)
			if pm == nil {
				continue
			}
			if asStr(pm["type"]) == "text" {
				content += asStr(pm["text"])
			} else if asStr(pm["type"]) == "reasoning" {
				reasoning += asStr(pm["text"])
			}
		}
		if v, ok := info["error"]; ok && v != nil {
			errVal = v
		}
		finish = asStr(info["finish"])
		if t := asM(info["time"]); t != nil {
			if c, ok := t["completed"].(bool); ok {
				completed = c
			}
		}
		break
	}
	done := (finish != "" && finish != "tool") || completed || errVal != nil
	return M{"content": content, "reasoning": reasoning, "error": errVal, "done": done}
}

func asStr(v any) string {
	s, _ := v.(string)
	return s
}
func asM(v any) M {
	if m, ok := v.(M); ok {
		return m
	}
	return nil
}
func asS(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}
