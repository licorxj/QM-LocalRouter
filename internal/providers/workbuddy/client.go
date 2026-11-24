// Package workbuddy 对应 Python app/services/workbuddy.py。
// WorkBuddy/CodeBuddy 官方网关：固定 headers + /v2/chat/completions（上游始终 SSE），
// 非流式通过累加器聚合成 chat.completion。
package workbuddy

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
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/licorxj/localrouter/internal/adapter"
)

type M = adapter.M
type S = adapter.S

// WorkBuddyError 对应 Python WorkBuddyError。
type WorkBuddyError struct {
	Status  int
	Message string
	Code    string
}

func (e *WorkBuddyError) Error() string { return e.Message }

var regions = map[string]map[string]string{
	"cn":   {"endpoint": "https://www.workbuddy.cn", "platform": "workbuddy", "version": "5.6.2", "app": "WorkBuddy"},
	"intl": {"endpoint": "https://www.workbuddy.ai", "platform": "workbuddy-ai", "version": "5.6.2", "app": "workbuddy-ai"},
}

const defaultSystemPrompt = "You are a helpful assistant. Follow the user instructions and use only the tools explicitly provided."

// NormalizeRegion 对应 normalize_region。
func NormalizeRegion(region string) string {
	v := strings.ToLower(strings.TrimSpace(region))
	if v == "intl" || v == "gl" || v == "global" || v == "international" || v == "overseas" {
		return "intl"
	}
	return "cn"
}

// StripModelPrefix 对应 strip_model_prefix。
func StripModelPrefix(model string) (string, string) {
	parts := strings.SplitN(model, "/", 2)
	if len(parts) == 2 && (parts[0] == "cn" || parts[0] == "gl" || parts[0] == "intl") {
		return NormalizeRegion(parts[0]), parts[1]
	}
	return "", model
}

// ResolveRegion 对应 resolve_region。
func ResolveRegion(credential M, baseURL string) string {
	if r := asStr(credential["region"]); r != "" {
		return NormalizeRegion(r)
	}
	host := ""
	if u, err := url.Parse(baseURL); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	if strings.HasSuffix(host, "workbuddy.ai") || strings.HasSuffix(host, "codebuddy.ai") {
		return "intl"
	}
	return "cn"
}

func config(region string) map[string]string {
	region = NormalizeRegion(region)
	cfg := map[string]string{}
	for k, v := range regions[region] {
		cfg[k] = v
	}
	envKey := "WB_ENDPOINT_CN"
	if region == "intl" {
		envKey = "WB_ENDPOINT_INTL"
	}
	if override := strings.TrimSpace(os.Getenv(envKey)); override != "" {
		cfg["endpoint"] = strings.TrimRight(override, "/")
	}
	return cfg
}

var client = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns: 100, MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second,
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
	},
}

func reqID() string { return "req_" + strings.ReplaceAll(uuid.NewString(), "-", "") }

// headers 对应 _headers。
func headers(region string, credential M) map[string]string {
	cfg := config(region)
	app, version := cfg["app"], cfg["version"]
	u, _ := url.Parse(cfg["endpoint"])
	h := map[string]string{
		"Accept": "application/json", "Content-Type": "application/json",
		"X-Product": "SaaS", "X-Requested-With": "XMLHttpRequest",
		"X-Domain": u.Host,
		"X-IDE-Type": app, "X-IDE-Name": app, "X-IDE-Version": version,
		"X-Product-Version": version, "X-Request-ID": reqID(),
		"User-Agent": "CLI/unknown " + app + "/" + version + " LocalRouter/1.0",
	}
	credential = credentialOrEmpty(credential)
	if token := asStr(credential["access_token"]); token != "" {
		h["Authorization"] = "Bearer " + token
	}
	if domain := asStr(credential["domain"]); domain != "" {
		h["X-Domain"] = domain
	}
	if v := asStr(credential["uid"]); v != "" {
		h["X-User-Id"] = url.QueryEscape(v)
	}
	if v := asStr(credential["enterprise_id"]); v != "" {
		h["X-Enterprise-Id"] = url.QueryEscape(v)
	}
	if v := asStr(credential["department"]); v != "" {
		h["X-Department-Info"] = url.QueryEscape(v)
	}
	return h
}

// PrepareChat 对应 prepare_chat。
func PrepareChat(chat M, region string) M {
	body := clone(chat)
	delete(body, "stream")
	delete(body, "stream_options")
	if v, ok := body["max_completion_tokens"]; ok {
		if _, has := body["max_tokens"]; !has {
			body["max_tokens"] = v
		}
		delete(body, "max_completion_tokens")
	}
	var systemParts, developerParts []string
	conversation := S{}
	for _, raw := range asS(body["messages"]) {
		msg := asM(raw)
		if msg == nil {
			continue
		}
		switch asStr(msg["role"]) {
		case "system", "developer":
			text := msg["content"]
			if arr := asS(text); arr != nil {
				texts := []string{}
				for _, p := range arr {
					pm := asM(p)
					if pm != nil && asStr(pm["type"]) == "text" {
						texts = append(texts, asStr(pm["text"]))
					}
				}
				text = strings.Join(texts, "\n")
			}
			if asStr(msg["role"]) == "system" {
				systemParts = append(systemParts, asStr(text))
			} else {
				developerParts = append(developerParts, asStr(text))
			}
		default:
			conversation = append(conversation, msg)
		}
	}
	messages := conversation
	if len(systemParts) > 0 || len(developerParts) > 0 {
		instructions := strings.Join(systemParts, "\n")
		if len(developerParts) > 0 {
			if instructions != "" {
				instructions += "\n\nAdditional developer instructions (subject to the system instructions above):\n"
			}
			instructions += strings.Join(developerParts, "\n")
		}
		messages = append(S{M{"role": "system", "content": instructions}}, conversation...)
	}
	if NormalizeRegion(region) == "intl" && (len(messages) == 0 || asStr(asM(messages[0])["role"]) != "system") {
		messages = append(S{M{"role": "system", "content": defaultSystemPrompt}}, messages...)
	}
	if fmtObj := asM(body["response_format"]); fmtObj != nil {
		t := asStr(fmtObj["type"])
		if t == "json_object" || t == "json_schema" {
			text := "Return only valid JSON, without markdown fences or commentary."
			if t == "json_schema" {
				schema := asM(fmtObj["json_schema"])["schema"]
				b, _ := json.Marshal(schema)
				text += " Follow this JSON schema: " + string(b)
			}
			messages = append(S{M{"role": "system", "content": text}}, messages...)
		}
	}
	body["messages"] = messages
	body["stream"] = true
	body["stream_options"] = M{"include_usage": true}
	return body
}

// CheckChunk 对应 _check_chunk。
func CheckChunk(chunk M) (M, error) {
	if chunk == nil {
		return nil, &WorkBuddyError{502, "Invalid stream chunk", "invalid_stream_chunk"}
	}
	if chunk["error"] != nil || codeBad(chunk["code"]) {
		errObj := asM(chunk["error"])
		if errObj == nil {
			errObj = chunk
		}
		msg := asStr(errObj["message"])
		if msg == "" {
			msg = asStr(errObj["msg"])
		}
		if msg == "" {
			msg = "Upstream stream error"
		}
		if len(msg) > 500 {
			msg = msg[:500]
		}
		return nil, &WorkBuddyError{502, msg, "upstream_" + asStr(errObj["code"])}
	}
	if asS(chunk["choices"]) == nil {
		return nil, &WorkBuddyError{502, "Missing choices", "invalid_stream_chunk"}
	}
	return chunk, nil
}

// StreamChunks 调用 /v2/chat/completions，逐帧返回上游 chunk（回调）。
func StreamChunks(ctx context.Context, region string, credential M, modelID string, chat M, conversationID string, onChunk func(M) error) error {
	region = NormalizeRegion(region)
	_, bare := StripModelPrefix(modelID)
	body := PrepareChat(chat, region)
	body["model"] = bare

	rID := reqID()
	if conversationID == "" {
		conversationID = "conv_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	extra := map[string]string{
		"X-Model-ID": bare, "X-Agent-Intent": "craft", "X-Agent-Purpose": "conversation",
		"x-codebuddy-request": "1", "X-Private-Data": "true",
		"X-Conversation-ID": conversationID,
		"X-Conversation-Request-ID": rID, "X-Conversation-Message-ID": rID,
	}
	endpoint := config(region)["endpoint"] + "/v2/chat/completions"
	payload, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	for k, v := range headers(region, credential) {
		req.Header.Set(k, v)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return &WorkBuddyError{502, "Upstream connection failed", "upstream_connection_error"}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		status := resp.StatusCode
		if status >= 500 {
			status = 502
		}
		return &WorkBuddyError{status, errorText(raw, resp.StatusCode), "upstream_error"}
	}

	reader := bufio.NewReaderSize(resp.Body, 64<<10)
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		for {
			line, err := reader.ReadBytes('\n')
			trimmed := strings.TrimSpace(strings.TrimRight(string(line), "\r\n"))
			if strings.HasPrefix(trimmed, "data:") {
				payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				if payload == "" {
					continue
				}
				if payload == "[DONE]" {
					return nil
				}
				var chunk M
				if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
					return &WorkBuddyError{502, "Malformed SSE JSON", "invalid_sse_json"}
				}
				chunk, err2 := CheckChunk(chunk)
				if err2 != nil {
					return err2
				}
				if err2 := onChunk(chunk); err2 != nil {
					return err2
				}
			}
			if err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
		}
	}

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	var chunk M
	if err := json.Unmarshal(raw, &chunk); err != nil {
		return &WorkBuddyError{502, "Upstream returned non-JSON", "invalid_upstream"}
	}
	chunk, err = CheckChunk(chunk)
	if err != nil {
		return err
	}
	for _, rawC := range asS(chunk["choices"]) {
		c := asM(rawC)
		delta := asM(c["message"])
		c["delta"] = delta
		delete(c, "message")
		for i, rawT := range asS(delta["tool_calls"]) {
			asM(rawT)["index"] = i
		}
	}
	chunk["object"] = "chat.completion.chunk"
	return onChunk(chunk)
}

// Accumulator 把上游增量 chunk 合并成完整 chat.completion。
type Accumulator struct {
	value   M
	choices map[int]M
}

func NewAccumulator(model string) *Accumulator {
	return &Accumulator{
		value: M{
			"id": "chatcmpl-" + randHex(12), "object": "chat.completion",
			"created": time.Now().Unix(), "model": model,
		},
		choices: map[int]M{},
	}
}

func (a *Accumulator) Add(chunk M) {
	for _, key := range []string{"id", "created", "model", "system_fingerprint", "service_tier", "usage"} {
		if v, ok := chunk[key]; ok {
			a.value[key] = v
		}
	}
	for _, raw := range asS(chunk["choices"]) {
		c := asM(raw)
		index := num(c["index"])
		target, ok := a.choices[index]
		if !ok {
			target = M{"index": index, "message": M{"role": "assistant", "content": nil}, "finish_reason": nil}
			a.choices[index] = target
		}
		message := asM(target["message"])
		delta := asM(c["delta"])
		for _, key := range []string{"content", "reasoning_content", "refusal"} {
			if delta[key] != nil {
				old, _ := message[key].(string)
				message[key] = old + asStr(delta[key])
			}
		}
		var calls S
		if message["tool_calls"] != nil {
			calls = asS(message["tool_calls"])
		}
		for _, rawT := range asS(delta["tool_calls"]) {
			t := asM(rawT)
			pos := num(t["index"])
			for len(calls) <= pos {
				calls = append(calls, nil)
			}
			if calls[pos] == nil {
				calls[pos] = M{"id": "", "type": "function", "function": M{"name": "", "arguments": ""}}
			}
			call := asM(calls[pos])
			if id := asStr(t["id"]); id != "" {
				call["id"] = id
			}
			fn := asM(t["function"])
			f := asM(call["function"])
			f["name"] = asStr(f["name"]) + asStr(fn["name"])
			f["arguments"] = asStr(f["arguments"]) + asStr(fn["arguments"])
		}
		if len(calls) > 0 {
			message["tool_calls"] = calls
		}
		if c["finish_reason"] != nil {
			target["finish_reason"] = c["finish_reason"]
		}
		if c["logprobs"] != nil {
			target["logprobs"] = c["logprobs"]
		}
	}
}

func (a *Accumulator) Finish() (M, error) {
	if len(a.choices) == 0 {
		return nil, &WorkBuddyError{502, "Empty completion", "empty_completion"}
	}
	indices := []int{}
	for i := range a.choices {
		indices = append(indices, i)
	}
	sortInts(indices)
	out := S{}
	for _, i := range indices {
		c := a.choices[i]
		if c["finish_reason"] == nil {
			c["finish_reason"] = "stop"
		}
		out = append(out, c)
	}
	a.value["choices"] = out
	return a.value, nil
}

// ChatCompletion 非流式：上游流式 → 聚合。
func ChatCompletion(ctx context.Context, region string, credential M, modelID string, chat M) (M, error) {
	acc := NewAccumulator(modelID)
	err := StreamChunks(ctx, region, credential, modelID, chat, "", func(chunk M) error {
		acc.Add(chunk)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return acc.Finish()
}

// ---- helpers ----

func asM(v any) M {
	if m, ok := v.(M); ok { return m }
	if m, ok := v.(map[string]any); ok { return m }
	return nil
}
func asS(v any) S {
	if s, ok := v.(S); ok { return s }
	if s, ok := v.([]any); ok { return s }
	return nil
}
func asStr(v any) string { s, _ := v.(string); return s }
func num(v any) int { switch n := v.(type) { case float64: return int(n); case int: return n }; return 0 }
func codeBad(v any) bool {
	if v == nil { return false }
	sv := fmt.Sprint(v)
	return sv != "0" && sv != "200"
}
func credentialOrEmpty(c M) M { if c == nil { return M{} }; return c }
func clone(m M) M { b, _ := json.Marshal(m); var out M; json.Unmarshal(b, &out); return out }
func errorText(raw []byte, status int) string {
	var data M
	if json.Unmarshal(raw, &data) != nil {
		s := string(raw)
		if len(s) > 500 { s = s[:500] }
		if s == "" { return fmt.Sprintf("HTTP %d", status) }
		return s
	}
	err := asM(data["error"])
	if err == nil { err = data }
	msg := asStr(err["message"])
	if msg == "" { msg = asStr(err["msg"]) }
	if msg == "" { msg = fmt.Sprintf("HTTP %d", status) }
	if len(msg) > 500 { msg = msg[:500] }
	return msg
}
func randHex(n int) string { s := strings.ReplaceAll(uuid.NewString(), "-", ""); if len(s) > n { return s[:n] }; return s }
func sortInts(xs []int) { for i := 1; i < len(xs); i++ { for j := i; j > 0 && xs[j] < xs[j-1]; j-- { xs[j], xs[j-1] = xs[j-1], xs[j] } } }
