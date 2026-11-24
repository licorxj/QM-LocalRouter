package opencode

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

type Client struct {
	BaseURL     string
	Password    string
	Timeout     time.Duration
	BridgeTools bool

	http *http.Client
}

func NewClient(baseURL, password string, timeout time.Duration) *Client {
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	if timeout <= 0 {
		timeout = 600 * time.Second
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"), Password: password, Timeout: timeout,
		http: &http.Client{Transport: &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 5 * time.Minute}).DialContext,
			MaxIdleConns: 200, MaxIdleConnsPerHost: 50, IdleConnTimeout: 5 * time.Minute,
			ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		}},
	}
}

func (c *Client) request(ctx context.Context, method, path string, body any) (M, error) {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range AuthHeader(c.Password) {
		if s, ok := v.(string); ok {
			req.Header.Set(k, s)
		}
	}
	ctx2, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	resp, err := c.http.Do(req.WithContext(ctx2))
	if err != nil {
		if ctx2.Err() != nil {
			return nil, &OpenCodeError{Status: 504, Message: "OpenCode 服务端超时", Code: "timeout"}
		}
		return nil, &OpenCodeError{Status: 502, Message: "无法连接 OpenCode 服务端: " + err.Error(), Code: "connection_error"}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == 401 {
		return nil, &OpenCodeError{Status: 401, Message: "OpenCode 服务端密码错误或未授权", Code: "unauthorized"}
	}
	if resp.StatusCode >= 400 {
		text := string(raw)
		if len(text) > 300 {
			text = text[:300]
		}
		if text == "" {
			text = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, &OpenCodeError{Status: resp.StatusCode, Message: "OpenCode 服务端错误: " + text, Code: "upstream_error"}
	}
	if len(raw) == 0 {
		return M{}, nil
	}
	var data M
	if json.Unmarshal(raw, &data) != nil {
		return nil, &OpenCodeError{Status: 502, Message: "OpenCode 返回非 JSON", Code: "invalid_upstream"}
	}
	if data == nil {
		return M{}, nil
	}
	return data, nil
}

func (c *Client) Health(ctx context.Context) (bool, error) {
	data, err := c.request(ctx, "GET", "/global/health", nil)
	if err != nil {
		return false, err
	}
	return data["healthy"] == true, nil
}

// ListModels 对应 list_models。
func (c *Client) ListModels(ctx context.Context) ([]M, error) {
	data, err := c.request(ctx, "GET", "/config/providers", nil)
	if err != nil {
		return nil, err
	}
	providers := asS(data["providers"])
	if providers == nil {
		if pm := asM(data["providers"]); pm != nil {
			for pid, info := range pm {
				item := M{"id": pid}
				for k, v := range asM(info) {
					item[k] = v
				}
				providers = append(providers, item)
			}
		}
	}
	models := []M{}
	for _, raw := range providers {
		p := asM(raw)
		if p == nil {
			continue
		}
		pid := asStr(p["id"])
		if pid == "" {
			pid = asStr(p["name"])
		}
		pm := asM(p["models"])
		if pm == nil {
			continue
		}
		for mid, rawM := range pm {
			mdata := asM(rawM)
			if mdata == nil {
				mdata = M{}
			}
			name := asStr(mdata["name"])
			if name == "" {
				name = asStr(mdata["label"])
			}
			if name == "" {
				name = mid
			}
			models = append(models, M{"id": pid + "/" + mid, "name": name,
				"owned_by": pid, "object": "model", "created": parseReleaseDate(asStr(mdata["release_date"]))})
		}
	}
	return models, nil
}

func parseReleaseDate(release string) int64 {
	if release == "" {
		return 1704067200
	}
	for _, layout := range []string{"2006-01-02", "2006-01"} {
		if t, err := time.Parse(layout, release); err == nil {
			return t.Unix()
		}
	}
	return 1704067200
}

func (c *Client) createSession(ctx context.Context, model M) (string, error) {
	body := M{"model": M{"providerID": asStr(model["providerID"]), "id": asStr(model["modelID"])}}
	data, err := c.request(ctx, "POST", "/session", body)
	if err != nil {
		return "", err
	}
	sid := asStr(data["id"])
	if sid == "" {
		return "", &OpenCodeError{Status: 502, Message: "OpenCode 未能创建会话", Code: "no_session"}
	}
	return sid, nil
}

func (c *Client) prompt(ctx context.Context, sessionID string, model M, system any, parts []M) error {
	body := M{"parts": parts, "model": model}
	if system != nil && asStr(system) != "" {
		body["system"] = system
	}
	_, err := c.request(ctx, "POST", "/session/"+sessionID+"/message", body)
	return err
}

func (c *Client) deleteSession(ctx context.Context, sessionID string) {
	ctx2, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx2, "DELETE", c.BaseURL+"/session/"+sessionID, nil)
	if err != nil {
		return
	}
	for k, v := range AuthHeader(c.Password) {
		if s, ok := v.(string); ok {
			req.Header.Set(k, s)
		}
	}
	resp, err := c.http.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

type sseEvent struct {
	Type  string
	Props M
}

// subscribeSSE 连上 /global/event，解包嵌套 payload、跳过 sync 重复包。
func (c *Client) subscribeSSE(ctx context.Context, ch chan<- sseEvent, ready chan<- struct{}) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.BaseURL+"/global/event", nil)
	if err != nil {
		return err
	}
	for k, v := range AuthHeader(c.Password) {
		if s, ok := v.(string); ok {
			req.Header.Set(k, s)
		}
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return &OpenCodeError{Status: resp.StatusCode, Message: "OpenCode 事件流订阅失败", Code: "sse_error"}
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	signaled := false
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(line[5:])
		if payload == "" {
			continue
		}
		var env any
		if json.Unmarshal([]byte(payload), &env) != nil {
			continue
		}
		ev := asM(env)
		if ev == nil {
			continue
		}
		inner := asM(ev["payload"])
		if inner == nil {
			inner = ev
		}
		etype := asStr(inner["type"])
		if etype == "" || etype == "sync" {
			if !signaled {
				signaled = true
				close(ready)
			}
			continue
		}
		if !signaled {
			signaled = true
			close(ready)
		}
		props := asM(inner["properties"])
		if props == nil {
			props = M{}
		}
		select {
		case ch <- sseEvent{Type: etype, Props: props}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if !signaled {
		close(ready)
	}
	return scanner.Err()
}

type collectResult struct {
	Content   string
	Reasoning string
	Error     any
	Flag      string
}

// collectEvents 消费 SSE 事件直到一条 assistant 回合结束（或流关闭）。
func collectEvents(eventCh <-chan sseEvent, sessionID string, onDelta func(string, bool)) collectResult {
	content, reasoning := "", ""
	activeTools := map[string]bool{}
	partTypes := map[string]string{}
	retryError := ""
	for ev := range eventCh {
		props := ev.Props
		if asStr(props["sessionID"]) != sessionID {
			continue
		}
		switch ev.Type {
		case "session.status":
			if st := asM(props["status"]); st != nil && asStr(st["type"]) == "retry" {
				if msg := asStr(st["message"]); msg != "" {
					retryError = msg
				}
			}
		case "message.part.updated":
			part := asM(props["part"])
			if part == nil {
				continue
			}
			pid, pt := asStr(part["id"]), asStr(part["type"])
			if pid != "" && pt != "" {
				partTypes[pid] = pt
			}
			trackTool(part, activeTools)
			if d, ok := props["delta"].(string); ok && (pt == "text" || pt == "reasoning") {
				if pt == "reasoning" {
					reasoning += d
				} else {
					content += d
				}
				if onDelta != nil {
					onDelta(d, pt == "reasoning")
				}
			}
		case "message.part.delta":
			if asStr(props["field"]) != "text" {
				continue
			}
			d, ok := props["delta"].(string)
			if !ok {
				continue
			}
			pt := partTypes[asStr(props["partID"])]
			if pt != "text" && pt != "reasoning" {
				continue
			}
			if pt == "reasoning" {
				reasoning += d
			} else {
				content += d
			}
			if onDelta != nil {
				onDelta(d, pt == "reasoning")
			}
		case "message.updated":
			info := asM(props["info"])
			if info == nil {
				continue
			}
			if errVal, ok := info["error"]; ok && errVal != nil {
				return collectResult{Content: content, Reasoning: reasoning, Error: errVal}
			}
			for _, raw := range asS(info["parts"]) {
				if p := asM(raw); p != nil {
					trackTool(p, activeTools)
				}
			}
			finish := asStr(info["finish"])
			if finish == "tool" {
				continue
			}
			if finish == "stop" && len(activeTools) > 0 {
				continue
			}
			if finish != "" {
				return collectResult{Content: content, Reasoning: reasoning}
			}
		}
	}
	out := collectResult{Content: content, Reasoning: reasoning}
	if retryError != "" {
		out.Error = M{"name": "UpstreamRetryExhausted", "data": M{"message": retryError}}
	}
	return out
}

func trackTool(part M, active map[string]bool) {
	if asStr(part["type"]) != "tool" {
		return
	}
	pid := asStr(part["id"])
	if pid == "" {
		return
	}
	status := asStr(asM(part["state"])["status"])
	if status == "pending" || status == "running" {
		active[pid] = true
	} else if status == "completed" || status == "error" {
		delete(active, pid)
	}
}

// collectWithPrompt 先建立订阅，就绪后再发 prompt，然后按三段超时收流。
func (c *Client) collectWithPrompt(ctx context.Context, sessionID string, send func() error, onDelta func(string, bool)) (collectResult, error) {
	eventCh := make(chan sseEvent, 256)
	ready := make(chan struct{})
	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()
	go func() {
		_ = c.subscribeSSE(subCtx, eventCh, ready)
		close(eventCh)
	}()
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		return collectResult{}, &OpenCodeError{Status: 502, Message: "OpenCode 事件流订阅失败", Code: "sse_error"}
	}
	if err := send(); err != nil {
		return collectResult{}, err
	}
	resultCh := make(chan collectResult, 1)
	go func() { resultCh <- collectEvents(eventCh, sessionID, onDelta) }()

	start := time.Now()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case res := <-resultCh:
			return res, nil
		case <-ctx.Done():
			return collectResult{}, ctx.Err()
		case <-ticker.C:
			if time.Since(start) >= c.Timeout {
				subCancel()
				return collectResult{Flag: "timeout"},
					&OpenCodeError{Status: 504, Message: "OpenCode 响应超时", Code: "timeout"}
			}
		}
	}
}

// waitForCompletion 对应 _wait_for_completion（SSE 失败时降级轮询）。
func (c *Client) waitForCompletion(ctx context.Context, sessionID string) (collectResult, error) {
	deadline := time.Now().Add(c.Timeout)
	last := collectResult{}
	for time.Now().Before(deadline) {
		data, err := c.request(ctx, "GET", "/session/"+sessionID+"/message", nil)
		if err != nil {
			return last, err
		}
		snap := PollSnapshot(data)
		res := collectResult{Content: asStr(snap["content"]), Reasoning: asStr(snap["reasoning"]), Error: snap["error"]}
		if res.Content != "" || res.Reasoning != "" || res.Error != nil {
			last = res
		}
		if snap["done"] == true {
			return res, nil
		}
		select {
		case <-time.After(400 * time.Millisecond):
		case <-ctx.Done():
			return last, ctx.Err()
		}
	}
	if last.Error != nil || last.Content != "" {
		return last, nil
	}
	return last, &OpenCodeError{Status: 504, Message: "OpenCode 响应超时", Code: "timeout"}
}

// toolChoiceForced 提取强制工具名。
func toolChoiceForced(toolChoice any) string {
	switch tc := toolChoice.(type) {
	case M:
		if fn := asM(tc["function"]); fn != nil {
			return asStr(fn["name"])
		}
	case string:
		if tc != "auto" && tc != "none" && tc != "" {
			return tc
		}
	}
	return ""
}

// ChatCompletion 非流式。
func (c *Client) ChatCompletion(ctx context.Context, messages []any, modelID string, reasoningEffort string,
	temperature float64, maxTokens *int, tools []any, toolChoice any) (M, error) {
	model := ResolveModel(modelID)
	system, parts := BuildParts(messages)
	registry := ToolRegistry(tools)
	_ = normalizeEffort(reasoningEffort)
	_ = maxTokens
	forced := toolChoiceForced(toolChoice)
	inject := c.BridgeTools && len(registry) > 0 && toolChoice != "none"
	if inject {
		section := ToolSystemSection(registry, forced)
		if system != nil && asStr(system) != "" {
			system = asStr(system) + "\n\n" + section
		} else {
			system = section
		}
	}

	sessionID, err := c.createSession(ctx, model)
	if err != nil {
		return nil, err
	}
	defer c.deleteSession(ctx, sessionID)

	sendPrompt := func() error { return c.prompt(ctx, sessionID, model, system, parts) }
	result, err := c.collectWithPrompt(ctx, sessionID, sendPrompt, nil)
	if err != nil {
		if oe, ok := err.(*OpenCodeError); ok && oe.Code == "sse_error" {
			if err := sendPrompt(); err != nil {
				return nil, err
			}
			result, err = c.waitForCompletion(ctx, sessionID)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	if result.Error != nil {
		return nil, &OpenCodeError{Status: 502, Message: errorMessage(result.Error), Code: "assistant_error"}
	}

	finishReason := "stop"
	content, reasoning := result.Content, result.Reasoning
	var toolCalls []M
	if inject {
		content, toolCalls = ParseToolCalls(content, registry)
		if len(toolCalls) > 0 {
			finishReason = "tool_calls"
		}
	}
	if content == "" && reasoning != "" {
		content, reasoning = reasoning, ""
	}
	msg := M{"role": "assistant", "content": nil}
	if content != "" {
		msg["content"] = content
	}
	if reasoning != "" {
		msg["reasoning_content"] = reasoning
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}
	return M{"id": "chatcmpl-" + shortID(), "object": "chat.completion", "created": nowUnix(),
		"model": modelID,
		"choices": []any{M{"index": 0, "message": msg, "finish_reason": finishReason}},
		"usage": M{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}}, nil
}

// StreamChunks 流式：逐 chunk 回调（简化：先聚合再逐块发出，通道语义一致）。
func (c *Client) StreamChunks(ctx context.Context, messages []any, modelID string, reasoningEffort string,
	temperature float64, maxTokens *int, tools []any, toolChoice any, onChunk func(M) error) error {
	model := ResolveModel(modelID)
	system, parts := BuildParts(messages)
	registry := ToolRegistry(tools)
	_ = normalizeEffort(reasoningEffort)
	_ = maxTokens
	forced := toolChoiceForced(toolChoice)
	inject := c.BridgeTools && len(registry) > 0 && toolChoice != "none"
	if inject {
		section := ToolSystemSection(registry, forced)
		if system != nil && asStr(system) != "" {
			system = asStr(system) + "\n\n" + section
		} else {
			system = section
		}
	}
	completionID := "chatcmpl-" + shortID()
	var filter *ToolStreamFilter
	if inject {
		filter = NewToolStreamFilter(registry)
	}

	sessionID, err := c.createSession(ctx, model)
	if err != nil {
		return err
	}
	defer c.deleteSession(ctx, sessionID)

	emit := func(delta M) error {
		return onChunk(M{"id": completionID, "object": "chat.completion.chunk", "created": nowUnix(),
			"model": modelID, "choices": []any{M{"index": 0, "delta": delta}}})
	}
	sendPrompt := func() error { return c.prompt(ctx, sessionID, model, system, parts) }
	result, err := c.collectWithPrompt(ctx, sessionID, sendPrompt, func(text string, isReasoning bool) {
		if isReasoning {
			_ = emit(M{"reasoning_content": text})
			return
		}
		if filter != nil {
			clean, calls := filter.Push(text)
			if clean != "" {
				_ = emit(M{"content": clean})
			}
			for _, call := range calls {
				_ = emit(M{"tool_calls": []any{call}})
			}
		} else {
			_ = emit(M{"content": text})
		}
	})
	if err != nil {
		return err
	}
	if result.Error != nil {
		return &OpenCodeError{Status: 502, Message: errorMessage(result.Error), Code: "assistant_error"}
	}
	if filter != nil {
		clean, calls := filter.Flush()
		if clean != "" {
			_ = emit(M{"content": clean})
		}
		for _, call := range calls {
			_ = emit(M{"tool_calls": []any{call}})
		}
	}
	return onChunk(M{"id": completionID, "object": "chat.completion.chunk", "created": nowUnix(),
		"model": modelID, "choices": []any{M{"index": 0, "delta": M{}, "finish_reason": "stop"}},
		"usage": M{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}})
}

// ToolStreamFilter 跨增量识别 <tool_call> 块。
type ToolStreamFilter struct {
	registry []M
	buf      string
}

func NewToolStreamFilter(r []M) *ToolStreamFilter { return &ToolStreamFilter{registry: r} }

func (f *ToolStreamFilter) Push(delta string) (string, []M) {
	if len(f.registry) == 0 {
		return delta, nil
	}
	f.buf += delta
	safe := f.buf
	openAt := strings.LastIndex(safe, "<tool_call>")
	flush, keep := safe, ""
	if openAt != -1 && !strings.Contains(safe[openAt:], "</tool_call>") {
		flush, keep = safe[:openAt], safe[openAt:]
	}
	clean, calls := ParseToolCalls(flush, f.registry)
	f.buf = keep
	if len(calls) > 0 {
		clean = strings.TrimLeft(clean, " \t\n\r")
	}
	return clean, calls
}

func (f *ToolStreamFilter) Flush() (string, []M) {
	if len(f.registry) == 0 {
		return "", nil
	}
	clean, calls := ParseToolCalls(f.buf, f.registry)
	f.buf = ""
	return clean, calls
}
