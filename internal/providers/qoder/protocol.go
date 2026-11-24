package qoder

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// QoderError 对应 Python QoderError。
type QoderError struct {
	Status         int
	Message        string
	LoginRequired  bool
}

func (e *QoderError) Error() string { return e.Message }

// CredsFromEchoBird 对应 _qoder_headers_from_creds：EchoBird Credentials → codec 身份字段。
func CredsFromEchoBird(creds M) M {
	return M{
		"userId":      firstStr(creds, "user_id"),
		"accessToken": firstStr2(creds, "access_token", "device_token"),
		"machineId":   firstStr(creds, "machine_id"),
		"name":        firstStr(creds, "name"),
		"email":       firstStr(creds, "email"),
	}
}

func firstStr(m M, key string) string {
	s, _ := m[key].(string)
	return s
}
func firstStr2(m M, k1, k2 string) string {
	if s := firstStr(m, k1); s != "" {
		return s
	}
	return firstStr(m, k2)
}

var reRetryAfter = regexp.MustCompile(`(?i)retryAfterSeconds["\s:=]*([\d.]+)`)
var reRetryAfter2 = regexp.MustCompile(`(?i)retry.after["\s:=]*([\d.]+)`)

// QueueInfo 对应 _queue_info。
func QueueInfo(text string) (map[string]any, bool) {
	if text == "" {
		return nil, false
	}
	lowered := strings.ToLower(text)
	queued := strings.Contains(text, "10605") || strings.Contains(lowered, "isqueued") ||
		strings.Contains(lowered, "resource_limit") || strings.Contains(lowered, "resource limit") ||
		strings.Contains(lowered, `"queued":true`)
	if !queued {
		return nil, false
	}
	retry := 30
	if m := reRetryAfter.FindStringSubmatch(text); len(m) >= 2 {
		retry = clampRetry(m[1], retry)
	} else if m := reRetryAfter2.FindStringSubmatch(text); len(m) >= 2 {
		retry = clampRetry(m[1], retry)
	}
	return map[string]any{"retry_after": retry}, true
}

func clampRetry(s string, fallback int) int {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fallback
	}
	n := int(v)
	if n < 1 {
		n = 1
	}
	if n > 300 {
		n = 300
	}
	return n
}

// ClassifyInnerError 对应 _classify_inner_error。返回 nil 表示非特殊错误。
func ClassifyInnerError(innerStatus int, message, code string) *QoderError {
	text := message
	if innerStatus == 430 || code == "430" {
		return &QoderError{Status: innerStatus, Message: "客户端 / 网关版本过低，请升级后重试"}
	}
	lowered := strings.ToLower(text)
	if code == "112" || strings.Contains(text, "额度已用尽") || strings.Contains(lowered, "quota") {
		st := innerStatus
		if st == 0 {
			st = 403
		}
		return &QoderError{Status: st, Message: "该账号额度已用尽（" + trunc(text, 120) + "）"}
	}
	if code == "110" || (strings.Contains(lowered, "daily") && strings.Contains(lowered, "limit")) {
		st := innerStatus
		if st == 0 {
			st = 403
		}
		return &QoderError{Status: st, Message: "该账号今日用量已达上限（" + trunc(text, 120) + "）"}
	}
	for _, word := range []string{"内容安全", "content safety", "sensitive", "审核"} {
		if strings.Contains(text, word) {
			return &QoderError{Status: 400, Message: "内容安全审核未通过（" + trunc(text, 120) + "）"}
		}
	}
	if _, ok := QueueInfo(text); ok {
		return &QoderError{Status: 429, Message: "上游排队中，请稍后重试（" + trunc(text, 120) + "）"}
	}
	return nil
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// PrepareRequest 对应 prepare_request（纯文本消息 + max_tokens/thinking）。
func PrepareRequest(body M, modelRow M) (M, error) {
	messagesIn, _ := body["messages"].([]any)
	if messagesIn == nil {
		if _, ok := body["messages"]; ok {
			return nil, &QoderError{Status: 400, Message: "messages 必须是数组"}
		}
	}
	systemParts := []string{"You are a Qoder agent. Use the instructions below and the tools available to you to assist the user."}
	messages := make([]any, 0, len(messagesIn)+1)
	for _, raw := range messagesIn {
		msg, ok := raw.(M)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role != "system" && role != "developer" && role != "user" && role != "assistant" && role != "tool" {
			return nil, &QoderError{Status: 400, Message: "不支持的 messages.role: " + role}
		}
		content := msg["content"]
		blocks := toBlocks(content)
		if role == "system" || role == "developer" {
			texts := make([]string, 0)
			for _, b := range blocks {
				bm, _ := b.(M)
				if bm != nil && asStr(bm["type"]) == "text" {
					if t := asStr(bm["text"]); t != "" {
						texts = append(texts, t)
					}
				}
			}
			systemParts = append(systemParts, strings.Join(texts, "\n"))
			continue
		}
		item := M{}
		if role == "tool" {
			item["role"] = "tool"
			item["tool_call_id"] = asStr(msg["tool_call_id"])
			if s, ok := content.(string); ok {
				item["content"] = s
			} else {
				b, _ := json.Marshal(content)
				item["content"] = string(b)
			}
		} else {
			item["role"] = role
			item["content"] = blocks
		}
		if role == "assistant" {
			if calls, ok := msg["tool_calls"].([]any); ok {
				if s, ok := content.(string); ok {
					item["content"] = s
				} else {
					item["content"] = ""
				}
				outCalls := make([]any, 0, len(calls))
				for _, c := range calls {
					cm, _ := c.(M)
					if cm == nil {
						continue
					}
					outCalls = append(outCalls, M{
						"id": cm["id"], "type": "function", "function": cm["function"],
					})
				}
				item["tool_calls"] = outCalls
			}
		}
		messages = append(messages, item)
	}

	sysBlock := M{"type": "text", "text": strings.Join(systemParts, "\n\n")}
	messages = append([]any{M{"role": "system", "content": []any{sysBlock}}}, messages...)

	cap := body["max_completion_tokens"]
	if cap == nil {
		cap = body["max_tokens"]
	}
	capInt, err := toPositiveInt(cap, 32000)
	if err != nil {
		capInt = 32000
	}
	thinking := false
	if v, ok := modelRow["is_reasoning"].(bool); ok {
		thinking = v
	}
	parameters := M{"enable_thinking": thinking, "max_tokens": capInt}

	var context any
	if cc, ok := modelRow["context_config"].(M); ok {
		for _, v := range cc {
			if vm, ok := v.(M); ok {
				if d, _ := vm["is_default"].(bool); d {
					context = vm["token_count"]
					break
				}
			}
		}
	}
	if context == nil {
		context = modelRow["default_context_window"]
	}
	if context == nil {
		context = modelRow["max_input_tokens"]
	}
	if n, ok := toFloat(context); ok && n > 0 {
		parameters["context_length"] = int(n)
	}

	request := M{
		"parameters": parameters,
		"business": M{
			"product": "app", "version": version, "type": "agent",
			"id": newUUIDHex(), "name": "LocalRouter session",
			"begin_at": nowMillis(), "stage": "start",
		},
		"agent_id":     "agent_common",
		"task_id":      "common",
		"session_type": "app",
		"model_config": modelRow,
		"system":       []any{sysBlock},
		"messages":     messages,
	}
	if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
		if choice, _ := body["tool_choice"].(string); choice != "none" {
			request["tools"] = tools
		}
	}
	return request, nil
}

func toBlocks(content any) []any {
	if s, ok := content.(string); ok {
		return []any{M{"type": "text", "text": s}}
	}
	if arr, ok := content.([]any); ok {
		return arr
	}
	return []any{}
}

func toPositiveInt(v any, fallback int) (int, error) {
	switch n := v.(type) {
	case float64:
		return max(1, int(n)), nil
	case int:
		return max(1, n), nil
	case int64:
		return max(1, int(n)), nil
	case string:
		i, err := strconv.Atoi(n)
		if err != nil {
			return 0, err
		}
		return max(1, i), nil
	default:
		return fallback, nil
	}
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func asStr(v any) string {
	s, _ := v.(string)
	return s
}

// RespEnvelope 是解包结果：(status, content_type, content bytes)。
type RespEnvelope struct {
	Status      int
	ContentType string
	Body        []byte
}

// UnpackEnvelope 对应 _unpack_envelope：解析 Qoder SSE 信封。
// 外层 HTTP 恒为 200，业务结果包在 {"headers","body","statusCodeValue"}。
func UnpackEnvelope(status int, content []byte, contentType string) (*RespEnvelope, error) {
	if contentType == "" {
		contentType = "application/json"
	}
	if status == 200 && strings.Contains(string(content[:min(len(content), 4000)]), "statusCodeValue") {
		var unpacked []string
		sawEnvelope := false
		for _, line := range strings.Split(string(content), "\n") {
			s := strings.TrimSpace(line)
			if !strings.HasPrefix(s, "data:") {
				if s != "" {
					unpacked = append(unpacked, line)
				}
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(s, "data:"))
			if payload == "[DONE]" {
				unpacked = append(unpacked, "data: [DONE]")
				continue
			}
			// 用 RawMessage 保留 body 的原始 JSON 文本顺序：Python 侧是
			// json.dumps(body, ensure_ascii=False)（默认带空格、保序），
			// Go map 会排序且无空格，必须按原文本重排成 Python 风格。
			var event map[string]json.RawMessage
			if json.Unmarshal([]byte(payload), &event) != nil || event == nil {
				unpacked = append(unpacked, line)
				continue
			}
			sv, exists := event["statusCodeValue"]
			if !exists {
				unpacked = append(unpacked, line)
				continue
			}
			sawEnvelope = true
			innerStatus := toIntRaw(sv)
			bodyRaw := ""
			if rawBody, ok := event["body"]; ok {
				trimmed := strings.TrimSpace(string(rawBody))
				switch {
				case trimmed == "null" || trimmed == "":
					bodyRaw = ""
				case strings.HasPrefix(trimmed, `"`):
					var str string
					if json.Unmarshal(rawBody, &str) == nil {
						bodyRaw = str
					}
				default:
					bodyRaw = pythonSpacedJSON(rawBody)
				}
			}
			if innerStatus >= 400 {
				var bodyObj M
				_ = json.Unmarshal([]byte(bodyRaw), &bodyObj)
				message := asStr(bodyObj["message"])
				if message == "" {
					message = bodyRaw
				}
				message = trunc(message, 300)
				code := fmt.Sprint(bodyObj["code"])
				if bodyObj["code"] == nil {
					code = ""
				}
				if special := ClassifyInnerError(innerStatus, message, code); special != nil {
					return nil, special
				}
				if innerStatus == 403 || code == "112" {
					message = "该账号额度已用尽或无权调用（" + message + "）"
				}
				return nil, &QoderError{
					Status: innerStatus, Message: message,
					LoginRequired: innerStatus == 401 || innerStatus == 403,
				}
			}
			if bodyRaw != "" {
				unpacked = append(unpacked, bodyRaw)
			}
		}
		if sawEnvelope {
			return &RespEnvelope{
				Status: status, ContentType: contentType,
				Body: []byte(strings.Join(unpacked, "\n")),
			}, nil
		}
	}
	return &RespEnvelope{Status: status, ContentType: contentType, Body: content}, nil
}

// pythonSpacedJSON 把紧凑 JSON 文本转成 Python json.dumps(ensure_ascii=False)
// 的默认格式：冒号后、逗号后各加一个空格，其余（含字符串内部、key 顺序）原样。
func pythonSpacedJSON(raw []byte) string {
	var b strings.Builder
	inString := false
	escaped := false
	for _, c := range string(raw) {
		if inString {
			b.WriteRune(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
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

func toIntRaw(raw json.RawMessage) int {
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		i, err := n.Int64()
		if err == nil {
			return int(i)
		}
		f, _ := n.Float64()
		return int(f)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		i, _ := strconv.Atoi(s)
		return i
	}
	return 0
}

func toInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		i, _ := strconv.Atoi(n)
		return i
	}
	return 0
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
