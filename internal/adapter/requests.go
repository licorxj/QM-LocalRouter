package adapter

import "strings"

// jsonUnmarshal 是 json.Unmarshal 的薄封装（requests.go 使用）。
func jsonUnmarshal(s string, dst any) error { return jsonUnmarshalImpl(s, dst) }

// OpenaiToClaude 对应 openai_to_claude：OpenAI chat 请求 → Claude Messages。
// 返回 (claudeBody, headers)。
func OpenaiToClaude(body M) (M, M) {
	messages := asS(body["messages"])
	systemParts := []string{}
	claudeMessages := []M{}

	for _, raw := range messages {
		msg := asM(raw)
		if msg == nil {
			continue
		}
		role := str(msg["role"])
		if role == "" {
			role = "user"
		}
		content := msg["content"]
		switch role {
		case "system":
			blocks := convertContentToClaude(content)
			texts := []string{}
			for _, b := range blocks {
				if str(b["type"]) == "text" {
					texts = append(texts, str(b["text"]))
				}
			}
			systemParts = append(systemParts, strings.Join(texts, "\n"))
		case "assistant":
			blocks, toolUses := openaiAssistantToClaudeBlocks(msg)
			claudeMessages = append(claudeMessages, M{"role": "assistant", "content": append(blocks, toolUses...)})
		case "tool":
			claudeMessages = append(claudeMessages, M{"role": "user", "content": S{
				M{"type": "tool_result", "tool_use_id": str(msg["tool_call_id"]), "content": toolResultText(msg["content"])},
			}})
		default:
			claudeMessages = append(claudeMessages, M{"role": "user", "content": convertContentToClaude(content)})
		}
	}

	maxTokens := body["max_tokens"]
	if maxTokens == nil {
		maxTokens = 4096
	}
	claudeBody := M{
		"model": str(body["model"]), "max_tokens": maxTokens, "messages": claudeMessages,
	}
	if len(systemParts) > 0 {
		claudeBody["system"] = strings.Join(systemParts, "\n")
	}
	if v, ok := body["temperature"]; ok {
		claudeBody["temperature"] = v
	}
	if v, ok := body["top_p"]; ok {
		claudeBody["top_p"] = v
	}
	if bnum(body["stream"]) {
		claudeBody["stream"] = true
	}

	ctools := openaiToolsToClaude(body["tools"], body["web_search_options"])
	if len(ctools) > 0 {
		claudeBody["tools"] = ctools
		if tc, ok := body["tool_choice"]; ok && tc != nil {
			claudeBody["tool_choice"] = openaiToolChoiceToClaude(tc)
		}
	}
	return claudeBody, M{"anthropic-version": "2023-06-01", "content-type": "application/json"}
}

// OpenaiToGemini 对应 openai_to_gemini：OpenAI chat 请求 → Gemini GenerateContent。
func OpenaiToGemini(body M) (M, M) {
	messages := asS(body["messages"])
	contents := []M{}
	var systemInstruction M

	for _, raw := range messages {
		msg := asM(raw)
		if msg == nil {
			continue
		}
		role := str(msg["role"])
		if role == "" {
			role = "user"
		}
		content := msg["content"]
		switch role {
		case "system":
			parts := convertContentToGeminiParts(content)
			if len(parts) == 0 {
				parts = []M{{"text": ""}}
			}
			systemInstruction = M{"parts": parts}
		case "assistant":
			parts := openaiAssistantToGeminiParts(msg)
			contents = append(contents, M{"role": "model", "parts": parts})
		case "tool":
			name := str(msg["name"])
			resp := msg["content"]
			var respObj any
			if s, ok := resp.(string); ok {
				if s == "" {
					respObj = M{}
				} else if err := jsonUnmarshal(s, &respObj); err != nil {
					respObj = M{"output": s}
				}
			} else {
				respObj = resp
			}
			contents = append(contents, M{"role": "user", "parts": S{
				M{"functionResponse": M{"name": name, "response": respObj}},
			}})
		default:
			parts := convertContentToGeminiParts(content)
			if len(parts) == 0 {
				parts = []M{{"text": ""}}
			}
			contents = append(contents, M{"role": "user", "parts": parts})
		}
	}

	geminiBody := M{"contents": contents}
	if systemInstruction != nil {
		geminiBody["systemInstruction"] = systemInstruction
	}
	genConfig := M{}
	if v, ok := body["temperature"]; ok {
		genConfig["temperature"] = v
	}
	if v, ok := body["max_tokens"]; ok {
		genConfig["maxOutputTokens"] = v
	}
	if v, ok := body["top_p"]; ok {
		genConfig["topP"] = v
	}
	if len(genConfig) > 0 {
		geminiBody["generationConfig"] = genConfig
	}

	gtools := openaiToolsToGemini(body["tools"], body["web_search_options"])
	if len(gtools) > 0 {
		geminiBody["tools"] = gtools
		if tc, ok := body["tool_choice"]; ok && tc != nil {
			geminiBody["toolConfig"] = M{"functionCallingConfig": openaiToolChoiceToGemini(tc)}
		}
	}
	return geminiBody, M{"content-type": "application/json"}
}

// ClaudeRequestToChat 对应 claude_request_to_chat：Claude Messages 请求 → chat。
func ClaudeRequestToChat(body M) M {
	chat := M{"model": str(body["model"])}
	messages := []M{}

	if system, ok := body["system"].(string); ok && system != "" {
		messages = append(messages, M{"role": "system", "content": system})
	} else if systemArr := asS(body["system"]); systemArr != nil {
		texts := []string{}
		for _, raw := range systemArr {
			b := asM(raw)
			if b != nil && str(b["type"]) == "text" {
				texts = append(texts, str(b["text"]))
			}
		}
		text := strings.Join(texts, "\n")
		if text != "" {
			messages = append(messages, M{"role": "system", "content": text})
		}
	}

	for _, raw := range asS(body["messages"]) {
		msg := asM(raw)
		if msg == nil {
			continue
		}
		role := str(msg["role"])
		if role != "user" && role != "assistant" {
			role = "user"
		}
		blocks := claudeContentToOpenAI(msg["content"])
		if len(blocks) > 0 {
			messages = append(messages, M{"role": role, "content": blocks})
		}
	}
	chat["messages"] = messages

	for _, pair := range [][2]string{{"max_tokens", "max_tokens"}, {"temperature", "temperature"}, {"top_p", "top_p"}, {"top_k", "top_k"}} {
		if v, ok := body[pair[0]]; ok && v != nil {
			chat[pair[1]] = v
		}
	}
	if v := body["stop_sequences"]; v != nil {
		chat["stop"] = v
	}
	if bnum(body["stream"]) {
		chat["stream"] = true
	}
	tools, hasSearch := claudeToolsToChat(body["tools"])
	if len(tools) > 0 {
		chat["tools"] = tools
	}
	if hasSearch {
		chat["web_search_options"] = M{}
	}
	if tc, ok := body["tool_choice"]; ok && tc != nil {
		chat["tool_choice"] = claudeToolChoiceToChat(tc)
	}
	return chat
}

// claudeContentToOpenAI 对应 _claude_content_to_openai。
func claudeContentToOpenAI(content any) []M {
	if s, ok := content.(string); ok {
		if s == "" {
			return []M{}
		}
		return []M{{"type": "text", "text": s}}
	}
	blocks := []M{}
	for _, raw := range asS(content) {
		b := asM(raw)
		if b == nil {
			continue
		}
		switch str(b["type"]) {
		case "text":
			blocks = append(blocks, M{"type": "text", "text": str(b["text"])})
		case "image":
			source := asM(b["source"])
			if str(source["type"]) == "base64" {
				media := str(source["media_type"])
				if media == "" {
					media = "image/png"
				}
				blocks = append(blocks, M{"type": "image_url", "image_url": M{
					"url": "data:" + media + ";base64," + str(source["data"]),
				}})
			} else if url := str(source["url"]); url != "" {
				blocks = append(blocks, M{"type": "image_url", "image_url": M{"url": url}})
			}
		case "tool_use":
			blocks = append(blocks, M{"type": "text", "text": jsonStrNoASCII(M{
				"tool_call": str(b["name"]), "input": b["input"],
			})})
		case "tool_result":
			inner := b["content"]
			if _, ok := inner.(string); !ok {
				texts := []string{}
				for _, raw2 := range asS(inner) {
					c := asM(raw2)
					if c != nil {
						texts = append(texts, str(c["text"]))
					}
				}
				inner = strings.Join(texts, "\n")
			}
			blocks = append(blocks, M{"type": "text", "text": "[tool_result] " + str(inner)})
		}
	}
	return blocks
}

func claudeToolsToChat(tools any) ([]M, bool) {
	out := []M{}
	hasSearch := false
	for _, raw := range asS(tools) {
		t := asM(raw)
		if t == nil {
			continue
		}
		if isSearchTool(t) {
			hasSearch = true
			continue
		}
		if str(t["name"]) == "" {
			continue
		}
		params := t["input_schema"]
		if params == nil {
			params = M{"type": "object", "properties": M{}}
		}
		out = append(out, M{"type": "function", "function": M{
			"name": str(t["name"]), "description": str(t["description"]), "parameters": params,
		}})
	}
	return out, hasSearch
}

func claudeToolChoiceToChat(tc any) any {
	if s, ok := tc.(string); ok {
		return s
	}
	if m := asM(tc); m != nil {
		switch str(m["type"]) {
		case "auto":
			return "auto"
		case "any":
			return "required"
		case "tool":
			if name := str(m["name"]); name != "" {
				return M{"type": "function", "function": M{"name": name}}
			}
		case "none":
			return "none"
		}
	}
	return "auto"
}

// GeminiRequestToChat 对应 gemini_request_to_chat。
func GeminiRequestToChat(body M, model string) M {
	chat := M{"model": model}
	messages := []M{}

	var sys M
	if v, ok := body["systemInstruction"]; ok {
		sys = asM(v)
	}
	if v, ok := body["system_instruction"]; ok {
		sys = asM(v)
	}
	if sys != nil {
		parts := geminiPartsToOpenAI(sys["parts"])
		if len(parts) > 0 {
			messages = append(messages, M{"role": "system", "content": parts})
		}
	}

	for _, raw := range asS(body["contents"]) {
		content := asM(raw)
		if content == nil {
			continue
		}
		role := str(content["role"])
		parts := geminiPartsToOpenAI(content["parts"])
		if len(parts) == 0 {
			continue
		}
		chatRole := "user"
		if role == "model" {
			chatRole = "model"
		}
		messages = append(messages, M{"role": chatRole, "content": parts})
	}
	chat["messages"] = messages

	gen := asM(body["generationConfig"])
	if gen == nil {
		gen = asM(body["generation_config"])
	}
	for _, pair := range [][2]string{
		{"temperature", "temperature"}, {"topP", "top_p"}, {"topK", "top_k"},
		{"maxOutputTokens", "max_tokens"}, {"stopSequences", "stop"},
	} {
		if v, ok := gen[pair[0]]; ok && v != nil {
			chat[pair[1]] = v
		}
	}
	tools, hasSearch := geminiToolsToChat(body["tools"])
	if len(tools) > 0 {
		chat["tools"] = tools
	}
	if hasSearch {
		chat["web_search_options"] = M{}
	}
	tc := asM(body["toolConfig"])
	if tc == nil {
		tc = asM(body["tool_config"])
	}
	fcc := asM(tc["functionCallingConfig"])
	if fcc == nil {
		fcc = asM(tc["function_calling_config"])
	}
	switch str(fcc["mode"]) {
	case "ANY":
		chat["tool_choice"] = "required"
	case "NONE":
		chat["tool_choice"] = "none"
	case "AUTO":
		chat["tool_choice"] = "auto"
	}
	return chat
}

// geminiPartsToOpenAI 对应 _gemini_parts_to_openai。
func geminiPartsToOpenAI(parts any) []M {
	blocks := []M{}
	for _, raw := range asS(parts) {
		p := asM(raw)
		if p == nil {
			continue
		}
		if text := str(p["text"]); text != "" {
			blocks = append(blocks, M{"type": "text", "text": text})
		}
		inline := asM(p["inlineData"])
		if inline == nil {
			inline = asM(p["inline_data"])
		}
		if inline != nil {
			mime := str(inline["mimeType"])
			if mime == "" {
				mime = str(inline["mime_type"])
			}
			if mime == "" {
				mime = "application/octet-stream"
			}
			data := str(inline["data"])
			if strings.HasPrefix(mime, "audio/") {
				blocks = append(blocks, M{"type": "input_audio", "input_audio": M{
					"data": data, "format": strings.SplitN(mime, "/", 2)[1],
				}})
			} else {
				blocks = append(blocks, M{"type": "image_url", "image_url": M{
					"url": "data:" + mime + ";base64," + data,
				}})
			}
		}
		fileRef := asM(p["fileData"])
		if fileRef == nil {
			fileRef = asM(p["file_data"])
		}
		if fileRef != nil {
			uri := str(fileRef["fileUri"])
			if uri == "" {
				uri = str(fileRef["file_uri"])
			}
			if uri != "" {
				blocks = append(blocks, M{"type": "image_url", "image_url": M{"url": uri}})
			}
		}
	}
	return blocks
}

func geminiToolsToChat(tools any) ([]M, bool) {
	out := []M{}
	hasSearch := false
	for _, raw := range asS(tools) {
		t := asM(raw)
		if t == nil {
			continue
		}
		if isSearchTool(t) {
			hasSearch = true
		}
		for _, fdRaw := range asS(t["functionDeclarations"]) {
			fd := asM(fdRaw)
			if fd == nil || str(fd["name"]) == "" {
				continue
			}
			params := fd["parameters"]
			if params == nil {
				params = M{"type": "object", "properties": M{}}
			}
			out = append(out, M{"type": "function", "function": M{
				"name": str(fd["name"]), "description": str(fd["description"]), "parameters": params,
			}})
		}
		for _, fdRaw := range asS(t["function_declarations"]) {
			fd := asM(fdRaw)
			if fd == nil || str(fd["name"]) == "" {
				continue
			}
			params := fd["parameters"]
			if params == nil {
				params = M{"type": "object", "properties": M{}}
			}
			out = append(out, M{"type": "function", "function": M{
				"name": str(fd["name"]), "description": str(fd["description"]), "parameters": params,
			}})
		}
	}
	return out, hasSearch
}
