package cline

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Client 对应 ClineClient：BaseURL 默认是 https://api.cline.bot/api/v1。
type Client struct {
	BaseURL     string
	AccessToken string
	Timeout     time.Duration
}

// NewClient 构造 Cline 客户端。空 base_url 回退到官方端点。
func NewClient(baseURL, accessToken string, timeout time.Duration) *Client {
	if baseURL == "" {
		baseURL = APIBase
	}
	if timeout <= 0 {
		timeout = 600 * time.Second
	}
	return &Client{
		BaseURL:     strings.TrimRight(baseURL, "/"),
		AccessToken: accessToken,
		Timeout:     timeout,
	}
}

var httpClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil, // Python 侧 trust_env=False
		DialContext: (&net.Dialer{
			Timeout: 15 * time.Second, KeepAlive: 2 * time.Minute,
		}).DialContext,
		MaxIdleConns: 100, MaxIdleConnsPerHost: 16,
		IdleConnTimeout:   90 * time.Second,
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
	},
}

func (c *Client) do(ctx context.Context, req *http.Request, timeout time.Duration) (*http.Response, error) {
	cli := *httpClient
	cli.Timeout = timeout
	resp, err := cli.Do(req.WithContext(ctx))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return nil, &ClineError{Status: 504, Message: "Cline 上游超时", Code: "timeout"}
		}
		return nil, &ClineError{
			Status: 502, Message: fmt.Sprintf("无法连接 Cline 上游: %v", err), Code: "connection_error",
		}
	}
	return resp, nil
}

func isTimeout(err error) bool {
	ne, ok := err.(net.Error)
	return ok && ne.Timeout()
}

func (c *Client) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (cline2api)")
	return c.do(ctx, req, 15*time.Second)
}

func (c *Client) post(ctx context.Context, path string, body M, sessionID string) (*http.Response, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for k, v := range Headers(c.AccessToken, sessionID) {
		if s, ok := v.(string); ok {
			req.Header.Set(k, s)
		}
	}
	return c.do(ctx, req, c.Timeout)
}

// Health 对应 health()：GET /models 返回 200 即健康（不鉴权）。
func (c *Client) Health(ctx context.Context) (bool, error) {
	resp, err := c.get(ctx, "/models")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return HealthOK(resp.StatusCode), nil
}

// ListModels 对应 list_models()：合并 /models 与 recommended-models 的免费模型。
func (c *Client) ListModels(ctx context.Context) ([]M, error) {
	var primary any
	resp, err := c.get(ctx, "/models")
	if err == nil {
		if resp.StatusCode == 200 {
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
			_ = json.Unmarshal(data, &primary)
		}
		resp.Body.Close()
	}
	var recommended any
	resp2, err2 := c.get(ctx, "/ai/cline/recommended-models")
	if err2 == nil {
		if resp2.StatusCode == 200 {
			data, _ := io.ReadAll(io.LimitReader(resp2.Body, 8<<20))
			_ = json.Unmarshal(data, &recommended)
		}
		resp2.Body.Close()
	}
	return FilterModels(primary, recommended), nil
}

func upstreamError(status int, body []byte) *ClineError {
	text := strings.TrimSpace(string(body))
	if len(text) > 300 {
		text = text[:300]
	}
	if text == "" {
		text = fmt.Sprintf("HTTP %d", status)
	}
	return &ClineError{Status: status, Message: "Cline 上游错误: " + text, Code: "upstream_error"}
}

func readErrorBody(resp *http.Response) []byte {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return body
}

// ChatCompletion 对应 chat_completion()：免费通道强制 stream 后聚合成一条 completion。
func (c *Client) ChatCompletion(ctx context.Context, messages []any, modelID string, stream bool,
	temperature *float64, effort string, extra M) (M, error) {
	force := ForceStream(modelID, stream)
	body := BuildBody(messages, modelID, stream || force, temperature, effort, extra)
	sid, _ := body["session_id"].(string)
	resp, err := c.post(ctx, "/chat/completions", body, sid)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, upstreamError(resp.StatusCode, readErrorBody(resp))
	}
	ctype := resp.Header.Get("content-type")
	isEventStream := strings.Contains(strings.ToLower(ctype), "text/event-stream") || stream || force
	if isEventStream {
		lines := readSSELines(resp.Body)
		return AggregateSSE(lines, modelID), nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	var data any
	if json.Unmarshal(raw, &data) != nil {
		return nil, &ClineError{Status: 502, Message: "Cline 返回非 JSON", Code: "invalid_upstream"}
	}
	return NormalizeCompletion(UnwrapAsM(data), modelID), nil
}

// StreamChunks 对应 stream_chunks()：逐帧回调 OpenAI chunk。
func (c *Client) StreamChunks(ctx context.Context, messages []any, modelID string,
	temperature *float64, effort string, extra M, onChunk func(M) error) error {
	body := BuildBody(messages, modelID, true, temperature, effort, extra)
	sid, _ := body["session_id"].(string)
	resp, err := c.post(ctx, "/chat/completions", body, sid)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return upstreamError(resp.StatusCode, readErrorBody(resp))
	}
	_ = ShortID() // Python 里计算了 completion_id 但未使用
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		for _, obj := range ParseSSELines([]string{scanner.Text()}) {
			obj["model"] = modelID
			if err := onChunk(obj); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func readSSELines(r io.Reader) []string {
	out := []string{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		out = append(out, scanner.Text())
	}
	return out
}

func UnwrapAsM(obj any) M {
	return asM(Unwrap(obj))
}
