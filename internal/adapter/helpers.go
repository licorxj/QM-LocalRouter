// Package adapter 对应 Python 端 app/utils/protocol_adapter.py（2025 行）。
// 纯数据转换：OpenAI / Claude Messages / Gemini / Responses API 双向转换，
// 含 tools、多模态、流式 chunk。所有函数无副作用（除外部注入的 state），
// 由 testdata/protocol/ 的黄金样本逐条对照验证。
package adapter

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ---------------------------------------------------------------------------
// 基础 helper
// ---------------------------------------------------------------------------

// M 是 JSON 对象的通用表示（等价于 Python dict）。
type M = map[string]any

// S 是 JSON 数组的通用表示。
type S = []any

func asM(v any) M {
	if m, ok := v.(M); ok {
		return m
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func asS(v any) S {
	if s, ok := v.(S); ok {
		return s
	}
	if s, ok := v.([]any); ok {
		return s
	}
	if s, ok := v.([]string); ok {
		out := make(S, len(s))
		for i, x := range s {
			out[i] = x
		}
		return out
	}
	return nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func num(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

func bnum(v any) bool {
	b, _ := v.(bool)
	return b
}

func jsonStr(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// jsonStrNoASCII 用 Python json.dumps(..., ensure_ascii=False) 的默认格式：
// 键排序、冒号后空格、逗号后空格、不转义非 ASCII。
// 流式事件字符串和内嵌 arguments 依赖该格式逐字节匹配黄金样本。
func jsonStrNoASCII(v any) string { return pyDumps(v) }

func pyDumps(v any) string {
	if v == nil {
		return "null"
	}
	// 反射判空：typed nil map/slice/pointer 等同 Python None
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map, reflect.Slice, reflect.Ptr, reflect.Interface:
		if rv.IsNil() {
			return "null"
		}
	}
	switch x := v.(type) {
	case string:
		b, _ := json.Marshal(x)
		return string(b)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		// Python json.dumps(1.0) => "1.0"，Go %g => "1"
		s := strconv.FormatFloat(x, 'g', -1, 64)
		if !strings.ContainsAny(s, ".eE") {
			s += ".0"
		}
		return s
	case float32:
		s := strconv.FormatFloat(float64(x), 'g', -1, 32)
		if !strings.ContainsAny(s, ".eE") {
			s += ".0"
		}
		return s
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case S:
		return pyDumpsSlice(x)
	case []M:
		items := make(S, len(x))
		for i, m := range x {
			items[i] = m
		}
		return pyDumpsSlice(items)
	case M:
		return pyDumpsMap(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func pyDumpsSlice(items []any) string {
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = pyDumps(item)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func pyDumpsMap(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		kb, _ := json.Marshal(k)
		parts[i] = string(kb) + ": " + pyDumps(m[k])
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func jsonUnmarshalImpl(s string, dst any) error { return json.Unmarshal([]byte(s), dst) }

// 确定性替身：黄金样本录制时 Python 侧冻结 time=1700000000、uuid4 从
// int=1 递增。测试时把这两个变量替换成相同语义的实现即可逐字节对照。
var nowUnix = func() int64 { return time.Now().Unix() }
var newUUIDHex = func() string { return strings.ReplaceAll(uuid.NewString(), "-", "") }

func uuidHex(n int) string { return newUUIDHex()[:n] }

// isSearchTool / searchTypes / searchKeys 对应 Python _SEARCH_TYPES / _SEARCH_KEYS。
var searchTypes = map[string]bool{
	"web_search": true, "web_search_preview": true, "web_search_20250305": true,
	"web_search_preview_2025_03_11": true,
}
var searchKeys = []string{"google_search", "google_search_retrieval", "web_search"}

func isSearchTool(t M) bool {
	if t == nil {
		return false
	}
	if searchTypes[str(t["type"])] {
		return true
	}
	for _, k := range searchKeys {
		if _, ok := t[k]; ok {
			return true
		}
	}
	return false
}

func hasSearchTool(tools any) bool {
	for _, t := range asS(tools) {
		if isSearchTool(asM(t)) {
			return true
		}
	}
	return false
}

// iterFunctionTools 对应 _iter_function_tools：归一为 OpenAI function 工具列表。
func iterFunctionTools(tools any) []M {
	out := []M{}
	for _, raw := range asS(tools) {
		t := asM(raw)
		if t == nil {
			continue
		}
		for _, fdRaw := range asS(t["functionDeclarations"]) {
			fd := asM(fdRaw)
			if name := str(fd["name"]); name != "" {
				params := fd["parameters"]
				if params == nil {
					params = M{"type": "object", "properties": M{}}
				}
				out = append(out, M{"type": "function", "function": M{
					"name": name, "description": str(fd["description"]), "parameters": params,
				}})
			}
		}
		for _, fdRaw := range asS(t["function_declarations"]) {
			fd := asM(fdRaw)
			if name := str(fd["name"]); name != "" {
				params := fd["parameters"]
				if params == nil {
					params = M{"type": "object", "properties": M{}}
				}
				out = append(out, M{"type": "function", "function": M{
					"name": name, "description": str(fd["description"]), "parameters": params,
				}})
			}
		}
		fn := asM(t["function"])
		if fn != nil && str(fn["name"]) != "" {
			out = append(out, M{"type": "function", "function": fn})
			continue
		}
		name := str(t["name"])
		if name != "" {
			ttype := t["type"]
			if ttype == nil || ttype == "function" {
				params := t["parameters"]
				if params == nil {
					params = t["input_schema"]
				}
				if params == nil {
					params = M{"type": "object", "properties": M{}}
				}
				out = append(out, M{"type": "function", "function": M{
					"name": name, "description": str(t["description"]), "parameters": params,
				}})
			}
		}
	}
	return out
}

func openaiToolsToClaude(tools any, webSearchOptions any) []M {
	out := []M{}
	for _, fn := range iterFunctionTools(tools) {
		f := asM(fn["function"])
		params := f["parameters"]
		if params == nil {
			params = M{"type": "object", "properties": M{}}
		}
		out = append(out, M{
			"name": str(f["name"]), "description": str(f["description"]), "input_schema": params,
		})
	}
	if hasSearchTool(tools) || webSearchOptions != nil {
		out = append(out, M{"type": "web_search_20250305", "name": "web_search"})
	}
	return out
}

func openaiToolsToGemini(tools any, webSearchOptions any) []M {
	out := []M{}
	decls := []M{}
	for _, fn := range iterFunctionTools(tools) {
		f := asM(fn["function"])
		params := f["parameters"]
		if params == nil {
			params = M{"type": "object", "properties": M{}}
		}
		decls = append(decls, M{
			"name": str(f["name"]), "description": str(f["description"]), "parameters": params,
		})
	}
	if len(decls) > 0 {
		out = append(out, M{"functionDeclarations": decls})
	}
	if hasSearchTool(tools) || webSearchOptions != nil {
		out = append(out, M{"google_search": M{}})
	}
	return out
}

func openaiToolChoiceToClaude(tc any) M {
	if s, ok := tc.(string); ok {
		switch s {
		case "required":
			return M{"type": "any"}
		case "none":
			return M{"type": "none"}
		}
		return M{"type": "auto"}
	}
	if m := asM(tc); m != nil {
		if fn := asM(m["function"]); fn != nil && str(fn["name"]) != "" {
			return M{"type": "tool", "name": str(fn["name"])}
		}
	}
	return M{"type": "auto"}
}

func openaiToolChoiceToGemini(tc any) M {
	if s, ok := tc.(string); ok {
		mode := "AUTO"
		if s == "required" {
			mode = "ANY"
		} else if s == "none" {
			mode = "NONE"
		}
		return M{"mode": mode}
	}
	if m := asM(tc); m != nil {
		if fn := asM(m["function"]); fn != nil && str(fn["name"]) != "" {
			return M{"mode": "ANY", "allowedFunctionNames": S{str(fn["name"])}}
		}
	}
	return M{"mode": "AUTO"}
}

// parseDataURL 对应 _parse_data_url。
func parseDataURL(url string) (string, string, bool) {
	if !strings.HasPrefix(url, "data:") {
		return "", "", false
	}
	parts := strings.SplitN(url, ",", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	mime := strings.SplitN(strings.TrimPrefix(parts[0], "data:"), ";", 2)[0]
	if mime == "" {
		mime = "application/octet-stream"
	}
	return mime, parts[1], true
}

// iterContentBlocks 对应 _iter_content_blocks。
func iterContentBlocks(content any) []M {
	if arr := asS(content); arr != nil {
		out := []M{}
		for _, b := range arr {
			if m := asM(b); m != nil {
				out = append(out, m)
			}
		}
		return out
	}
	if s, ok := content.(string); ok && s != "" {
		return []M{{"type": "text", "text": s}}
	}
	return []M{}
}

// convertContentToClaude 对应 _convert_openai_content_to_claude。
func convertContentToClaude(content any) []M {
	blocks := []M{}
	for _, b := range iterContentBlocks(content) {
		btype := str(b["type"])
		if btype == "" {
			btype = "text"
		}
		switch btype {
		case "text":
			blocks = append(blocks, M{"type": "text", "text": str(b["text"])})
		case "image_url":
			url := str(asM(b["image_url"])["url"])
			if mime, data, ok := parseDataURL(url); ok {
				blocks = append(blocks, M{"type": "image", "source": M{
					"type": "base64", "media_type": mime, "data": data,
				}})
			} else if strings.HasPrefix(url, "http") {
				blocks = append(blocks, M{"type": "image", "source": M{"type": "url", "url": url}})
			}
		case "image":
			blocks = append(blocks, b) // 已是 Anthropic 形态
		}
	}
	return blocks
}

// convertContentToGeminiParts 对应 _convert_openai_content_to_gemini_parts。
func convertContentToGeminiParts(content any) []M {
	parts := []M{}
	for _, b := range iterContentBlocks(content) {
		btype := str(b["type"])
		if btype == "" {
			btype = "text"
		}
		switch btype {
		case "text":
			if text := str(b["text"]); text != "" {
				parts = append(parts, M{"text": text})
			}
		case "image_url":
			url := str(asM(b["image_url"])["url"])
			if mime, data, ok := parseDataURL(url); ok {
				parts = append(parts, M{"inline_data": M{"mime_type": mime, "data": data}})
			} else if strings.HasPrefix(url, "http") {
				parts = append(parts, M{"file_data": M{"file_uri": url, "mime_type": "image/*"}})
			}
		case "input_audio":
			audio := asM(b["input_audio"])
			fmt := str(audio["format"])
			if fmt == "" {
				fmt = "wav"
			}
			parts = append(parts, M{"inline_data": M{"mime_type": "audio/" + fmt, "data": str(audio["data"])}})
		}
	}
	return parts
}

// toolResultText 对应 _tool_result_text。
func toolResultText(content any) string {
	if s, ok := content.(string); ok {
		return s
	}
	if arr := asS(content); arr != nil {
		texts := []string{}
		for _, b := range arr {
			if s, ok := b.(string); ok {
				texts = append(texts, s)
			} else if m := asM(b); m != nil {
				if str(m["type"]) == "text" && str(m["text"]) != "" {
					texts = append(texts, str(m["text"]))
				} else if str(m["type"]) == "image_url" {
					texts = append(texts, jsonStrNoASCII(m))
				}
			}
		}
		if len(texts) > 0 {
			return strings.Join(texts, "\n")
		}
		return jsonStrNoASCII(content)
	}
	if content == nil {
		return ""
	}
	return jsonStrNoASCII(content)
}

func toolCallID() string { return "toolu_" + uuidHex(16) }

func parseToolArgs(v any) any {
	if s, ok := v.(string); ok {
		if s == "" {
			return M{}
		}
		var obj any
		if err := json.Unmarshal([]byte(s), &obj); err == nil {
			return obj
		}
		return M{}
	}
	return v
}

// openaiAssistantToClaudeBlocks 对应 _openai_assistant_to_claude_blocks。
func openaiAssistantToClaudeBlocks(msg M) ([]M, []M) {
	blocks := convertContentToClaude(msg["content"])
	toolUses := []M{}
	for _, raw := range asS(msg["tool_calls"]) {
		tc := asM(raw)
		if tc == nil {
			continue
		}
		fn := asM(tc["function"])
		args := parseToolArgs(fn["arguments"])
		if args == nil {
			args = M{}
		}
		id := str(tc["id"])
		if id == "" {
			id = toolCallID()
		}
		toolUses = append(toolUses, M{"type": "tool_use", "id": id, "name": str(fn["name"]), "input": args})
	}
	return blocks, toolUses
}

// openaiAssistantToGeminiParts 对应 _openai_assistant_to_gemini_parts。
func openaiAssistantToGeminiParts(msg M) []M {
	parts := convertContentToGeminiParts(msg["content"])
	if len(parts) == 0 {
		parts = []M{{"text": ""}}
	}
	for _, raw := range asS(msg["tool_calls"]) {
		tc := asM(raw)
		if tc == nil {
			continue
		}
		fn := asM(tc["function"])
		args := parseToolArgs(fn["arguments"])
		if args == nil {
			args = M{}
		}
		parts = append(parts, M{"functionCall": M{"name": str(fn["name"]), "args": args}})
	}
	return parts
}
