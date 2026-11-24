package adapter

import (
	"encoding/base64"
	"sort"
	"strconv"
	"strings"
)

// OpenaiImageToGemini 对应 openai_image_to_gemini。
func OpenaiImageToGemini(body M) M {
	model := str(body["model"])
	prompt := str(body["prompt"])
	if strings.Contains(strings.ToLower(model), "imagen") {
		imagenBody := M{
			"instances": S{M{"prompt": prompt}},
			"parameters": M{"sampleCount": defaultNum(body["n"], 1)},
		}
		size := str(body["size"])
		if size == "" {
			size = "1024x1024"
		}
		if parts := strings.Split(size, "x"); len(parts) == 2 {
			if w, err := strconv.Atoi(parts[0]); err == nil {
				asM(imagenBody["parameters"])["width"] = w
			}
			if h, err := strconv.Atoi(parts[1]); err == nil {
				asM(imagenBody["parameters"])["height"] = h
			}
		}
		return M{"body": imagenBody, "action": "predict"}
	}
	geminiBody := M{
		"contents": S{M{"role": "user", "parts": S{M{"text": prompt}}}},
		"generationConfig": M{"responseModalities": S{"TEXT", "IMAGE"}},
	}
	n := num(body["n"])
	if n == 0 {
		n = 1
	}
	if n > 1 {
		candidateCount := n
		if candidateCount > 4 {
			candidateCount = 4
		}
		asM(geminiBody["generationConfig"])["candidateCount"] = candidateCount
	}
	return M{"body": geminiBody, "action": "generateContent"}
}

func defaultNum(v any, def int) any {
	if v == nil {
		return def
	}
	return v
}

// GeminiImageResponseToOpenai 对应 gemini_image_response_to_openai。
func GeminiImageResponseToOpenai(data M, model, prompt string) M {
	imageData := []M{}
	for _, raw := range asS(data["candidates"]) {
		cand := asM(raw)
		parts := asS(asM(cand["content"])["parts"])
		for _, rawP := range parts {
			p := asM(rawP)
			if inline, ok := p["inlineData"]; ok {
				im := asM(inline)
				imageData = append(imageData, M{
					"b64_json": str(im["data"]), "revised_prompt": prompt,
				})
			}
		}
	}
	if preds := asS(data["predictions"]); preds != nil && len(imageData) == 0 {
		for _, raw := range preds {
			b64 := str(asM(raw)["bytesBase64Encoded"])
			if b64 != "" {
				imageData = append(imageData, M{"b64_json": b64, "revised_prompt": prompt})
			}
		}
	}
	return M{"created": nowUnix(), "data": imageData}
}

// ImagenResponseToOpenai 对应 imagen_response_to_openai。
func ImagenResponseToOpenai(data M, model string) M {
	return GeminiImageResponseToOpenai(data, model, "")
}

// OpenaiTtsToGemini 对应 openai_tts_to_gemini。
func OpenaiTtsToGemini(body M) M {
	voice := str(body["voice"])
	if voice == "" {
		voice = "Kore"
	}
	geminiBody := M{
		"contents": S{M{"role": "user", "parts": S{M{"text": str(body["input"])}}}},
		"generationConfig": M{
			"responseModalities": S{"AUDIO"},
			"speechConfig": M{"voiceConfig": M{
				"prebuiltVoiceConfig": M{"voiceName": voice},
			}},
		},
	}
	// Python: float(speed) —— 同时接受数字与字符串形态
	switch sv := body["speed"].(type) {
	case float64:
		asM(asM(geminiBody["generationConfig"])["speechConfig"])["speakingRate"] = sv
	case int:
		asM(asM(geminiBody["generationConfig"])["speechConfig"])["speakingRate"] = float64(sv)
	case string:
		if f, err := strconv.ParseFloat(sv, 64); err == nil {
			asM(asM(geminiBody["generationConfig"])["speechConfig"])["speakingRate"] = f
		}
	}
	return geminiBody
}

// GeminiTtsResponseToOpenaiAudio 对应 gemini_tts_response_to_openai_audio。
func GeminiTtsResponseToOpenaiAudio(data M) []byte {
	candidates := asS(data["candidates"])
	if len(candidates) == 0 {
		return []byte{}
	}
	parts := asS(asM(asM(candidates[0])["content"])["parts"])
	for _, raw := range parts {
		if inline, ok := asM(raw)["inlineData"]; ok {
			b, err := base64.StdEncoding.DecodeString(str(asM(inline)["data"]))
			if err == nil {
				return b
			}
			return []byte{}
		}
	}
	return []byte{}
}

// OpenaiVideoRequest 对应 openai_video_request。
func OpenaiVideoRequest(body M) M {
	image := body["image"]
	if image == nil {
		image = body["init_image"]
	}
	return M{
		"model": body["model"], "prompt": body["prompt"], "image": image,
		"images": defaultSlice(body["images"]),
		"mode":  defaultStrVal(body["mode"], "ti2vid"),
		"n":     defaultNum(body["n"], 1),
		"size":  defaultStrVal(body["size"], "1152x768"),
		"num_frames":  defaultNum(body["num_frames"], 121),
		"frame_rate":  defaultNum(body["frame_rate"], 24),
		"seed":        body["seed"],
		"negative_prompt": body["negative_prompt"],
		"extra_body":  defaultMap(body["extra_body"]),
	}
}

func defaultSlice(v any) any {
	if v == nil {
		return S{}
	}
	return v
}
func defaultStrVal(v any, def string) any {
	if v == nil {
		return def
	}
	return v
}
func defaultMap(v any) any {
	if v == nil {
		return M{}
	}
	return v
}

// VideoRequestToGemini 对应 video_request_to_gemini。
func VideoRequestToGemini(body M) M {
	instances := S{M{"prompt": str(body["prompt"])}}
	if image := str(body["image"]); image != "" {
		imgVal := M{"bytesBase64Encoded": ""}
		if strings.HasPrefix(image, "gs://") {
			imgVal = M{"gcsUri": image}
		}
		asM(instances[0])["image"] = imgVal
	}
	params := M{}
	if num(body["num_frames"]) != 0 {
		params["sampleCount"] = defaultNum(body["n"], 1)
	}
	if v, ok := body["seed"]; ok && v != nil {
		params["seed"] = v
	}
	return M{"instances": instances, "parameters": params}
}

// VideoResponseToOpenai 对应 video_response_to_openai。
func VideoResponseToOpenai(data M, taskID string) M {
	if _, ok := data["task_id"]; ok {
		return videoEnvelope(str(data["task_id"]), str(data["status"]), str(data["video_url"]), num(data["created"]))
	}
	if _, ok := data["id"]; ok {
		url := str(data["video_url"])
		if url == "" {
			url = str(data["url"])
		}
		return videoEnvelope(str(data["id"]), str(data["status"]), url, num(data["created"]))
	}
	if name := str(data["name"]); name != "" {
		id := name
		if i := strings.LastIndex(name, "/"); i >= 0 {
			id = name[i+1:]
		}
		status := "in_progress"
		if bnum(data["done"]) {
			status = "completed"
		}
		return M{"id": id, "object": "video.generation", "status": status, "created": nowUnix()}
	}
	id := taskID
	if id == "" {
		id = "vid-" + uuidHex(12)
	}
	return M{"id": id, "object": "video.generation", "status": "unknown", "raw": data, "created": nowUnix()}
}

func videoEnvelope(id, status, url string, created int) M {
	if created == 0 {
		created = int(nowUnix())
	}
	if status == "" {
		status = "queued"
	}
	return M{
		"id": id, "object": "video.generation", "status": status,
		"video_url": url, "created": created,
	}
}

// ResponsesPassthrough 与 Python _RESPONSES_PASSTHROUGH 一致。
var responsesPassthrough = []string{
	"temperature", "top_p", "seed", "frequency_penalty", "presence_penalty",
	"stop", "user", "service_tier", "parallel_tool_calls",
}

// ChatToResponsesRequest 对应 chat_to_responses_request。
func ChatToResponsesRequest(body M, modelID string) M {
	instructions := ""
	inputItems := []M{}
	for _, raw := range asS(body["messages"]) {
		msg := asM(raw)
		if msg == nil {
			continue
		}
		role := str(msg["role"])
		if role == "" {
			role = "user"
		}
		blocks := iterContentBlocks(msg["content"])
		if role == "system" {
			texts := []string{}
			for _, b := range blocks {
				if str(b["type"]) == "text" {
					texts = append(texts, str(b["text"]))
				}
			}
			instructions += strings.Join(texts, "\n")
			continue
		}
		if role == "assistant" && len(asS(msg["tool_calls"])) > 0 {
			for _, rawTC := range asS(msg["tool_calls"]) {
				tc := asM(rawTC)
				if tc == nil {
					continue
				}
				fn := asM(tc["function"])
				args := fn["arguments"]
				if _, ok := args.(M); ok {
					args = jsonStrNoASCII(args)
				}
				if args == nil {
					args = ""
				}
				id := str(tc["id"])
				if id == "" {
					id = "call_" + uuidHex(16)
				}
				inputItems = append(inputItems, M{
					"type": "function_call", "call_id": id,
					"name": str(fn["name"]), "arguments": args,
				})
			}
			continue
		}
		if role == "tool" {
			out := msg["content"]
			if _, ok := out.(string); !ok {
				out = jsonStrNoASCII(out)
			}
			inputItems = append(inputItems, M{
				"type": "function_call_output",
				"call_id": str(msg["tool_call_id"]), "output": out,
			})
			continue
		}
		contentItems := []M{}
		for _, b := range blocks {
			switch str(b["type"]) {
			case "text":
				contentItems = append(contentItems, M{"type": "input_text", "text": str(b["text"])})
			case "image_url":
				img := asM(b["image_url"])
				item := M{"type": "input_image", "image_url": str(img["url"])}
				if detail := str(img["detail"]); detail != "" {
					item["detail"] = detail
				}
				contentItems = append(contentItems, item)
			case "input_audio":
				audio := asM(b["input_audio"])
				format := str(audio["format"])
				if format == "" {
					format = "wav"
				}
				contentItems = append(contentItems, M{
					"type": "input_audio", "data": str(audio["data"]), "format": format,
				})
			}
		}
		if len(contentItems) == 0 {
			continue
		}
		outRole := "user"
		if role == "assistant" {
			outRole = "assistant"
		}
		inputItems = append(inputItems, M{"role": outRole, "content": contentItems})
	}

	req := M{
		"model": modelID, "instructions": instructions, "input": inputItems,
		"stream": bnum(body["stream"]), "store": false,
	}
	if v, ok := body["temperature"]; ok {
		req["temperature"] = v
	}
	if v, ok := body["top_p"]; ok {
		req["top_p"] = v
	}
	tools := []M{}
	for _, fn := range iterFunctionTools(body["tools"]) {
		f := asM(fn["function"])
		params := f["parameters"]
		if params == nil {
			params = M{"type": "object", "properties": M{}}
		}
		tools = append(tools, M{
			"type": "function", "name": str(f["name"]),
			"description": str(f["description"]), "parameters": params,
		})
	}
	if hasSearchTool(body["tools"]) || body["web_search_options"] != nil {
		tools = append(tools, M{"type": "web_search"})
	}
	if len(tools) > 0 {
		req["tools"] = tools
		if tc, ok := body["tool_choice"]; ok && tc != nil {
			req["tool_choice"] = tc
		}
	}
	return req
}

// ResponsesToChat 对应 responses_to_chat。
func ResponsesToChat(data M, modelID string) M {
	text := ""
	toolCalls := []M{}
	for _, raw := range asS(data["output"]) {
		out := asM(raw)
		if out == nil {
			continue
		}
		switch str(out["type"]) {
		case "message":
			for _, rawC := range asS(out["content"]) {
				c := asM(rawC)
				if c == nil {
					continue
				}
				switch str(c["type"]) {
				case "output_text":
					text += str(c["text"])
				case "output_image":
					url := str(c["image_url"])
					if url == "" {
						url = str(c["url"])
					}
					if url != "" {
						text += "![image](" + url + ")"
					}
				}
			}
		case "function_call":
			args := out["arguments"]
			if m, ok := args.(M); ok {
				args = jsonStrNoASCII(m)
			}
			if args == nil {
				args = ""
			}
			id := str(out["call_id"])
			if id == "" {
				id = "call_" + uuidHex(16)
			}
			toolCalls = append(toolCalls, M{
				"id": id, "type": "function",
				"function": M{"name": str(out["name"]), "arguments": args},
			})
		}
	}
	usage := asM(data["usage"])
	message := M{"role": "assistant", "content": text}
	if len(toolCalls) > 0 {
		message["tool_calls"] = toolCalls
	}
	finish := "stop"
	if len(toolCalls) > 0 {
		finish = "tool_calls"
	}
	id := str(data["id"])
	if id == "" {
		id = "chatcmpl-" + uuidHex(12)
	}
	inTok, outTok := num(usage["input_tokens"]), num(usage["output_tokens"])
	total := num(usage["total_tokens"])
	if total == 0 {
		total = inTok + outTok
	}
	return M{
		"id": id, "object": "chat.completion", "created": nowUnix(), "model": modelID,
		"choices": S{M{"index": 0, "message": message, "finish_reason": finish}},
		"usage": M{"prompt_tokens": inTok, "completion_tokens": outTok, "total_tokens": total},
	}
}

// ResponsesRequestToChat 对应 responses_request_to_chat。
func ResponsesRequestToChat(body M) M {
	chat := M{"model": str(body["model"])}
	messages := []M{}
	if text := ResponsesTextOf(body["instructions"]); strings.TrimSpace(text) != "" {
		messages = append(messages, M{"role": "system", "content": text})
	}
	if s, ok := body["input"].(string); ok {
		if s != "" {
			messages = append(messages, M{"role": "user", "content": s})
		}
	} else {
		messages = append(messages, responsesInputToChatMessages(body["input"])...)
	}
	chat["messages"] = messages
	if bnum(body["stream"]) {
		chat["stream"] = true
	}
	if v, ok := body["max_output_tokens"]; ok && v != nil {
		chat["max_tokens"] = v
	}
	for _, key := range responsesPassthrough {
		if v, ok := body[key]; ok && v != nil {
			chat[key] = v
		}
	}
	tools, searchTools := responsesToolsToChat(body["tools"])
	if len(tools) > 0 {
		chat["tools"] = tools
	}
	if len(searchTools) > 0 {
		chat["web_search_options"] = M{}
	}
	tc := body["tool_choice"]
	if len(tools) > 0 && tc != nil {
		chat["tool_choice"] = tc
	}
	if reasoning := asM(body["reasoning"]); reasoning != nil {
		if effort := str(reasoning["effort"]); effort != "" {
			chat["reasoning_effort"] = effort
		}
	}
	if textCfg := asM(body["text"]); textCfg != nil {
		if format := asM(textCfg["format"]); format != nil {
			chat["response_format"] = format
		}
	}
	if v, ok := body["_direct_provider_id"]; ok && v != nil {
		chat["_direct_provider_id"] = v
	}
	return chat
}

// responsesToolsToChat 对应 _responses_tools_to_chat。
func responsesToolsToChat(tools any) ([]M, []M) {
	out := []M{}
	search := []M{}
	for _, raw := range asS(tools) {
		t := asM(raw)
		if t == nil {
			continue
		}
		if isSearchTool(t) {
			search = append(search, M{"type": "web_search"})
			continue
		}
		if str(t["type"]) != "function" {
			continue
		}
		if _, ok := t["function"]; ok {
			out = append(out, t)
			continue
		}
		fn := M{}
		for k, v := range t {
			if k != "type" {
				fn[k] = v
			}
		}
		if str(fn["name"]) != "" {
			out = append(out, M{"type": "function", "function": fn})
		}
	}
	return out, search
}

// responsesInputToChatMessages 对应 _responses_input_to_chat_messages。
func responsesInputToChatMessages(rawInput any) []M {
	messages := []M{}
	pending := []M{}
	flush := func() {
		if len(pending) > 0 {
			messages = append(messages, M{"role": "assistant", "content": "", "tool_calls": append([]M{}, pending...)})
			pending = []M{}
		}
	}
	for _, raw := range asS(rawInput) {
		if s, ok := raw.(string); ok {
			if s != "" {
				flush()
				messages = append(messages, M{"role": "user", "content": s})
			}
			continue
		}
		item := asM(raw)
		if item == nil {
			continue
		}
		switch str(item["type"]) {
		case "reasoning":
			continue
		case "function_call":
			args := item["arguments"]
			if args == nil {
				args = ""
			}
			if _, ok := args.(M); ok {
				args = jsonStrNoASCII(args)
			}
			id := str(item["call_id"])
			if id == "" {
				id = "call_" + uuidHex(16)
			}
			pending = append(pending, M{
				"id": id, "type": "function",
				"function": M{"name": str(item["name"]), "arguments": args},
			})
			continue
		case "function_call_output":
			flush()
			out := item["output"]
			if _, ok := out.(string); !ok {
				out = jsonStrNoASCII(out)
			}
			messages = append(messages, M{"role": "tool", "tool_call_id": str(item["call_id"]), "content": out})
			continue
		}
		flush()
		role := str(item["role"])
		if role == "" {
			role = "user"
		}
		if s, ok := item["content"].(string); ok {
			if s != "" {
				messages = append(messages, M{"role": role, "content": s})
			}
		} else if blocks := responsesContentToOpenAI(item["content"]); len(blocks) > 0 {
			messages = append(messages, M{"role": role, "content": blocks})
		}
	}
	flush()
	return messages
}

// responsesContentToOpenAI 对应 _responses_content_to_openai。
func responsesContentToOpenAI(content any) []M {
	blocks := []M{}
	if s, ok := content.(string); ok {
		if s != "" {
			return []M{{"type": "text", "text": s}}
		}
		return []M{}
	}
	for _, raw := range asS(content) {
		b := asM(raw)
		if b == nil {
			continue
		}
		switch str(b["type"]) {
		case "input_text", "output_text", "text", "summary_text":
			blocks = append(blocks, M{"type": "text", "text": str(b["text"])})
		case "input_image":
			url := b["image_url"]
			if m := asM(url); m != nil {
				url = m["url"]
			}
			if url == nil || url == "" {
				url = b["url"]
			}
			if url == nil || url == "" {
				url = b["file_id"]
			}
			if u := str(url); u != "" {
				image := M{"url": u}
				if detail := str(b["detail"]); detail != "" {
					image["detail"] = detail
				}
				blocks = append(blocks, M{"type": "image_url", "image_url": image})
			}
		case "input_audio":
			audio := asM(b["input_audio"])
			if audio == nil {
				audio = b
			}
			format := str(audio["format"])
			if format == "" {
				format = "wav"
			}
			blocks = append(blocks, M{
				"type": "input_audio",
				"input_audio": M{"data": str(audio["data"]), "format": format},
			})
		case "input_file":
			ref := str(b["file_id"])
			if ref == "" {
				ref = str(b["filename"])
			}
			if ref == "" {
				ref = str(b["file_url"])
			}
			if ref != "" {
				blocks = append(blocks, M{"type": "text", "text": "[file: " + ref + "]"})
			}
		}
	}
	return blocks
}

// FinishReasonToStatus 与 Python _FINISH_REASON_TO_STATUS 一致。
var finishReasonToStatus = map[string][2]any{
	"stop":          {"completed", nil},
	"tool_calls":    {"completed", nil},
	"function_call": {"completed", nil},
	"content_filter": {"incomplete", "content_filter"},
	"length":         {"incomplete", "max_output_tokens"},
}

// ResponseEnvelope 对应 response_envelope。
func ResponseEnvelope(id, model, status string, output []M, usage M, created int, maxTokens int) M {
	if created == 0 {
		created = int(nowUnix())
	}
	return M{
		"id": id, "object": "response", "created_at": created, "status": status,
		"error": nil, "incomplete_details": nil, "instructions": nil,
		"max_output_tokens": maxTokens, "model": model, "output": output,
		"parallel_tool_calls": true, "previous_response_id": nil,
		"reasoning": M{"effort": nil, "summary": nil}, "store": false,
		"temperature": 1.0, "text": M{"format": M{"type": "text"}},
		"tool_choice": "auto", "tools": S{}, "top_p": 1.0,
		"truncation": "disabled", "usage": usage, "user": nil, "metadata": M{},
	}
}

// ChatCompletionToResponse 对应 chat_completion_to_response。
func ChatCompletionToResponse(data M, modelID, responseID string) M {
	return ChatCompletionToResponseWithOpts(data, modelID, responseID, "", 0)
}

// ChatCompletionToResponseWithOpts 完整签名（含可选参数）。
func ChatCompletionToResponseWithOpts(data M, modelID, responseID, instructions string, maxTokens int) M {
	choices := asS(data["choices"])
	choice := M{}
	if len(choices) > 0 { choice = asM(choices[0]) }
	message := asM(choice["message"])
	text := ResponsesTextOf(message["content"])
	finishReason := str(choice["finish_reason"])
	output := []M{}
	if text != "" {
		output = append(output, M{
			"id": "msg_" + uuidHex(20), "type": "message", "status": "completed",
			"role": "assistant",
			"content": S{M{"type": "output_text", "text": text, "annotations": S{}}},
		})
	}
	for _, raw := range asS(message["tool_calls"]) {
		tc := asM(raw)
		if tc == nil { continue }
		fn := asM(tc["function"])
		id := str(tc["id"])
		if id == "" { id = "call_" + uuidHex(20) }
		output = append(output, M{
			"id": "fc_" + uuidHex(20), "type": "function_call", "status": "completed",
			"call_id": id, "name": str(fn["name"]), "arguments": str(fn["arguments"]),
		})
	}
	statusPair, ok := finishReasonToStatus[finishReason]
	if !ok { statusPair = [2]any{"completed", nil} }
	if responseID == "" { responseID = "resp_" + uuidHex(24) }
	var incomplete any
	if reason := statusPair[1]; reason != nil { incomplete = M{"reason": reason} }
	created := num(data["created"])
	usage := chatUsageToResponses(asM(data["usage"]))
	envelope := ResponseEnvelope(responseID, modelID, str(statusPair[0]), output, usage, created, maxTokens)
	envelope["incomplete_details"] = incomplete
	if instructions != "" { envelope["instructions"] = instructions } else { envelope["instructions"] = nil }
	if maxTokens <= 0 { envelope["max_output_tokens"] = nil }
	return envelope
}


// chatUsageToResponses 对应 _chat_usage_to_responses。
func chatUsageToResponses(usage M) M {
	if usage == nil {
		return nil
	}
	inTok := num(usage["prompt_tokens"])
	outTok := num(usage["completion_tokens"])
	total := num(usage["total_tokens"])
	if total == 0 {
		total = inTok + outTok
	}
	dIn := asM(usage["prompt_tokens_details"])
	dOut := asM(usage["completion_tokens_details"])
	return M{
		"input_tokens":          inTok,
		"input_tokens_details":  M{"cached_tokens": num(dIn["cached_tokens"])},
		"output_tokens":         outTok,
		"output_tokens_details": M{"reasoning_tokens": num(dOut["reasoning_tokens"])},
		"total_tokens":          total,
	}
}

// ConvertOpenaiStreamToClaudeChunks 对应 convert_openai_stream_to_claude_chunks。
// 返回 SSE 事件字符串；state 跨 chunk 累积工具调用块。
func ConvertOpenaiStreamToClaudeChunks(chunk M, msgID string, state M) any {
	choices := asS(chunk["choices"])
	if len(choices) == 0 {
		return nil
	}
	choice := asM(choices[0])
	delta := asM(choice["delta"])
	finish := str(choice["finish_reason"])
	content := str(delta["content"])
	if state == nil {
		state = M{}
	}
	toolBlocks := asM(state["_claude_tool_blocks"])
	if toolBlocks == nil {
		toolBlocks = M{}
		state["_claude_tool_blocks"] = toolBlocks
	}
	nextIndex := asS(state["_claude_next_index"])
	if nextIndex == nil {
		nextIndex = S{0}
		state["_claude_next_index"] = nextIndex
	}
	events := []string{}
	if content != "" {
		event := M{
			"type": "content_block_delta", "index": 0,
			"delta": M{"type": "text_delta", "text": content},
		}
		events = append(events, "event: content_block_delta\ndata: "+jsonStrNoASCII(event)+"\n\n")
	}
	for _, raw := range asS(delta["tool_calls"]) {
		tc := asM(raw)
		if tc == nil {
			continue
		}
		idx := num(tc["index"])
		key := strconv.Itoa(idx)
		block := asM(toolBlocks[key])
		if block == nil {
			bidx := num(nextIndex[0])
			nextIndex[0] = bidx + 1
			block = M{"block_index": bidx, "started": false}
			toolBlocks[key] = block
		}
		if !bnum(block["started"]) {
			id := str(tc["id"])
			if id == "" {
				id = toolCallID()
			}
			startEvent := M{
				"type": "content_block_start", "index": num(block["block_index"]),
				"content_block": M{"type": "tool_use", "id": id, "name": str(asM(tc["function"])["name"]), "input": M{}},
			}
			events = append(events, "event: content_block_start\ndata: "+jsonStrNoASCII(startEvent)+"\n\n")
			block["started"] = true
		}
		if arg := str(asM(tc["function"])["arguments"]); arg != "" {
			deltaEvent := M{
				"type": "content_block_delta", "index": num(block["block_index"]),
				"delta": M{"type": "input_json_delta", "partial_json": arg},
			}
			events = append(events, "event: content_block_delta\ndata: "+jsonStrNoASCII(deltaEvent)+"\n\n")
		}
	}
	if finish == "stop" || finish == "tool_calls" {
		keys := []string{}
		for k := range toolBlocks {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			stopEvent := M{"type": "content_block_stop", "index": num(asM(toolBlocks[k])["block_index"])}
			events = append(events, "event: content_block_stop\ndata: "+jsonStrNoASCII(stopEvent)+"\n\n")
		}
		events = append(events, "event: message_stop\ndata: "+jsonStrNoASCII(M{"type": "message_stop"})+"\n\n")
	}
	return strings.Join(events, "")
}

// ConvertOpenaiStreamToGeminiChunks 对应 convert_openai_stream_to_gemini_chunks。
func ConvertOpenaiStreamToGeminiChunks(chunk M, state M) any {
	choices := asS(chunk["choices"])
	if len(choices) == 0 {
		return nil
	}
	choice := asM(choices[0])
	delta := asM(choice["delta"])
	finish := str(choice["finish_reason"])
	content := str(delta["content"])
	if state == nil {
		state = M{}
	}
	pending := asM(state["_gemini_tool_calls"])
	if pending == nil {
		pending = M{}
		state["_gemini_tool_calls"] = pending
	}
	for _, raw := range asS(delta["tool_calls"]) {
		tc := asM(raw)
		if tc == nil {
			continue
		}
		idx := strconv.Itoa(num(tc["index"]))
		acc := asM(pending[idx])
		if acc == nil {
			acc = M{"id": "", "name": "", "arguments": ""}
			pending[idx] = acc
		}
		if id := str(tc["id"]); id != "" {
			acc["id"] = id
		}
		fn := asM(tc["function"])
		if name := str(fn["name"]); name != "" {
			acc["name"] = name
		}
		if arg := str(fn["arguments"]); arg != "" {
			acc["arguments"] = str(acc["arguments"]) + arg
		}
	}
	lines := []string{}
	if content != "" {
		lines = append(lines, jsonStrNoASCII(M{
			"candidates": S{M{"content": M{"parts": S{M{"text": content}}, "role": "model"}}},
		})+"\n")
	}
	if (finish == "stop" || finish == "tool_calls") && len(pending) > 0 {
		parts := []M{}
		keys := []string{}
		for k := range pending {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			acc := asM(pending[k])
			args := str(acc["arguments"])
			if args == "" {
				args = "{}"
			}
			var argsObj any
			if err := jsonUnmarshalImpl(args, &argsObj); err != nil {
				argsObj = M{}
			}
			parts = append(parts, M{"functionCall": M{"name": str(acc["name"]), "args": argsObj}})
		}
		lines = append(lines, jsonStrNoASCII(M{
			"candidates": S{M{
				"content": M{"parts": parts, "role": "model"}, "finishReason": "STOP",
			}},
		})+"\n")
	}
	if (finish == "stop" || finish == "tool_calls") && len(pending) == 0 {
		lines = append(lines, jsonStrNoASCII(M{
			"candidates": S{M{
				"content": M{"parts": S{}, "role": "model"}, "finishReason": "STOP",
			}},
		})+"\n")
	}
	return strings.Join(lines, "")
}
