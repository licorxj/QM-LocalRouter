// Package forward 对应 Python 端 app/services/forwarder.py。
//
// 核心转发链路：按 provider.protocol 分派（openai/custom/claude/gemini），
// 集成 protocol_adapter 做协议转换，支持非流式 JSON 与 SSE 流式。
// 逆向 provider（zcode/qoder/workbuddy/opencode/cline）在阶段 3 接入。
package forward

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/adapter"
	"github.com/licorxj/localrouter/internal/balancer"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/keyhealth"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/monitorbus"
	"github.com/licorxj/localrouter/internal/pluginhost"
	"github.com/licorxj/localrouter/internal/providers/cline"
	"github.com/licorxj/localrouter/internal/providers/opencode"
	"github.com/licorxj/localrouter/internal/providers/qoder"
	"github.com/licorxj/localrouter/internal/providers/workbuddy"
	"github.com/licorxj/localrouter/internal/providers/zcode"
	"github.com/licorxj/localrouter/internal/settings"
)

// 进程级共享连接池（对应 Python ssl_relax 的 get_client 复用）。
var upstream = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout: 15 * time.Second, KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns: 100, MaxIdleConnsPerHost: 16,
		IdleConnTimeout:   90 * time.Second,
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
	},
}

// UpstreamResult 是转发结果（非流式）。
type UpstreamResult struct {
	StatusCode int
	Body       []byte
	// 已归一为 OpenAI chat.completion 的响应（非流式成功时填充）
	Completion adapter.M
}

// buildRequest 构造上游 HTTP 请求（含协议转换与认证）。
// 返回 (请求, 协议, error)。
func buildRequest(ctx context.Context, provider *models.Provider, model *models.ModelRow, plainKey string, body adapter.M, isStream bool, strategyTimeout int) (*http.Request, error) {
	base := strings.TrimRight(provider.BaseURL, "/")
	protocol := provider.Protocol
	var targetURL string
	var headers = map[string]string{"content-type": "application/json"}
	var upstreamBody adapter.M

	switch protocol {
	case "openai", "custom":
		targetURL = base + "/chat/completions"
		upstreamBody = cloneM(body)
		upstreamBody["model"] = model.ModelID
		if isStream {
			upstreamBody["stream"] = true
		}
		if provider.AuthType != "none" && plainKey != "" {
			headers["authorization"] = "Bearer " + plainKey
		}

	case "claude":
		targetURL = base + "/messages"
		converted, extra := adapter.OpenaiToClaude(body)
		upstreamBody = converted
		upstreamBody["model"] = model.ModelID
		for k, v := range extra {
			if s, ok := v.(string); ok {
				headers[k] = s
			}
		}
		if plainKey != "" {
			headers["x-api-key"] = plainKey
		}

	case "gemini":
		action := "generateContent"
		if isStream {
			action = "streamGenerateContent"
		}
		targetURL = fmt.Sprintf("%s/models/%s:%s?key=%s", base, url.PathEscape(model.ModelID), action, url.QueryEscape(plainKey))
		converted, extra := adapter.OpenaiToGemini(body)
		upstreamBody = converted
		for k, v := range extra {
			if s, ok := v.(string); ok {
				headers[k] = s
			}
		}

	default:
		return nil, fmt.Errorf("协议 %q 需要专用 provider 适配器（阶段 3 移植）：zcode/qoder/workbuddy/opencode/cline", protocol)
	}

	payload, err := json.Marshal(upstreamBody)
	if err != nil {
		return nil, fmt.Errorf("序列化上游请求失败: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if isStream {
		req.Header.Set("Accept", "text/event-stream")
	}
	return req, nil
}

// ForwardOnce 执行一次上游转发（非流式），返回原始响应 + 归一化的 OpenAI completion。
func ForwardOnce(ctx context.Context, db *gorm.DB, provider *models.Provider, model *models.ModelRow, key *models.ApiKey, plainKey string, body adapter.M, strategyTimeout int) (*UpstreamResult, error) {
	if app, accountID, ok := pluginAccountRef(key); ok {
		timeout := time.Duration(strategyTimeout) * time.Second
		if timeout <= 0 {
			timeout = 180 * time.Second
		}
		status, _, raw, err := pluginhost.Proxy(app, accountID, model.ModelID, body, false, timeout)
		if err != nil {
			return nil, err
		}
		result := &UpstreamResult{StatusCode: status, Body: raw}
		if status >= 200 && status < 400 {
			var completion adapter.M
			if json.Unmarshal(raw, &completion) == nil {
				completion["model"] = model.ModelID
				result.Completion = completion
			}
		}
		return result, nil
	}
	if isWorkBuddy(provider, key) {
		cred := wbCredential(key, plainKey)
		region := workbuddy.ResolveRegion(cred, provider.BaseURL)
		result, err := workbuddy.ChatCompletion(ctx, region, cred, model.ModelID, body)
		if err != nil {
			return nil, err
		}
		result["model"] = model.ModelID
		b, _ := json.Marshal(result)
		return &UpstreamResult{StatusCode: 200, Body: b, Completion: result}, nil
	}
	if isQoder(provider, key) {
		cred := qoderCredential(key, plainKey)
		platform := qoderPlatform(provider, key)
		status, ctype, content, err := qoder.CallModel(ctx, cred, platform, model.ModelID, body, time.Duration(strategyTimeout)*time.Second)
		if err != nil {
			return nil, err
		}
		// Qoder 非流式返回 OpenAI JSON（信封已解包）。
		_ = ctype
		var completion adapter.M
		if json.Unmarshal(content, &completion) == nil {
			completion["model"] = model.ModelID
		}
		return &UpstreamResult{StatusCode: status, Body: content, Completion: completion}, nil
	}
	if isZCode(provider, key) {
		timeout := strategyTimeout
		if timeout <= 0 {
			timeout = 600
		}
		temperature, effort := zcodeParams(body)
		result, err := zcode.ChatCompletion(ctx, plainKey, model.ModelID, body, temperature, effort, time.Duration(timeout)*time.Second)
		if err != nil {
			if ze, ok := err.(*zcode.ZcodeError); ok {
				return zcodeErrorResult(ze), nil
			}
			return nil, err
		}
		result["model"] = model.ModelID
		b, _ := json.Marshal(result)
		return &UpstreamResult{StatusCode: 200, Body: b, Completion: result}, nil
	}
	if isOpenCode(key) {
		result, err := callOpenCode(ctx, provider, plainKey, model.ModelID, body, false)
		if err != nil {
			if oe, ok := err.(*opencode.OpenCodeError); ok {
				return openCodeErrorResult(oe), nil
			}
			return nil, err
		}
		result["model"] = model.ModelID
		b, _ := json.Marshal(result)
		return &UpstreamResult{StatusCode: 200, Body: b, Completion: result}, nil
	}
	if isCline(provider, key) {
		result, err := callCline(ctx, provider, plainKey, model.ModelID, body)
		if err != nil {
			if ce, ok := err.(*cline.ClineError); ok {
				return clineErrorResult(ce), nil
			}
			return nil, err
		}
		result["model"] = model.ModelID
		b, _ := json.Marshal(result)
		return &UpstreamResult{StatusCode: 200, Body: b, Completion: result}, nil
	}
	req, err := buildRequest(ctx, provider, model, plainKey, body, false, strategyTimeout)
	if err != nil {
		return nil, err
	}
	timeout := strategyTimeout
	if timeout <= 0 {
		timeout = 120
	}
	ctx2, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	req = req.WithContext(ctx2)

	resp, err := upstream.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	result := &UpstreamResult{StatusCode: resp.StatusCode, Body: respBody}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var data adapter.M
		if err := json.Unmarshal(respBody, &data); err == nil {
			result.Completion = normalizeCompletion(data, provider.Protocol, model.ModelID)
		}
	}
	return result, nil
}

// ForwardStream 执行一次上游转发（流式），把上游帧转成 OpenAI SSE 后写入 dst。
// 返回 usage (prompt, completion) 与 error。
func ForwardStream(ctx context.Context, dst io.Writer, provider *models.Provider, model *models.ModelRow, key *models.ApiKey, plainKey string, body adapter.M, strategyTimeout int) (int, int, error) {
	if app, accountID, ok := pluginAccountRef(key); ok {
		return pluginProxyStream(dst, app, accountID, model.ModelID, body, strategyTimeout)
	}
	if isWorkBuddy(provider, key) {
		cred := wbCredential(key, plainKey)
		region := workbuddy.ResolveRegion(cred, provider.BaseURL)
		prompt, completion := 0, 0
		completionID := "chatcmpl-" + randHex(12)
		err := workbuddy.StreamChunks(ctx, region, cred, model.ModelID, body, "", func(chunk adapter.M) error {
			if u := asM(chunk["usage"]); u != nil {
				if v := num(u["prompt_tokens"]); v > 0 {
					prompt = v
				}
				if v := num(u["completion_tokens"]); v > 0 {
					completion = v
				}
			}
			b, _ := json.Marshal(chunk)
			writeSSE(dst, nil, string(b))
			return nil
		})
		if err == nil {
			writeSSE(dst, nil, "[DONE]")
		}
		_ = completionID
		return prompt, completion, err
	}
	if isQoder(provider, key) {
		cred := qoderCredential(key, plainKey)
		platform := qoderPlatform(provider, key)
		_, _, content, err := qoder.CallModel(ctx, cred, platform, model.ModelID, body, time.Duration(strategyTimeout)*time.Second)
		if err != nil {
			return 0, 0, err
		}
		flusher, _ := dst.(http.Flusher)
		prompt, completion := 0, 0
		for _, line := range strings.Split(string(content), "\n") {
			raw := strings.TrimSpace(line)
			if raw == "" {
				continue
			}
			payload := raw
			if strings.HasPrefix(raw, "data:") {
				payload = strings.TrimSpace(strings.TrimPrefix(raw, "data:"))
			}
			if payload == "[DONE]" {
				writeSSE(dst, flusher, "[DONE]")
				continue
			}
			var obj adapter.M
			if json.Unmarshal([]byte(payload), &obj) != nil {
				continue
			}
			if u := asM(obj["usage"]); u != nil {
				if v := num(u["prompt_tokens"]); v > 0 {
					prompt = v
				}
				if v := num(u["completion_tokens"]); v > 0 {
					completion = v
				}
			}
			b, _ := json.Marshal(obj)
			writeSSE(dst, flusher, string(b))
		}
		writeSSE(dst, flusher, "[DONE]")
		return prompt, completion, nil
	}
	if isZCode(provider, key) {
		timeout := strategyTimeout
		if timeout < 600 {
			timeout = 600
		}
		temperature, effort := zcodeParams(body)
		flusher, _ := dst.(http.Flusher)
		prompt, completion := 0, 0
		err := zcode.StreamChunks(ctx, plainKey, model.ModelID, body, temperature, effort,
			time.Duration(timeout)*time.Second, func(chunk adapter.M) error {
				chunk["model"] = model.ModelID
				if u := asM(chunk["usage"]); u != nil {
					if v := num(u["prompt_tokens"]); v > 0 {
						prompt = v
					}
					if v := num(u["completion_tokens"]); v > 0 {
						completion = v
					}
				}
				b, _ := json.Marshal(chunk)
				writeSSE(dst, flusher, string(b))
				return nil
			})
		if err != nil {
			if ze, ok := err.(*zcode.ZcodeError); ok {
				writeSSE(dst, flusher, string(zcodeErrorBytes(ze)))
			}
			return prompt, completion, err
		}
		writeSSE(dst, flusher, "[DONE]")
		return prompt, completion, nil
	}
	if isOpenCode(key) {
		flusher, _ := dst.(http.Flusher)
		prompt, completion := 0, 0
		err := callOpenCodeStream(ctx, provider, plainKey, model.ModelID, body, func(chunk adapter.M) error {
			chunk["model"] = model.ModelID
			if u := asM(chunk["usage"]); u != nil {
				if v := num(u["prompt_tokens"]); v > 0 {
					prompt = v
				}
				if v := num(u["completion_tokens"]); v > 0 {
					completion = v
				}
			}
			b, _ := json.Marshal(chunk)
			writeSSE(dst, flusher, string(b))
			return nil
		})
		if err != nil {
			if oe, ok := err.(*opencode.OpenCodeError); ok {
				b, _ := json.Marshal(adapter.M{"error": adapter.M{"message": oe.Message, "type": oe.Code, "code": oe.Code}})
				writeSSE(dst, flusher, string(b))
			}
			return prompt, completion, err
		}
		writeSSE(dst, flusher, "[DONE]")
		return prompt, completion, nil
	}
	if isCline(provider, key) {
		flusher, _ := dst.(http.Flusher)
		prompt, completion := 0, 0
		err := callClineStream(ctx, provider, plainKey, model.ModelID, body, func(chunk adapter.M) error {
			chunk["model"] = model.ModelID
			if u := asM(chunk["usage"]); u != nil {
				if v := num(u["prompt_tokens"]); v > 0 {
					prompt = v
				}
				if v := num(u["completion_tokens"]); v > 0 {
					completion = v
				}
			}
			b, _ := json.Marshal(chunk)
			writeSSE(dst, flusher, string(b))
			return nil
		})
		if err != nil {
			if ce, ok := err.(*cline.ClineError); ok {
				b, _ := clineErrorBytesJSON(ce)
				writeSSE(dst, flusher, string(b))
			}
			return prompt, completion, err
		}
		writeSSE(dst, flusher, "[DONE]")
		return prompt, completion, nil
	}
	req, err := buildRequest(ctx, provider, model, plainKey, body, true, strategyTimeout)
	if err != nil {
		return 0, 0, err
	}
	// 流式不设短超时（长流可达数分钟）
	resp, err := upstream.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return 0, 0, fmt.Errorf("上游 HTTP %d: %s", resp.StatusCode, truncate(string(errBody), 500))
	}

	flusher, _ := dst.(http.Flusher)
	state := adapter.M{}
	completionID := "chatcmpl-" + randHex(12)
	promptTokens, completionTokens := 0, 0

	reader := bufio.NewReaderSize(resp.Body, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		raw := strings.TrimRight(string(line), "\r\n")
		if raw != "" {
			payload := raw
			if strings.HasPrefix(raw, "data:") {
				payload = strings.TrimSpace(strings.TrimPrefix(raw, "data:"))
			}
			if strings.HasPrefix(payload, "event:") || payload == "" {
				// 跳过 SSE 事件名行
			} else if payload == "[DONE]" {
				writeSSE(dst, flusher, "[DONE]")
			} else {
				var obj adapter.M
				if json.Unmarshal([]byte(payload), &obj) == nil {
					// 提取 usage
					if u := asM(obj["usage"]); u != nil {
						if p := num(u["prompt_tokens"]); p > 0 {
							promptTokens = p
						}
						if c := num(u["completion_tokens"]); c > 0 {
							completionTokens = c
						}
					}
					// 按上游协议转换为 OpenAI chunk
					out := convertStreamChunk(obj, provider.Protocol, model.ModelID, completionID, state)
					if out != nil {
						if s, ok := out.(string); ok && s != "" {
							io.WriteString(dst, s) // 已是完整 SSE 事件（claude/gemini 转换）
							if flusher != nil {
								flusher.Flush()
							}
						} else if m, ok := out.(adapter.M); ok {
							b, _ := json.Marshal(m)
							writeSSE(dst, flusher, string(b))
						}
					}
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				writeSSE(dst, flusher, "[DONE]")
				return promptTokens, completionTokens, nil
			}
			return promptTokens, completionTokens, err
		}
	}
}

// convertStreamChunk 把上游协议的一个 chunk 转成 OpenAI chunk（或完整 SSE 事件字符串）。
func convertStreamChunk(obj adapter.M, protocol, model, completionID string, state adapter.M) any {
	switch protocol {
	case "claude":
		// Claude 流式事件 → OpenAI chunk
		return adapter.ClaudeStreamChunkToOpenai(obj, model, completionID)
	case "gemini":
		return adapter.GeminiStreamChunkToOpenai(obj, model, completionID)
	default:
		return obj // openai 原生，原样
	}
}

// normalizeCompletion 把上游响应归一为 OpenAI chat.completion。
func normalizeCompletion(data adapter.M, protocol, modelID string) adapter.M {
	switch protocol {
	case "claude":
		return adapter.ClaudeResponseToOpenai(data, modelID)
	case "gemini":
		return adapter.GeminiResponseToOpenai(data, modelID)
	default:
		// Kilo/Kilo 兼容上游常把思考内容放在 reasoning；对齐 OpenAI 常用的
		// reasoning_content 字段，避免下游客户端把它当成空回复。
		normalizeReasoning(data)
		return data
	}
}

func normalizeReasoning(data adapter.M) {
	choices, _ := data["choices"].([]any)
	for _, raw := range choices {
		choice, ok := raw.(adapter.M)
		if !ok {
			continue
		}
		message, ok := choice["message"].(adapter.M)
		if !ok {
			continue
		}
		if _, exists := message["reasoning_content"]; !exists {
			if v, ok := message["reasoning"]; ok {
				message["reasoning_content"] = v
			}
		}
	}
}

// completionHasContent 判断上游是否给出了正文或工具调用；只有思考内容视为空回复。
func completionHasCompletionContent(data adapter.M) bool {
	choices, _ := data["choices"].([]any)
	for _, raw := range choices {
		choice, ok := raw.(adapter.M)
		if !ok {
			continue
		}
		message, ok := choice["message"].(adapter.M)
		if !ok {
			continue
		}
		if s, ok := message["content"].(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
		if arr, ok := message["content"].([]any); ok && len(arr) > 0 {
			return true
		}
		if tools, ok := message["tool_calls"].([]any); ok && len(tools) > 0 {
			return true
		}
	}
	return false
}

// ProcessResponse 把 OpenAI completion 转成客户端要求的输出协议。
func ProcessResponse(completion adapter.M, outputProtocol, modelID string) adapter.M {
	switch outputProtocol {
	case "responses":
		return adapter.ChatCompletionToResponse(completion, modelID, "")
	case "claude":
		return adapter.OpenaiToClaudeResponse(completion)
	case "gemini":
		return adapter.OpenaiToGeminiResponse(completion)
	default:
		return completion
	}
}

// ChatCompletions 是 /v1/chat/completions 的入口（对外兼容旧接口）。
func ChatCompletions(c *gin.Context, db *gorm.DB) {
	HandleCompletion(c, db, "openai")
}

// HandleCompletion 统一处理所有 chat 类端点。
// outputFormat: openai/responses/claude/gemini（客户端要求的输出格式）。
func HandleCompletion(c *gin.Context, db *gorm.DB, outputFormat string) {
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		apiError(c, http.StatusBadRequest, "读取请求体失败: "+err.Error())
		return
	}
	var body adapter.M
	if err := json.Unmarshal(raw, &body); err != nil {
		apiError(c, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	modelName := asStr(body["model"])
	if modelName == "" {
		apiError(c, http.StatusBadRequest, "缺少 model 字段")
		return
	}
	provider, model, err := resolveModel(db, modelName)
	if err != nil {
		apiError(c, http.StatusNotFound, err.Error())
		return
	}
	isStream := asBool(body["stream"])
	outProto := outputFormat
	if outProto == "openai" {
		outProto = settings.GetString(settings.Get(), "output_protocol", "openai")
	}

	if isStream {
		key, plain, err := pickKey(db, provider)
		if err != nil {
			apiError(c, http.StatusServiceUnavailable, err.Error())
			return
		}
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		c.Header("Cache-Control", "no-cache")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)
		prompt, completion, err := ForwardStream(c.Request.Context(), c.Writer, provider, model, key, plain, body, 0)
		writeLog(db, provider.ID, key.ID, model.ModelID, string(raw), true, http.StatusOK, errString(err), prompt, completion)
		if err == nil {
			keyhealth.RecordSuccess(key, db)
		} else {
			keyhealth.RecordFailure(key, db, keyhealth.ClassifyError(err), truncate(err.Error(), 500), 0)
		}
		return
	}

	// 策略名可命中多条规则：逐条回退，避免首条规则凭据失效就整次请求失败。
	candidates := strategyCandidates(db, modelName)
	if len(candidates) == 0 {
		candidates = []routeCandidate{{Provider: provider, Model: model}}
	}
	var (
		result    *UpstreamResult
		usedKey   *models.ApiKey
		usedModel *models.ModelRow
		lastErr   error
	)
	for _, cand := range candidates {
		key, plain, err := pickKey(db, cand.Provider)
		if err != nil {
			lastErr = err
			continue
		}
		res, err := ForwardOnce(c.Request.Context(), db, cand.Provider, cand.Model, key, plain, body, 0)
		usedKey, usedModel = key, cand.Model
		if err == nil && res.StatusCode < 400 &&
			(res.Completion == nil || completionHasCompletionContent(res.Completion)) {
			result, lastErr = res, nil
			keyhealth.RecordSuccess(key, db)
			break
		}
		if err != nil {
			lastErr = err
			keyhealth.RecordFailure(key, db, keyhealth.ClassifyError(err), truncate(err.Error(), 500), 0)
		} else if res.StatusCode >= 400 {
			lastErr = fmt.Errorf("HTTP %d: %s", res.StatusCode, truncate(string(res.Body), 200))
			keyhealth.RecordFailure(key, db, keyhealth.ClassifyStatusCode(res.StatusCode), truncate(string(res.Body), 500), res.StatusCode)
		} else {
			// 上游 200 但只有 reasoning、没有正文：对下游等同失败，继续回退下一条规则。
			lastErr = fmt.Errorf("empty_model_response")
			keyhealth.RecordFailure(key, db, keyhealth.ClassifyError(lastErr), "empty_model_response", res.StatusCode)
		}
	}
	if lastErr != nil || result == nil {
		msg := "所有候选上游均不可用"
		if lastErr != nil {
			msg = lastErr.Error()
		}
		writeLog(db, usedModelID(usedKey, usedModel), keyID(usedKey), modelIDOf(usedModel), string(raw), false, 502, msg, 0, 0)
		apiError(c, http.StatusBadGateway, "上游请求失败: "+msg)
		return
	}
	out := ProcessResponse(result.Completion, outProto, usedModel.ModelID)
	usage := asM(out["usage"])
	writeLog(db, usedModel.ProviderID, usedKey.ID, usedModel.ModelID, string(raw), false,
		http.StatusOK, "", num(usage["prompt_tokens"]), num(usage["completion_tokens"]))
	respBody, _ := json.Marshal(out)
	c.Data(http.StatusOK, "application/json", respBody)
}

func usedModelID(key *models.ApiKey, m *models.ModelRow) int {
	if m != nil {
		return m.ProviderID
	}
	if key != nil {
		return key.ProviderID
	}
	return 0
}

func keyID(key *models.ApiKey) int {
	if key == nil {
		return 0
	}
	return key.ID
}

func modelIDOf(m *models.ModelRow) string {
	if m == nil {
		return ""
	}
	return m.ModelID
}

// resolveModel 解析模型名：models 表 → "平台/模型" 直连 → 策略 → 默认平台。
func resolveModel(db *gorm.DB, name string) (*models.Provider, *models.ModelRow, error) {
	var m models.ModelRow
	if err := db.Where("model_id = ? AND is_active = 1", name).Order("id ASC").First(&m).Error; err == nil {
		var p models.Provider
		if err := db.First(&p, m.ProviderID).Error; err == nil {
			return &p, &m, nil
		}
	}
	if strings.Contains(name, "/") {
		parts := strings.SplitN(name, "/", 2)
		var p models.Provider
		if err := db.Where("name = ? OR id = ?", parts[0], parts[0]).First(&p).Error; err == nil {
			return &p, &models.ModelRow{ModelID: parts[1], ProviderID: p.ID}, nil
		}
	}
	var st models.Strategy
	if err := db.Where("name = ? AND is_active = 1", name).First(&st).Error; err == nil {
		if rule := balancer.SelectRule(db, &st, nil); rule != nil {
			var p models.Provider
			var m2 models.ModelRow
			if db.First(&p, rule.ProviderID).Error == nil && db.First(&m2, rule.ModelID).Error == nil {
				return &p, &m2, nil
			}
		}
	}
	cfg := settings.Get()
	if pid := settings.GetInt(cfg, "default_provider_id", 0); pid > 0 {
		var p models.Provider
		if err := db.First(&p, pid).Error; err == nil {
			return &p, &models.ModelRow{ModelID: name, ProviderID: p.ID}, nil
		}
	}
	return nil, nil, fmt.Errorf("模型 %q 不存在，且未配置默认平台", name)
}

// routeCandidate 是一条策略规则解析出的 (平台, 模型) 组合。
type routeCandidate struct {
	Provider *models.Provider
	Model    *models.ModelRow
}

// strategyCandidates 返回策略的全部启用规则（按规则 id 顺序），供失败回退。
func strategyCandidates(db *gorm.DB, name string) []routeCandidate {
	var st models.Strategy
	if db.Where("name = ? AND is_active = 1", name).First(&st).Error != nil {
		return nil
	}
	var rules []models.StrategyRule
	if db.Where("strategy_id = ? AND is_active = 1", st.ID).Order("id ASC").Find(&rules).Error != nil {
		return nil
	}
	out := make([]routeCandidate, 0, len(rules))
	for _, rule := range rules {
		var p models.Provider
		var m models.ModelRow
		if db.First(&p, rule.ProviderID).Error != nil || db.First(&m, rule.ModelID).Error != nil {
			continue
		}
		out = append(out, routeCandidate{Provider: &p, Model: &m})
	}
	return out
}

func pickKey(db *gorm.DB, p *models.Provider) (*models.ApiKey, string, error) {
	key, err := balancer.SelectKeyForProvider(db, p.ID, nil, p.KeyStrategy, p.KeySwitchMode, p.KeyRPMThreshold, p.KeyCountThreshold)
	if err != nil {
		return nil, "", err
	}
	plain, err := crypto.DecryptValue(key.KeyValue)
	if err != nil {
		return nil, "", fmt.Errorf("密钥解密失败: %w", err)
	}
	return key, plain, nil
}

func cloneM(m adapter.M) adapter.M {
	b, _ := json.Marshal(m)
	var out adapter.M
	json.Unmarshal(b, &out)
	return out
}
func asM(v any) adapter.M {
	if m, ok := v.(adapter.M); ok {
		return m
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}
func asStr(v any) string { s, _ := v.(string); return s }
func asBool(v any) bool  { b, _ := v.(bool); return b }
func num(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}
func errString(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
func randHex(n int) string {
	const chars = "0123456789abcdef"
	b := make([]byte, n)
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	for i := range b {
		b[i] = chars[r.Intn(len(chars))]
	}
	return string(b)
}

// pluginProxyStream 把插件引擎 proxy 返回的 OpenAI SSE 原样转发给下游。
func pluginProxyStream(dst io.Writer, application, accountID, modelID string, body adapter.M, strategyTimeout int) (int, int, error) {
	timeout := time.Duration(strategyTimeout) * time.Second
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	status, _, raw, err := pluginhost.Proxy(application, accountID, modelID, body, true, timeout)
	if err != nil {
		return 0, 0, err
	}
	if status >= 400 {
		writeSSE(dst, nil, strings.TrimSpace(string(raw)))
		return 0, 0, nil
	}
	prompt, completion := 0, 0
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	for _, block := range strings.Split(text, "\n\n") {
		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "" {
				continue
			}
			if payload != "[DONE]" {
				var chunk adapter.M
				if json.Unmarshal([]byte(payload), &chunk) == nil {
					if u := asM(chunk["usage"]); u != nil {
						if v := num(u["prompt_tokens"]); v > 0 {
							prompt = v
						}
						if v := num(u["completion_tokens"]); v > 0 {
							completion = v
						}
					}
				}
			}
			writeSSE(dst, nil, payload)
		}
	}
	return prompt, completion, nil
}

func writeSSE(dst io.Writer, flusher http.Flusher, data string) {
	io.WriteString(dst, "data: "+data+"\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}
func writeLog(db *gorm.DB, providerID, keyID int, model, reqBody string, isStream bool, status int, errMsg string, prompt, completion int) {
	statusPtr := &status
	entry := models.RequestLog{
		ProviderID: &providerID, ApiKeyID: &keyID, ModelUsed: model,
		RequestBody: truncate(reqBody, 64<<10), StatusCode: statusPtr,
		IsStream: isStream, PromptTokens: prompt, CompletionTokens: completion,
		TotalTokens: prompt + completion,
	}
	if errMsg != "" {
		entry.ErrorMessage = &errMsg
	}
	go func() {
		if err := db.Create(&entry).Error; err != nil {
			return
		}
		monitorbus.Publish(map[string]any{
			"id": entry.ID, "provider_id": providerID, "model": model,
			"status_code": status, "latency_ms": 0, "total_tokens": entry.TotalTokens,
			"error_message": errMsg, "created_at": entry.CreatedAt,
		})
	}()
}
func apiError(c *gin.Context, code int, detail string) {
	c.JSON(code, gin.H{"detail": detail})
}

// isWorkBuddy 判断 provider/key 是否为 WorkBuddy/CodeBuddy 原生账号。
// pluginAccountRef 识别插件账号 key：凭据保存在插件引擎内，需走 proxy 中继。
func pluginAccountRef(key *models.ApiKey) (string, string, bool) {
	if key == nil || key.OAuthProfile == "" {
		return "", "", false
	}
	alias := strings.TrimSpace(key.Alias)
	if !strings.HasPrefix(alias, "plugin:") {
		return "", "", false
	}
	accountID := strings.TrimSpace(strings.TrimPrefix(alias, "plugin:"))
	if accountID == "" {
		return "", "", false
	}
	return key.OAuthProfile, accountID, true
}

func isWorkBuddy(provider *models.Provider, key *models.ApiKey) bool {
	if key == nil {
		return false
	}
	auth := strings.ToLower(provider.AuthType)
	profile := strings.ToLower(key.OAuthProfile)
	return strings.HasPrefix(auth, "workbuddy") || strings.HasPrefix(profile, "workbuddy")
}

// wbCredential 从加密的 oauth_refresh blob + access_token 构造 WorkBuddy 凭据。
func wbCredential(key *models.ApiKey, plainKey string) adapter.M {
	cred := adapter.M{}
	if key.OAuthRefresh != "" {
		if blob, err := crypto.DecryptValue(key.OAuthRefresh); err == nil {
			var obj adapter.M
			if json.Unmarshal([]byte(blob), &obj) == nil {
				cred = obj
			}
		}
	}
	cred["access_token"] = plainKey
	return cred
}

// isQoder 判断 provider/key 是否为 Qoder / QoderCN 原生账号。
func isQoder(provider *models.Provider, key *models.ApiKey) bool {
	if key == nil {
		return false
	}
	auth := strings.ToLower(provider.AuthType)
	profile := strings.ToLower(key.OAuthProfile)
	if strings.HasPrefix(auth, "qoder") {
		return true
	}
	return profile == "qoder" || profile == "qodercn" ||
		strings.HasPrefix(auth, "qoder-g") || strings.HasPrefix(auth, "qodercn-g") ||
		strings.HasPrefix(profile, "qoder")
}

// qoderPlatform 返回网关 platform key（与 Python 一致：直接取 oauth_profile，
// 真实数据为 "qoder" / "qodercn"）。无 profile 时按 auth_type 兜底。
func qoderPlatform(provider *models.Provider, key *models.ApiKey) string {
	profile := strings.ToLower(strings.TrimSpace(key.OAuthProfile))
	if profile == "qoder" || profile == "qodercn" {
		return profile
	}
	if strings.Contains(profile, "cn") || strings.Contains(strings.ToLower(provider.AuthType), "qodercn") {
		return "qodercn"
	}
	return "qoder"
}

// qoderCredential 从加密的 oauth_refresh blob（EchoBird Credentials）构造凭据，
// 并用解密后的 key_value 覆盖访问令牌（device_token/access_token）。
func qoderCredential(key *models.ApiKey, plainKey string) adapter.M {
	cred := adapter.M{}
	if key.OAuthRefresh != "" {
		if blob, err := crypto.DecryptValue(key.OAuthRefresh); err == nil {
			var obj adapter.M
			if json.Unmarshal([]byte(blob), &obj) == nil {
				cred = obj
			}
		}
	}
	if plainKey != "" {
		cred["device_token"] = plainKey
		cred["access_token"] = plainKey
	}
	return cred
}

// isZCode 判断 provider/key 是否为 ZCode 原生账号。
func isZCode(provider *models.Provider, key *models.ApiKey) bool {
	if key == nil {
		return false
	}
	auth := strings.ToLower(provider.AuthType)
	profile := strings.ToLower(key.OAuthProfile)
	return auth == "zcode" || strings.HasPrefix(auth, "zcode-") ||
		profile == "zcode" || strings.HasPrefix(profile, "zcode")
}

// zcodeParams 取 temperature（默认 0.7）与 reasoning_effort。
func zcodeParams(body adapter.M) (*float64, string) {
	var temperature *float64
	if v, ok := body["temperature"].(float64); ok {
		temperature = &v
	} else {
		d := 0.7
		temperature = &d
	}
	effort, _ := body["reasoning_effort"].(string)
	if effort == "" {
		if r, ok := body["reasoning"].(adapter.M); ok {
			effort, _ = r["effort"].(string)
		}
	}
	return temperature, effort
}

// zcodeErrorBytes 把 ZcodeError 转成 OpenAI 风格 error JSON（对应 Python _forward_zcode）。
func zcodeErrorBytes(e *zcode.ZcodeError) []byte {
	payload := adapter.M{"error": adapter.M{
		"message": e.Message, "type": e.Code, "code": e.Code,
	}}
	if e.RetryAfter != nil {
		payload["retry_after"] = *e.RetryAfter
	}
	b, _ := json.Marshal(payload)
	return b
}

func zcodeErrorResult(e *zcode.ZcodeError) *UpstreamResult {
	status := e.Status
	if status <= 0 {
		status = 502
	}
	b := zcodeErrorBytes(e)
	var completion adapter.M
	_ = json.Unmarshal(b, &completion)
	return &UpstreamResult{StatusCode: status, Body: b, Completion: completion}
}

// isOpenCode 判断 key 是否为 CLI 导入的 opencode 账号（oauth_profile=opencode）。
// 注意：本地网关式（base_url=127.0.0.1:12005、auth_type=api_key）不是此路径，走通用 openai。
func isOpenCode(key *models.ApiKey) bool {
	return key != nil && key.OAuthProfile == "opencode"
}

// opencodeBody 从 OpenAI 请求体提取 OpenCode 调用参数。
func opencodeBody(body adapter.M, baseURL, password string) (*opencode.Client, []any, string, float64, *int, []any, any, time.Duration) {
	timeout := 600 * time.Second
	messages, _ := body["messages"].([]any)
	effort, _ := body["reasoning_effort"].(string)
	if effort == "" {
		if r, ok := body["reasoning"].(adapter.M); ok {
			effort, _ = r["effort"].(string)
		}
	}
	temperature := 0.7
	if v, ok := body["temperature"].(float64); ok {
		temperature = v
	}
	var maxTokens *int
	if v := num(body["max_tokens"]); v > 0 {
		n := v
		maxTokens = &n
	} else if v := num(body["max_completion_tokens"]); v > 0 {
		n := v
		maxTokens = &n
	}
	tools, _ := body["tools"].([]any)
	return opencode.NewClient(baseURL, password, timeout), messages, effort, temperature, maxTokens, tools, body["tool_choice"], timeout
}

func callOpenCode(ctx context.Context, provider *models.Provider, password, modelID string, body adapter.M, stream bool) (adapter.M, error) {
	client, messages, effort, temperature, maxTokens, tools, choice, _ := opencodeBody(body, provider.BaseURL, password)
	return client.ChatCompletion(ctx, messages, modelID, effort, temperature, maxTokens, tools, choice)
}

func callOpenCodeStream(ctx context.Context, provider *models.Provider, password, modelID string, body adapter.M, onChunk func(adapter.M) error) error {
	client, messages, effort, temperature, maxTokens, tools, choice, _ := opencodeBody(body, provider.BaseURL, password)
	return client.StreamChunks(ctx, messages, modelID, effort, temperature, maxTokens, tools, choice, onChunk)
}

func openCodeErrorResult(e *opencode.OpenCodeError) *UpstreamResult {
	status := e.Status
	if status <= 0 {
		status = 502
	}
	b, _ := json.Marshal(adapter.M{"error": adapter.M{"message": e.Message, "type": e.Code, "code": e.Code}})
	var completion adapter.M
	_ = json.Unmarshal(b, &completion)
	return &UpstreamResult{StatusCode: status, Body: b, Completion: completion}
}

// isCline 判断是否为 cline.bot 原生账号（CLI 导入的 key 带 oauth_profile=cline）。
func isCline(provider *models.Provider, key *models.ApiKey) bool {
	if key == nil {
		return false
	}
	auth := strings.ToLower(provider.AuthType)
	profile := strings.ToLower(key.OAuthProfile)
	return auth == "cline" || strings.HasPrefix(auth, "cline-") || profile == "cline"
}

// clineParams 对应 Python _forward_cline 的参数提取（temperature 缺省 0.7）。
func clineParams(body adapter.M) ([]any, *float64, string) {
	messages, _ := body["messages"].([]any)
	var temperature *float64
	if v, ok := body["temperature"]; ok {
		if f, ok := v.(float64); ok {
			temperature = &f
		}
	} else {
		d := 0.7
		temperature = &d
	}
	effort, _ := body["reasoning_effort"].(string)
	if effort == "" {
		if r, ok := body["reasoning"].(adapter.M); ok {
			effort, _ = r["effort"].(string)
		}
	}
	return messages, temperature, effort
}

func clineClient(provider *models.Provider, token string) *cline.Client {
	return cline.NewClient(provider.BaseURL, token, 600*time.Second)
}

func callCline(ctx context.Context, provider *models.Provider, token, modelID string, body adapter.M) (adapter.M, error) {
	messages, temperature, effort := clineParams(body)
	return clineClient(provider, token).ChatCompletion(ctx, messages, modelID, false, temperature, effort, body)
}

func callClineStream(ctx context.Context, provider *models.Provider, token, modelID string, body adapter.M, onChunk func(adapter.M) error) error {
	messages, temperature, effort := clineParams(body)
	return clineClient(provider, token).StreamChunks(ctx, messages, modelID, temperature, effort, body, onChunk)
}

func clineErrorBytesJSON(e *cline.ClineError) ([]byte, error) {
	return json.Marshal(adapter.M{"error": adapter.M{
		"message": e.Message, "type": e.Code, "code": e.Code,
	}})
}

func clineErrorResult(e *cline.ClineError) *UpstreamResult {
	status := e.Status
	if status <= 0 {
		status = 502
	}
	b, _ := clineErrorBytesJSON(e)
	var completion adapter.M
	_ = json.Unmarshal(b, &completion)
	return &UpstreamResult{StatusCode: status, Body: b, Completion: completion}
}
