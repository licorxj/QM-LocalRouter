package adapter

import "strings"

// openaiResponseToOpenai 对应 openai_response_to_openai：直通。
func OpenaiResponseToOpenai(data M, model string) M { return data }

// ClaudeResponseToOpenai 对应 claude_response_to_openai。
func ClaudeResponseToOpenai(data M, model string) M {
	contentBlocks := []M{}
	toolCalls := []M{}
	for _, raw := range asS(data["content"]) {
		block := asM(raw)
		if block == nil {
			continue
		}
		switch str(block["type"]) {
		case "text":
			contentBlocks = append(contentBlocks, M{"type": "text", "text": str(block["text"])})
		case "image":
			source := asM(block["source"])
			var dataURL string
			switch str(source["type"]) {
			case "base64":
				media := str(source["media_type"])
				if media == "" {
					media = "image/png"
				}
				dataURL = "data:" + media + ";base64," + str(source["data"])
			default:
				dataURL = str(source["url"])
			}
			if dataURL != "" {
				contentBlocks = append(contentBlocks, M{"type": "image_url", "image_url": M{"url": dataURL}})
			}
		case "tool_use":
			args := block["input"]
			if _, ok := args.(string); !ok {
				if args == nil {
					args = M{}
				}
				args = jsonStrNoASCII(args)
			}
			id := str(block["id"])
			if id == "" {
				id = "call_" + uuidHex(16)
			}
			toolCalls = append(toolCalls, M{
				"id": id, "type": "function",
				"function": M{"name": str(block["name"]), "arguments": args},
			})
		}
	}
	var content any
	if len(contentBlocks) > 0 && allTextBlocks(contentBlocks) {
		texts := []string{}
		for _, b := range contentBlocks {
			texts = append(texts, str(b["text"]))
		}
		content = strings.Join(texts, "\n")
	} else {
		content = contentBlocks
	}
	message := M{"role": "assistant", "content": content}
	if len(toolCalls) > 0 {
		message["tool_calls"] = toolCalls
	}
	usage := asM(data["usage"])
	stopReason := str(data["stop_reason"])
	finish := "stop"
	if len(toolCalls) > 0 {
		finish = "tool_calls"
	} else if stopReason == "max_tokens" {
		finish = "length"
	}
	inTok, outTok := num(usage["input_tokens"]), num(usage["output_tokens"])
	return M{
		"id": "chatcmpl-" + uuidHex(12), "object": "chat.completion", "created": nowUnix(),
		"model": model,
		"choices": S{M{"index": 0, "message": message, "finish_reason": finish}},
		"usage": M{
			"prompt_tokens": inTok, "completion_tokens": outTok, "total_tokens": inTok + outTok,
		},
	}
}

func allTextBlocks(blocks []M) bool {
	for _, b := range blocks {
		if str(b["type"]) != "text" {
			return false
		}
	}
	return true
}

// geminiPartsToText 对应 _gemini_parts_to_text。
func geminiPartsToText(parts any) string {
	chunks := []string{}
	for _, raw := range asS(parts) {
		p := asM(raw)
		if p == nil {
			continue
		}
		if text := str(p["text"]); text != "" {
			chunks = append(chunks, text)
		}
		inline := asM(p["inline_data"])
		if inline == nil {
			inline = asM(p["inlineData"])
		}
		if inline != nil && str(inline["data"]) != "" {
			mime := str(inline["mime_type"])
			if mime == "" {
				mime = str(inline["mimeType"])
			}
			if mime == "" {
				mime = "image/png"
			}
			chunks = append(chunks, "![image](data:"+mime+";base64,"+str(inline["data"])+")")
		}
	}
	return strings.Join(chunks, "")
}

// GeminiResponseToOpenai 对应 gemini_response_to_openai。
func GeminiResponseToOpenai(data M, model string) M {
	content := ""
	toolCalls := []M{}
	finish := "stop"
	candidates := asS(data["candidates"])
	if len(candidates) > 0 {
		cand := asM(candidates[0])
		parts := asS(asM(cand["content"])["parts"])
		content = geminiPartsToText(parts)
		for _, raw := range parts {
			p := asM(raw)
			if p == nil {
				continue
			}
			fc := asM(p["functionCall"])
			if fc == nil {
				fc = asM(p["function_call"])
			}
			if fc == nil {
				continue
			}
			args := fc["args"]
			if _, ok := args.(string); !ok {
				if args == nil {
					args = M{}
				}
				args = jsonStrNoASCII(args)
			}
			toolCalls = append(toolCalls, M{
				"id": "call_" + uuidHex(16), "type": "function",
				"function": M{"name": str(fc["name"]), "arguments": args},
			})
		}
		fr := str(cand["finishReason"])
		if fr == "MAX_TOKENS" {
			finish = "length"
		} else if len(toolCalls) > 0 || fr == "STOP" || fr == "FUNCTION_CALL" {
			if len(toolCalls) > 0 {
				finish = "tool_calls"
			} else {
				finish = "stop"
			}
		}
	}
	usage := asM(data["usageMetadata"])
	message := M{"role": "assistant", "content": content}
	if len(toolCalls) > 0 {
		message["tool_calls"] = toolCalls
	}
	return M{
		"id": "chatcmpl-" + uuidHex(12), "object": "chat.completion", "created": nowUnix(),
		"model": model,
		"choices": S{M{"index": 0, "message": message, "finish_reason": finish}},
		"usage": M{
			"prompt_tokens": num(usage["promptTokenCount"]),
			"completion_tokens": num(usage["candidatesTokenCount"]),
			"total_tokens": num(usage["totalTokenCount"]),
		},
	}
}

// ResponsesTextOf 对应 _responses_text_of。
func ResponsesTextOf(content any) string {
	if s, ok := content.(string); ok {
		return s
	}
	texts := []string{}
	for _, raw := range asS(content) {
		b := asM(raw)
		if b != nil {
			t := str(b["type"])
			if t == "input_text" || t == "output_text" || t == "text" || t == "summary_text" {
				texts = append(texts, str(b["text"]))
			}
		}
	}
	return strings.Join(texts, "\n")
}

// OpenaiToClaudeResponse 对应 openai_to_claude_response。
func OpenaiToClaudeResponse(data M) M {
	choices := asS(data["choices"])
	message := M{}
	if len(choices) > 0 {
		message = asM(asM(choices[0])["message"])
	}
	usage := asM(data["usage"])
	content := []M{}
	text := ResponsesTextOf(message["content"])
	if text != "" {
		content = append(content, M{"type": "text", "text": text})
	}
	if rawContent := asS(message["content"]); rawContent != nil {
		for _, raw := range rawContent {
			b := asM(raw)
			if b == nil || str(b["type"]) != "image_url" {
				continue
			}
			url := str(asM(b["image_url"])["url"])
			if mime, dataB64, ok := parseDataURL(url); ok {
				content = append(content, M{"type": "image", "source": M{
					"type": "base64", "media_type": mime, "data": dataB64,
				}})
			} else if strings.HasPrefix(url, "http") {
				content = append(content, M{"type": "image", "source": M{"type": "url", "url": url}})
			}
		}
	}
	for _, raw := range asS(message["tool_calls"]) {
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
		content = append(content, M{"type": "tool_use", "id": id, "name": str(fn["name"]), "input": args})
	}
	if len(content) == 0 {
		content = []M{{"type": "text", "text": ""}}
	}
	hasTools := false
	for _, b := range content {
		if str(b["type"]) == "tool_use" {
			hasTools = true
		}
	}
	finish := "stop"
	if len(choices) > 0 {
		finish = str(asM(choices[0])["finish_reason"])
	}
	stopReason := "end_turn"
	if hasTools {
		stopReason = "tool_use"
	} else if finish == "length" {
		stopReason = "max_tokens"
	}
	id := str(data["id"])
	if id == "" {
		id = "msg_" + uuidHex(16)
	}
	return M{
		"id": id, "type": "message", "role": "assistant", "content": content,
		"model": str(data["model"]), "stop_reason": stopReason, "stop_sequence": nil,
		"usage": M{"input_tokens": num(usage["prompt_tokens"]), "output_tokens": num(usage["completion_tokens"])},
	}
}

// OpenaiToGeminiResponse 对应 openai_to_gemini_response。
func OpenaiToGeminiResponse(data M) M {
	choices := asS(data["choices"])
	message := M{}
	if len(choices) > 0 {
		message = asM(asM(choices[0])["message"])
	}
	usage := asM(data["usage"])
	finishReason := "stop"
	if len(choices) > 0 {
		finishReason = str(asM(choices[0])["finish_reason"])
	}
	parts := []M{}
	text := ResponsesTextOf(message["content"])
	if text != "" {
		parts = append(parts, M{"text": text})
	}
	if rawContent := asS(message["content"]); rawContent != nil {
		for _, raw := range rawContent {
			b := asM(raw)
			if b == nil || str(b["type"]) != "image_url" {
				continue
			}
			url := str(asM(b["image_url"])["url"])
			if mime, dataB64, ok := parseDataURL(url); ok {
				parts = append(parts, M{"inlineData": M{"mimeType": mime, "data": dataB64}})
			}
		}
	}
	for _, raw := range asS(message["tool_calls"]) {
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
	if len(parts) == 0 {
		parts = []M{{"text": ""}}
	}
	geminiFinish := "STOP"
	if finishReason == "length" {
		geminiFinish = "MAX_TOKENS"
	}
	return M{
		"candidates": S{M{
			"content": M{"parts": parts, "role": "model"}, "finishReason": geminiFinish,
		}},
		"usageMetadata": M{
			"promptTokenCount": num(usage["prompt_tokens"]),
			"candidatesTokenCount": num(usage["completion_tokens"]),
			"totalTokenCount": num(usage["total_tokens"]),
		},
	}
}

// ClaudeStreamChunkToOpenai 对应 claude_stream_chunk_to_openai。
func ClaudeStreamChunkToOpenai(chunk M, model, completionID string) M {
	switch str(chunk["type"]) {
	case "content_block_delta":
		if text := str(asM(chunk["delta"])["text"]); text != "" {
			return openaiChunk(completionID, model, M{"content": text}, nil)
		}
	case "message_stop":
		return openaiChunk(completionID, model, M{}, "stop")
	}
	return nil
}

// GeminiStreamChunkToOpenai 对应 gemini_stream_chunk_to_openai。
func GeminiStreamChunkToOpenai(chunk M, model, completionID string) M {
	candidates := asS(chunk["candidates"])
	if len(candidates) == 0 {
		return nil
	}
	cand := asM(candidates[0])
	parts := asS(asM(cand["content"])["parts"])
	text := ""
	if len(parts) > 0 {
		text = geminiPartsToText(parts)
	}
	finish := str(cand["finishReason"])
	if text != "" {
		return openaiChunk(completionID, model, M{"content": text}, nil)
	} else if finish != "" {
		return openaiChunk(completionID, model, M{}, "stop")
	}
	return nil
}

// ResponsesStreamChunkToChat 对应 responses_stream_chunk_to_chat。
func ResponsesStreamChunkToChat(chunk M, model, completionID string) M {
	switch str(chunk["type"]) {
	case "response.output_text.delta":
		return openaiChunk(completionID, model, M{"content": str(chunk["delta"])}, nil)
	case "response.completed":
		return openaiChunk(completionID, model, M{}, "stop")
	}
	return nil
}

func openaiChunk(id, model string, delta M, finish any) M {
	choice := M{"index": 0, "delta": delta, "finish_reason": finish}
	return M{
		"id": id, "object": "chat.completion.chunk", "created": nowUnix(),
		"model": model, "choices": S{choice},
	}
}
