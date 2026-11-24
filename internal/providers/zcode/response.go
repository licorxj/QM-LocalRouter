package zcode

import (
	"encoding/json"
	"regexp"
	"strings"
)

var codeRE = regexp.MustCompile(`"code"\s*:\s*"?([0-9]+)`)

// PeekJSONCode 对应 peek_json_code。
func PeekJSONCode(text string) *int {
	var data any
	if json.Unmarshal([]byte(text), &data) == nil {
		if m := asM(data); m != nil {
			if code, ok := m["code"].(float64); ok {
				n := int(code)
				return &n
			}
			if e := asM(m["error"]); e != nil {
				if code, ok := e["code"].(float64); ok {
					n := int(code)
					return &n
				}
			}
		}
	}
	limit := len(text)
	if limit > 256 {
		limit = 256
	}
	if m := codeRE.FindStringSubmatch(text[:limit]); len(m) >= 2 {
		n := toInt(m[1])
		return &n
	}
	return nil
}

// MapError 对应 _map_error。
func MapError(status int, code *int, message string, retryAfter *int) *ZcodeError {
	codeVal := 0
	if code != nil {
		codeVal = *code
	}
	if status == 405 || codeVal == codeWAF {
		return &ZcodeError{Status: 502, Message: "ZCode 上游 WAF 拦截（405/3012，令牌或指纹被风控）: " + message, Code: "waf_blocked"}
	}
	if status == 429 {
		kind := "rate_limited"
		if (code != nil && quotaCodes429[codeVal]) || codeVal == codeQuota {
			kind = "quota"
		}
		return &ZcodeError{Status: 429, Message: "ZCode 上游限流/配额: " + message, Code: kind, RetryAfter: retryAfter}
	}
	if codeVal == codeCaptcha {
		return &ZcodeError{Status: 503, Message: "ZCode 上游要求验证码（3007）: " + message, Code: "captcha_required"}
	}
	if code != nil && (codeVal == codeQuota || quotaCodes429[codeVal]) {
		return &ZcodeError{Status: 429, Message: "ZCode 上游配额不足（" + itoa(codeVal) + "）: " + message, Code: "quota", RetryAfter: retryAfter}
	}
	if status >= 500 {
		return &ZcodeError{Status: 502, Message: "ZCode 上游错误 HTTP " + itoa(status) + ": " + message, Code: "upstream_error"}
	}
	return &ZcodeError{Status: status, Message: "ZCode 上游错误 HTTP " + itoa(status) + ": " + message, Code: "upstream_error"}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

var stopReasonMap = map[string]string{
	"tool_use": "tool_calls", "max_tokens": "length", "stop_sequence": "stop",
}

// usageFrom 对应 _usage_from。
func usageFrom(data M) M {
	u := asM(data["usage"])
	if u == nil {
		return nil
	}
	in := toInt(u["input_tokens"])
	out := toInt(u["output_tokens"])
	return M{"prompt_tokens": in, "completion_tokens": out, "total_tokens": in + out}
}

// AnthEventToOpenAI 对应 anth_event_to_openai。
func AnthEventToOpenAI(ev string, data M, completionID, model string) M {
	delta := M{}
	var finish any = nil
	var usage M
	switch ev {
	case "message_start":
		usage = usageFrom(asM(data["message"]))
		delta = M{"role": "assistant", "content": ""}
	case "content_block_delta":
		d := asM(data["delta"])
		if d == nil {
			return nil
		}
		switch asStr(d["type"]) {
		case "text_delta":
			delta = M{"content": d["text"]}
		case "thinking_delta":
			delta = M{"reasoning_content": d["thinking"]}
		case "input_json_delta":
			delta = M{"tool_calls": []any{M{"index": data["index"],
				"function": M{"arguments": d["partial_json"]}}}}
		default:
			return nil
		}
	case "content_block_start":
		cb := asM(data["content_block"])
		if cb == nil || asStr(cb["type"]) != "tool_use" {
			return nil
		}
		index := data["index"]
		if index == nil {
			index = 0
		}
		delta = M{"tool_calls": []any{M{"index": index, "id": cb["id"], "type": "function",
			"function": M{"name": cb["name"], "arguments": ""}}}}
	case "message_delta":
		md := asM(data["delta"])
		if md != nil {
			if sr := asStr(md["stop_reason"]); sr != "" {
				if mapped, ok := stopReasonMap[sr]; ok {
					finish = mapped
				} else {
					finish = "stop"
				}
			}
		}
		usage = usageFrom(data)
	case "message_stop":
		finish = "stop"
	default:
		return nil
	}
	choice := M{"index": 0, "delta": delta}
	if finish != nil {
		choice["finish_reason"] = finish
	}
	if usage != nil {
		choice["usage"] = usage
	}
	return M{"id": completionID, "object": "chat.completion.chunk",
		"created": nowUnix(), "model": model, "choices": []any{choice}}
}

// pythonSpacedJSON 把紧凑 JSON 文本转成 Python json.dumps 默认格式（: 与 , 后加空格）。
func pythonSpacedJSON(raw []byte) string {
	var b strings.Builder
	inString, escaped := false, false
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

// jsonDumpsPy 对应 json.dumps(obj, ensure_ascii=False)：默认带空格（分隔符 ", " / ": "）。
func jsonDumpsPy(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	// Go 的 json.Marshal 无空格；转成 Python 默认风格（结构内部加空格）。
	// 对 tool arguments 这种简单 JSON 足够：在 : 和 , 后加空格，字符串中不动。
	return pythonSpacedJSON(b)
}

// AnthropicMessageToOpenAI 对应 anthropic_message_to_openai。
func AnthropicMessageToOpenAI(data M, model string) M {
	var textParts, reasoningParts []string
	toolCalls := make([]any, 0)
	for _, raw := range asS(data["content"]) {
		b := asM(raw)
		if b == nil {
			continue
		}
		switch asStr(b["type"]) {
		case "text":
			textParts = append(textParts, asStr(b["text"]))
		case "thinking":
			reasoningParts = append(reasoningParts, asStr(b["thinking"]))
		case "tool_use":
			toolCalls = append(toolCalls, M{
				"index": len(toolCalls), "id": b["id"], "type": "function",
				"function": M{"name": b["name"], "arguments": jsonDumpsPy(b["input"])},
			})
		}
	}
	content := strings.Join(textParts, "")
	var contentOut any = nil
	if content != "" {
		contentOut = content
	}
	msg := M{"role": "assistant", "content": contentOut}
	if len(reasoningParts) > 0 {
		msg["reasoning_content"] = strings.Join(reasoningParts, "")
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}
	if contentOut == nil && len(reasoningParts) > 0 {
		msg["content"] = strings.Join(reasoningParts, "")
		delete(msg, "reasoning_content")
	}
	sr := asStr(data["stop_reason"])
	finish := "stop"
	if mapped, ok := stopReasonMap[sr]; ok {
		finish = mapped
	}
	usage := usageFrom(data)
	if usage == nil {
		usage = M{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}
	}
	return M{"id": asStr(data["id"]), "object": "chat.completion", "created": nowUnix(),
		"model": model,
		"choices": []any{M{"index": 0, "message": msg, "finish_reason": finish}},
		"usage":  usage}
}
