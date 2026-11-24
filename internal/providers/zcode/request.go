package zcode

import (
	"encoding/json"
	"strings"
)

const cannedOpener = "Before your first tool call, say in a sentence what you're about to do; while working, give brief updates when you find something load-bearing or change direction."
const leadOutcome = `Lead with the outcome. Your first sentence after finishing should answer "what happened" or "what did you find" — the thing the user would ask for if they said "just give me the TLDR." Supporting detail and reasoning come after, for readers who want them.`

// contentToText 对应 _content_to_text。
func contentToText(content any) string {
	switch c := content.(type) {
	case nil:
		return ""
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, p := range c {
			pm := asM(p)
			if pm != nil && asStr(pm["type"]) == "text" {
				if t, ok := pm["text"].(string); ok {
					b.WriteString(t)
				}
			}
		}
		return b.String()
	default:
		return stringify(content)
	}
}

func stringify(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// imageBlocks 对应 _image_blocks_from_parts。
func imageBlocks(parts []any) []any {
	var blocks []any
	for _, p := range parts {
		pm := asM(p)
		if pm == nil {
			continue
		}
		switch asStr(pm["type"]) {
		case "text":
			if t := asStr(pm["text"]); t != "" {
				blocks = append(blocks, M{"type": "text", "text": t})
			}
		case "image_url":
			iu := asM(pm["image_url"])
			url := ""
			if iu != nil {
				url = asStr(iu["url"])
			}
			if url == "" || !strings.HasPrefix(url, "data:") {
				continue
			}
			media := url[5:]
			parts2 := strings.SplitN(media, ",", 2)
			if len(parts2) != 2 || parts2[1] == "" {
				continue
			}
			fmtType := strings.SplitN(parts2[0], ";", 2)[0]
			blocks = append(blocks, M{"type": "image", "source": M{"type": "base64", "media_type": fmtType, "data": parts2[1]}})
		}
	}
	if len(blocks) == 0 {
		return nil
	}
	return blocks
}

// openaiMsgToAnth 对应 _openai_msg_to_anth。
func openaiMsgToAnth(m M) M {
	role := asStr(m["role"])
	if role == "" {
		role = "user"
	}
	if role == "tool" {
		return M{"role": "user", "content": []any{M{
			"type": "tool_result", "tool_use_id": asStr(m["tool_call_id"]),
			"content": contentToText(m["content"]),
		}}}
	}
	if role == "assistant" {
		if calls := asS(m["tool_calls"]); len(calls) > 0 {
			blocks := make([]any, 0, len(calls)+1)
			if text := contentToText(m["content"]); text != "" {
				blocks = append(blocks, M{"type": "text", "text": text})
			}
			for _, raw := range calls {
				tc := asM(raw)
				if tc == nil {
					continue
				}
				fn := asM(tc["function"])
				if fn == nil {
					fn = M{}
				}
				var parsed any = M{}
				args := asStr(fn["arguments"])
				if args == "" {
					args = "{}"
				}
				if json.Unmarshal([]byte(args), &parsed) != nil {
					parsed = M{}
				}
				if _, ok := parsed.(M); !ok {
					if _, ok2 := parsed.(map[string]any); !ok2 {
						parsed = M{}
					}
				}
				blocks = append(blocks, M{"type": "tool_use", "id": asStr(tc["id"]),
					"name": asStr(fn["name"]), "input": parsed})
			}
			return M{"role": "assistant", "content": blocks}
		}
	}
	if parts := asS(m["content"]); len(parts) > 0 {
		if blocks := imageBlocks(parts); len(blocks) > 0 {
			return M{"role": role, "content": blocks}
		}
	}
	return M{"role": role, "content": contentToText(m["content"])}
}

func mapGLMEffort(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "minimal", "low":
		return "low"
	case "medium", "high":
		return "high"
	case "xhigh", "extra", "max":
		return "max"
	}
	return v
}

// OpenAIToAnthropic 对应 openai_to_anthropic。
func OpenAIToAnthropic(req M) M {
	out := M{"model": asStr(req["model"]), "stream": asBool(req["stream"])}

	effort := asStr(req["reasoning_effort"])
	if effort == "" {
		if r := asM(req["reasoning"]); r != nil {
			effort = asStr(r["effort"])
		}
	}
	if strings.TrimSpace(effort) != "" {
		if mapped := mapGLMEffort(effort); mapped != "" {
			out["output_config"] = M{"effort": mapped}
		}
	}

	maxTok := toInt(req["max_tokens"])
	if maxTok == 0 {
		maxTok = toInt(req["max_completion_tokens"])
	}
	if maxTok > 0 {
		if maxTok > maxTokensLimit {
			maxTok = maxTokensLimit
		}
		out["max_tokens"] = maxTok
	} else {
		out["max_tokens"] = defaultMaxTok
	}
	if v, ok := req["temperature"].(float64); ok {
		out["temperature"] = v
	}
	if v, ok := req["top_p"].(float64); ok {
		out["top_p"] = v
	}
	if v, ok := req["top_k"].(float64); ok {
		out["top_k"] = v
	}
	var stop any
	switch s := req["stop"].(type) {
	case string:
		stop = []any{s}
	case []any:
		stop = s
	}
	if arr, ok := stop.([]any); ok && len(arr) > 0 {
		out["stop_sequences"] = arr
	} else if s, ok := stop.(string); ok && s != "" {
		out["stop_sequences"] = []any{s}
	}
	if thinking, ok := req["thinking"].(M); ok {
		out["thinking"] = thinking
	} else if thinking, ok := req["thinking"].(map[string]any); ok {
		out["thinking"] = M(thinking)
	}

	systemTexts := []string{}
	msgs := make([]any, 0)
	for _, raw := range asS(req["messages"]) {
		m := asM(raw)
		if m == nil {
			continue
		}
		role := asStr(m["role"])
		if role == "system" || role == "developer" {
			if text := contentToText(m["content"]); strings.TrimSpace(text) != "" {
				systemTexts = append(systemTexts, text)
			}
			continue
		}
		msgs = append(msgs, openaiMsgToAnth(m))
	}
	if len(systemTexts) > 0 {
		blocks := make([]any, len(systemTexts))
		for i, t := range systemTexts {
			blocks[i] = M{"type": "text", "text": t}
		}
		out["system"] = blocks
	}
	out["messages"] = msgs

	toolsIn := []M{}
	for _, raw := range asS(req["tools"]) {
		if t := asM(raw); t != nil {
			toolsIn = append(toolsIn, t)
		}
	}
	if len(toolsIn) > 0 {
		tools := make([]any, 0, len(toolsIn))
		for _, t := range toolsIn {
			fn := asM(t["function"])
			if fn == nil {
				fn = M{}
			}
			schema := fn["parameters"]
			if schema == nil {
				schema = M{"type": "object", "properties": M{}}
			}
			tools = append(tools, M{"name": asStr(fn["name"]), "description": asStr(fn["description"]),
				"input_schema": schema})
		}
		choice := "auto"
		tcName := ""
		switch tc := req["tool_choice"].(type) {
		case string:
			if tc == "none" {
				tools = []any{}
			} else if tc == "required" {
				choice = "any"
			}
		case M:
			if fn := asM(tc["function"]); fn != nil {
				choice, tcName = "tool", asStr(fn["name"])
			}
		}
		if len(tools) > 0 {
			out["tools"] = tools
			if choice == "tool" {
				out["tool_choice"] = M{"type": "tool", "name": tcName}
			} else {
				out["tool_choice"] = M{"type": choice}
			}
		}
	}
	return out
}

// takeClientSystemTexts 对应 _take_client_system_texts。
func takeClientSystemTexts(body M) []string {
	sysVal := body["system"]
	if sysVal == nil {
		return nil
	}
	texts := []string{}
	switch s := sysVal.(type) {
	case string:
		if strings.TrimSpace(s) != "" {
			texts = append(texts, strings.TrimSpace(s))
		}
	case []any:
		for _, item := range s {
			if im := asM(item); im != nil {
				if t, ok := im["text"].(string); ok && strings.TrimSpace(t) != "" &&
					!strings.HasPrefix(strings.TrimSpace(t), "x-anthropic-billing-header:") {
					texts = append(texts, strings.TrimSpace(t))
				}
			} else if str, ok := item.(string); ok && strings.TrimSpace(str) != "" {
				texts = append(texts, strings.TrimSpace(str))
			}
		}
	}
	return texts
}

// parseSystemBlocks 解析官方 3 段 system（每次深拷贝，避免污染常量）。
func parseSystemBlocks() []M {
	var arr []any
	json.Unmarshal([]byte(systemBlocksJSON), &arr)
	out := make([]M, 0, len(arr))
	for _, a := range arr {
		if m := asM(a); m != nil {
			out = append(out, m)
		}
	}
	return out
}

// NormalizeBody 对应 normalize_body。
func NormalizeBody(body M, jwt string) M {
	out := deepCopyM(body)
	out["model"] = mapModel(asStr(out["model"]))

	if msgs := asS(out["messages"]); msgs != nil {
		for _, raw := range msgs {
			if m := asM(raw); m != nil {
				if text, ok := m["content"].(string); ok {
					m["content"] = []any{M{"type": "text", "text": text}}
				}
			}
		}
	}

	clientSys := takeClientSystemTexts(out)
	official := parseSystemBlocks()
	if len(official) > 0 {
		last := official[len(official)-1]
		text := asStr(last["text"])
		text = strings.ReplaceAll(text, cannedOpener, "")
		text = strings.ReplaceAll(text, leadOutcome, "")
		if len(clientSys) > 0 {
			text += "\n\n# Client instructions\n" + strings.Join(clientSys, "\n\n")
		}
		last["text"] = text
	}
	out["system"] = official

	// cache_control ephemeral
	if msgs := asS(out["messages"]); msgs != nil {
		for i := len(msgs) - 1; i >= 0; i-- {
			m := asM(msgs[i])
			if m == nil || asStr(m["role"]) == "system" {
				continue
			}
			switch c := m["content"].(type) {
			case string:
				m["content"] = []any{M{"type": "text", "text": c,
					"cache_control": M{"type": "ephemeral"}}}
			case []any:
				if len(c) > 0 {
					if last := asM(c[len(c)-1]); last != nil {
						if _, exists := last["cache_control"]; !exists {
							last["cache_control"] = M{"type": "ephemeral"}
						}
					}
				}
			}
			break
		}
	}

	mid := deviceMid(jwt)
	// Python: json.dumps(dict, ensure_ascii=False, separators=(",", ":")) 保序，
	// 字段顺序 device_id, account_uuid, session_id。手写避免 Go map 字母序。
	userID := `{"device_id":` + pyString(mid) + `,"account_uuid":"","session_id":` + pyString(sessionID(mid)) + `}`
	out["metadata"] = M{"user_id": userID}

	// thinking remap
	if thinking := asM(out["thinking"]); thinking != nil {
		if strings.ToLower(asStr(thinking["type"])) == "adaptive" {
			thinking["type"] = "enabled"
		}
	}
	if oc := asM(out["output_config"]); oc != nil {
		if effort, ok := oc["effort"].(string); ok {
			oc["effort"] = mapGLMEffort(effort)
		}
	}
	return out
}

func deepCopyM(m M) M {
	out := make(M, len(m))
	for k, v := range m {
		out[k] = deepCopyVal(v)
	}
	return out
}

func deepCopyVal(v any) any {
	switch x := v.(type) {
	case M:
		return deepCopyM(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = deepCopyVal(item)
		}
		return out
	default:
		return v
	}
}
