package zcode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

var defaultModels = []M{
	{"model_id": "GLM-5.3", "display_name": "GLM-5.3", "context_window": 1000000, "is_multimodal": true},
	{"model_id": "GLM-5.3-Flash", "display_name": "GLM-5.3 Flash", "context_window": nil, "is_multimodal": true},
}

// DefaultModels 返回 ZCode 静态模型目录（供 /api/cli/zcode/models 同步）。
func DefaultModels() []M {
	out := make([]M, len(defaultModels))
	copy(out, defaultModels)
	return out
}

var httpClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout: 15 * time.Second, KeepAlive: 5 * time.Minute,
		}).DialContext,
		MaxIdleConns: 200, MaxIdleConnsPerHost: 50,
		IdleConnTimeout: 5 * time.Minute,
		ForceAttemptHTTP2: true,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	},
}

func sendRequest(ctx context.Context, jwt string, body M, timeout time.Duration, stream bool) (*http.Response, error) {
	payload, _ := json.Marshal(body) // ZCode 上游对字段顺序不敏感
	req, err := http.NewRequestWithContext(ctx, "POST", apiBase+messagesPath, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for k, v := range ChatHeaders(jwt, "", "", "", "") {
		if s, ok := v.(string); ok {
			req.Header.Set(k, s)
		}
	}
	c := *httpClient
	c.Timeout = timeout
	resp, err := c.Do(req)
	_ = stream
	return resp, err
}

func errorMessageFrom(status int, content []byte) string {
	text := strings.TrimSpace(string(content))
	var data any
	if json.Unmarshal([]byte(text), &data) == nil {
		if m := asM(data); m != nil {
			if e := asM(m["error"]); e != nil {
				if msg := asStr(e["message"]); msg != "" {
					return msg
				}
			}
			if msg := asStr(m["msg"]); msg != "" {
				return fmt.Sprintf("%s (code=%v)", msg, m["code"])
			}
			if msg := asStr(m["message"]); msg != "" {
				return fmt.Sprintf("%s (code=%v)", msg, m["code"])
			}
		}
	}
	if len(text) > 300 {
		text = text[:300]
	}
	if text == "" {
		return fmt.Sprintf("HTTP %d", status)
	}
	return text
}

func raiseForResponse(resp *http.Response, content []byte) error {
	if resp.StatusCode < 400 {
		return nil
	}
	code := PeekJSONCode(string(content))
	message := errorMessageFrom(resp.StatusCode, content)
	var retry *int
	if resp.StatusCode == 429 {
		if s := resp.Header.Get("retry-after"); s != "" {
			if n, ok := parseInt(s); ok {
				retry = &n
			}
		}
	}
	return MapError(resp.StatusCode, code, message, retry)
}

func parseInt(s string) (int, bool) {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func raiseForBody(data M, status int) error {
	code := data["code"]
	cn, ok := code.(float64)
	if !ok || cn == 0 {
		return nil
	}
	n := int(cn)
	message := asStr(data["msg"])
	if message == "" {
		message = asStr(data["message"])
	}
	if message == "" {
		message = fmt.Sprintf("code %d", n)
	}
	return MapError(status, &n, message, nil)
}

type sseItem struct {
	Event string
	Data  M
}

func parseSSE(content []byte) []sseItem {
	var out []sseItem
	currentEvent := ""
	scanner := bufio.NewScanner(bytes.NewReader(content))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event:") {
			currentEvent = strings.TrimSpace(line[6:])
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(line[5:])
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var data M
		if json.Unmarshal([]byte(payload), &data) != nil || data == nil {
			continue
		}
		ev := asStr(data["type"])
		if ev == "" {
			ev = currentEvent
		}
		out = append(out, sseItem{Event: ev, Data: data})
	}
	return out
}

// ChatCompletion 非流式：返回 OpenAI chat.completion（上游 SSE 也会聚合成一条）。
func ChatCompletion(ctx context.Context, jwt, modelID string, requestBody M, temperature *float64, reasoningEffort string, timeout time.Duration) (M, error) {
	req := deepCopyM(requestBody)
	req["model"] = modelID
	req["stream"] = false
	if temperature != nil {
		req["temperature"] = *temperature
	}
	if reasoningEffort != "" {
		req["reasoning_effort"] = reasoningEffort
	}
	body := NormalizeBody(OpenAIToAnthropic(req), jwt)
	if timeout <= 0 {
		timeout = 600 * time.Second
	}
	resp, err := sendRequest(ctx, jwt, body, timeout, false)
	if err != nil {
		if ctx.Err() != nil {
			return nil, &ZcodeError{Status: 504, Message: "ZCode 上游超时", Code: "timeout"}
		}
		return nil, &ZcodeError{Status: 502, Message: "无法连接 ZCode 上游: " + err.Error(), Code: "connection_error"}
	}
	defer resp.Body.Close()
	content, _ := io.ReadAll(resp.Body)
	if err := raiseForResponse(resp, content); err != nil {
		return nil, err
	}
	ctype := resp.Header.Get("content-type")
	if strings.Contains(ctype, "text/event-stream") {
		textParts, reasoningParts := []string{}, []string{}
		toolCalls := make([]any, 0)
		finish := ""
		var usage M
		var curTool M
		var argsParts []string
		for _, ev := range parseSSE(content) {
			switch ev.Event {
			case "message_start":
				if u := usageFrom(asM(ev.Data["message"])); u != nil {
					usage = u
				}
			case "content_block_start":
				cb := asM(ev.Data["content_block"])
				if cb != nil && asStr(cb["type"]) == "tool_use" {
					idx := ev.Data["index"]
					if idx == nil {
						idx = 0
					}
					curTool = M{"index": idx, "id": cb["id"], "type": "function",
						"function": M{"name": cb["name"], "arguments": ""}}
					argsParts = nil
				}
			case "content_block_delta":
				d := asM(ev.Data["delta"])
				if d == nil {
					continue
				}
				switch asStr(d["type"]) {
				case "text_delta":
					textParts = append(textParts, asStr(d["text"]))
				case "thinking_delta":
					reasoningParts = append(reasoningParts, asStr(d["thinking"]))
				case "input_json_delta":
					argsParts = append(argsParts, asStr(d["partial_json"]))
				}
			case "content_block_stop":
				if curTool != nil {
					fn := asM(curTool["function"])
					if fn != nil {
						fn["arguments"] = strings.Join(argsParts, "")
					}
					toolCalls = append(toolCalls, curTool)
					curTool, argsParts = nil, nil
				}
			case "message_delta":
				md := asM(ev.Data["delta"])
				if md != nil {
					if sr := asStr(md["stop_reason"]); sr != "" {
						if mapped, ok := stopReasonMap[sr]; ok {
							finish = mapped
						} else {
							finish = "stop"
						}
					}
				}
				if u := usageFrom(ev.Data); u != nil {
					usage = u
				}
			}
		}
		contentStr := strings.Join(textParts, "")
		var contentOut any = nil
		if contentStr != "" {
			contentOut = contentStr
		}
		msg := M{"role": "assistant", "content": contentOut}
		reasoningStr := strings.Join(reasoningParts, "")
		if reasoningStr != "" {
			msg["reasoning_content"] = reasoningStr
		}
		if len(toolCalls) > 0 {
			msg["tool_calls"] = toolCalls
		}
		if contentOut == nil && reasoningStr != "" {
			msg["content"] = reasoningStr
			delete(msg, "reasoning_content")
		}
		if finish == "" {
			finish = "stop"
		}
		if usage == nil {
			usage = M{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}
		}
		return M{"id": "chatcmpl-" + strings.ReplaceAll(newUUID(), "-", "")[:12],
			"object": "chat.completion", "created": nowUnix(), "model": modelID,
			"choices": []any{M{"index": 0, "message": msg, "finish_reason": finish}},
			"usage":  usage}, nil
	}
	var data M
	if json.Unmarshal(content, &data) != nil {
		return nil, &ZcodeError{Status: 502, Message: "ZCode 返回非 JSON", Code: "invalid_upstream"}
	}
	if data == nil || asStr(data["type"]) == "error" {
		return nil, &ZcodeError{Status: 502, Message: "ZCode 返回异常: " + truncStr(string(content), 300), Code: "invalid_upstream"}
	}
	if err := raiseForBody(data, resp.StatusCode); err != nil {
		return nil, err
	}
	return AnthropicMessageToOpenAI(data, modelID), nil
}

func truncStr(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// StreamChunks 流式：逐 OpenAI chunk 回调（由 forwarder 包装成 SSE 帧）。
func StreamChunks(ctx context.Context, jwt, modelID string, requestBody M, temperature *float64, reasoningEffort string, timeout time.Duration, onChunk func(M) error) error {
	req := deepCopyM(requestBody)
	req["model"] = modelID
	req["stream"] = true
	if temperature != nil {
		req["temperature"] = *temperature
	}
	if reasoningEffort != "" {
		req["reasoning_effort"] = reasoningEffort
	}
	body := NormalizeBody(OpenAIToAnthropic(req), jwt)
	if timeout <= 0 {
		timeout = 600 * time.Second
	}
	resp, err := sendRequest(ctx, jwt, body, timeout, true)
	if err != nil {
		if ctx.Err() != nil {
			return &ZcodeError{Status: 504, Message: "ZCode 上游超时", Code: "timeout"}
		}
		return &ZcodeError{Status: 502, Message: "无法连接 ZCode 上游: " + err.Error(), Code: "connection_error"}
	}
	defer resp.Body.Close()
	content, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return raiseForResponse(resp, content)
	}
	ctype := resp.Header.Get("content-type")
	if strings.Contains(ctype, "application/json") {
		var errBody M
		if json.Unmarshal(content, &errBody) != nil {
			return &ZcodeError{Status: 502, Message: "ZCode 上游返回非 JSON", Code: "invalid_upstream"}
		}
		if err := raiseForBody(errBody, resp.StatusCode); err != nil {
			return err
		}
		return &ZcodeError{Status: 502, Message: "ZCode 上游返回异常: " + truncStr(string(content), 200), Code: "invalid_upstream"}
	}
	completionID := "chatcmpl-" + strings.ReplaceAll(newUUID(), "-", "")[:12]
	for _, ev := range parseSSE(content) {
		chunk := AnthEventToOpenAI(ev.Event, ev.Data, completionID, modelID)
		if chunk != nil {
			if err := onChunk(chunk); err != nil {
				return err
			}
		}
	}
	return nil
}
