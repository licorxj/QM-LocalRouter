package qoder

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var gateways = map[string]string{
	"qoder":   "https://api3.qoder.sh",
	"qodercn": "https://gateway.qoder.com.cn",
}

var gatewayFallbacks = map[string][]string{
	"qoder":   {"https://api3.qoder.sh", "https://api2.qoder.sh", "https://api1.qoder.sh"},
	"qodercn": {"https://gateway.qoder.com.cn"},
}

const (
	modelsPath = "/algo/api/v2/model/list?Encode=1"
	chatPath   = "/algo/api/v2/service/pro/sse/agent_chat_generation?FetchKeys=llm_model_result&AgentId=agent_common&Encode=1"
)

var (
	maxBodyBytes = int64(29) * 1024 * 1024
	transientCodes = map[int]bool{418: true, 500: true, 502: true, 503: true, 504: true}
	transientBackoff = []time.Duration{1 * time.Second, 2 * time.Second}
)

func init() {
	if v := os.Getenv("QD_MAX_BODY_MB"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			maxBodyBytes = int64(n) * 1024 * 1024
		}
	}
}

// trust_env=False 对应 Python ssl_relax：忽略系统 HTTP(S)_PROXY。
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

// 进程级冷却 / 会话亲和（对应 Python _COOLDOWNS / _AFFINITY）。
var (
	stateMu   sync.Mutex
	cooldowns = map[string]cooldownEntry{}
	affinity  = map[string]affinityEntry{}
)

type cooldownEntry struct {
	Until  time.Time
	Reason string
}
type affinityEntry struct {
	Host string
	At   time.Time
}

func cooldownKey(platform string, creds M) string {
	uid := firstStr2(creds, "userId", "user_id")
	if len(uid) > 40 {
		uid = uid[:40]
	}
	return platform + "|" + uid
}

func cooldownRemaining(key string) (time.Duration, string) {
	stateMu.Lock()
	defer stateMu.Unlock()
	e, ok := cooldowns[key]
	if !ok {
		return 0, ""
	}
	rem := time.Until(e.Until)
	if rem < 0 {
		rem = 0
	}
	return rem, e.Reason
}

func setCooldown(key string, seconds float64, reason string) {
	stateMu.Lock()
	defer stateMu.Unlock()
	cooldowns[key] = cooldownEntry{Until: time.Now().Add(time.Duration(seconds * float64(time.Second))), Reason: reason}
	if len(cooldowns) > 512 {
		now := time.Now()
		for k, e := range cooldowns {
			if e.Until.Before(now) {
				delete(cooldowns, k)
			}
			if len(cooldowns) <= 256 {
				break
			}
		}
	}
}

func affinityHost(platform string, creds M) string {
	uid := firstStr2(creds, "userId", "user_id")
	stateMu.Lock()
	e, ok := affinity[uid]
	stateMu.Unlock()
	if ok && time.Since(e.At) < 2*time.Hour && contains(gatewayFallbacks[platform], e.Host) {
		return e.Host
	}
	if hosts := gatewayFallbacks[platform]; len(hosts) > 0 {
		return hosts[0]
	}
	return gateways[platform]
}

func rememberHost(platform string, creds M, host string) {
	uid := firstStr2(creds, "userId", "user_id")
	if uid == "" {
		return
	}
	stateMu.Lock()
	affinity[uid] = affinityEntry{Host: host, At: time.Now()}
	if len(affinity) > 2048 {
		cutoff := time.Now().Add(-2 * time.Hour)
		for k, e := range affinity {
			if e.At.Before(cutoff) {
				delete(affinity, k)
			}
		}
	}
	stateMu.Unlock()
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func doRequest(ctx context.Context, method, url string, headers M, body []byte, timeout time.Duration) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		if s, ok := v.(string); ok {
			req.Header.Set(k, s)
		}
	}
	c := httpClient
	if timeout > 0 {
		c2 := *httpClient
		c2.Timeout = timeout
		c = &c2
	}
	return c.Do(req)
}

// ListModels 拉取模型目录；返回模型行列表（EchoBird Catalog 形状）。
func ListModels(ctx context.Context, creds M, platform string) ([]M, error) {
	identity := CredsFromEchoBird(creds)
	gateway := gateways[platform]
	if gateway == "" {
		return nil, &QoderError{Status: 400, Message: "不支持的 Qoder 平台: " + platform}
	}
	headers, err := CodecHeaders(identity, modelsPath, "", version, "")
	if err != nil {
		return nil, err
	}
	resp, err := doRequest(ctx, "GET", gateway+modelsPath, headers, nil, 15*time.Second)
	if err != nil {
		return nil, &QoderError{Status: 502, Message: "模型目录请求失败: " + trunc(err.Error(), 120)}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, &QoderError{Status: 401, Message: "登录已失效，请重新登录该平台账号", LoginRequired: true}
	}
	if resp.StatusCode >= 400 {
		return nil, &QoderError{Status: resp.StatusCode, Message: fmt.Sprintf("模型目录返回 HTTP %d", resp.StatusCode)}
	}
	var value M
	if json.Unmarshal(raw, &value) != nil {
		return nil, &QoderError{Status: 502, Message: "模型目录返回非 JSON"}
	}
	if code, ok := value["code"]; ok {
		cs := fmt.Sprint(code)
		if cs != "0" && cs != "<nil>" {
			msg := firstStr(value, "message")
			if msg == "" {
				msg = cs
			}
			return nil, &QoderError{Status: 502, Message: "模型目录业务错误: " + trunc(msg, 120)}
		}
	}
	out := make([]M, 0)
	for _, section := range []string{"app", "chat"} {
		rows, _ := value[section].([]any)
		for _, raw := range rows {
			row, ok := raw.(M)
			if !ok {
				continue
			}
			key := firstStr(row, "key")
			if key == "" || key == "auto" || key == "default" || !modelOK(row) {
				continue
			}
			out = append(out, row)
		}
	}
	return out, nil
}

func modelOK(row M) bool {
	if v, ok := row["enable"].(bool); !ok || !v {
		return false
	}
	if v, _ := row["hidden"].(bool); v {
		return false
	}
	if v, _ := row["disabled"].(bool); v {
		return false
	}
	b, _ := json.Marshal(row)
	text := strings.ToLower(string(b))
	return !strings.Contains(text, "sk-") && !strings.Contains(text, "apikey")
}

func resolveModel(catalog []M, modelID string) M {
	for _, row := range catalog {
		if firstStr(row, "key") == modelID {
			return row
		}
	}
	return nil
}

// CallModel 调用对话网关，返回 (status, content_type, content bytes)。
// 含账号冷却、体积预检、会话亲和/主机切换、瞬时重试、排队有限等待。
func CallModel(ctx context.Context, creds M, platform, modelID string, body M, timeout time.Duration) (int, string, []byte, error) {
	identity := CredsFromEchoBird(creds)
	ckey := cooldownKey(platform, identity)

	// 1) 冷却检查
	if rem, reason := cooldownRemaining(ckey); rem > 0 {
		if rem > 10*time.Second {
			why := reason
			if why == "" {
				why = "额度"
			}
			return 0, "", nil, &QoderError{
				Status: 429,
				Message: fmt.Sprintf("该账号冷却中（%s），约 %d 秒后可用", why, int(rem.Seconds())),
			}
		}
		select {
		case <-time.After(rem):
		case <-ctx.Done():
			return 0, "", nil, ctx.Err()
		}
	}

	catalog, err := ListModels(ctx, creds, platform)
	if err != nil {
		return 0, "", nil, err
	}
	modelRow := resolveModel(catalog, modelID)
	if modelRow == nil {
		available := make([]string, 0)
		for _, r := range catalog {
			available = append(available, firstStr(r, "key"))
		}
		if len(available) > 20 {
			available = available[:20]
		}
		return 0, "", nil, &QoderError{
			Status: 404,
			Message: fmt.Sprintf("该账号不可用模型 '%s'（可用: %s）", modelID, strings.Join(available, ", ")),
		}
	}
	request, err := PrepareRequest(body, modelRow)
	if err != nil {
		return 0, "", nil, err
	}
	wireJSON, _ := json.Marshal(request)
	wire := Encode(string(wireJSON))

	// 2) 体积预检
	if int64(len(wire)) > maxBodyBytes {
		return 0, "", nil, &QoderError{
			Status: 413,
			Message: fmt.Sprintf("请求体过大（>%dMB），请缩短上下文后重试", maxBodyBytes/(1024*1024)),
		}
	}

	headers, err := CodecHeaders(identity, chatPath, wire, version, "")
	if err != nil {
		return 0, "", nil, err
	}
	headers["accept"] = "text/event-stream"
	headers["cache-control"] = "no-cache"
	wireBytes := []byte(wire)

	// 3) 会话亲和 + 主机切换 + 瞬时重试
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	hosts := gatewayFallbacks[platform]
	if len(hosts) == 0 {
		hosts = []string{gateways[platform]}
	}
	affinityHostVal := affinityHost(platform, identity)
	ordered := append([]string{affinityHostVal}, hosts...)
	for _, h := range hosts {
		if h != affinityHostVal {
			ordered = append(ordered, h)
		}
	}

	var resp *http.Response
	for _, host := range ordered {
		url := host + chatPath
		for attempt := 0; attempt <= 2; attempt++ {
			r, err := doRequest(ctx, "POST", url, headers, wireBytes, timeout)
			if err != nil {
				if attempt < 2 {
					time.Sleep(transientBackoff[min(attempt, len(transientBackoff)-1)])
					continue
				}
				break
			}
			resp = r
			if transientCodes[resp.StatusCode] && attempt < 2 {
				resp.Body.Close()
				resp = nil
				time.Sleep(transientBackoff[min(attempt, len(transientBackoff)-1)])
				continue
			}
			break
		}
		if resp != nil && !transientCodes[resp.StatusCode] {
			rememberHost(platform, identity, host)
			break
		}
		resp = nil
	}
	if resp == nil {
		return 0, "", nil, &QoderError{Status: 502, Message: "对话网关请求失败"}
	}
	defer resp.Body.Close()

	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return 0, "", nil, &QoderError{Status: 401, Message: "登录已失效，请重新登录该平台账号", LoginRequired: true}
	}
	if resp.StatusCode >= 400 {
		return 0, "", nil, &QoderError{Status: resp.StatusCode, Message: fmt.Sprintf("对话网关返回 HTTP %d", resp.StatusCode)}
	}

	// 4) 解包 + 排队有限等待重试
	queueRounds := 0
	queueTotal := 0.0
	for {
		content, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		ctype := resp.Header.Get("content-type")
		env, err := UnpackEnvelope(resp.StatusCode, content, ctype)
		if err == nil {
			return env.Status, env.ContentType, env.Body, nil
		}
		qe, ok := err.(*QoderError)
		if !ok {
			return 0, "", nil, err
		}
		qi, isQueue := QueueInfo(qe.Message)
		if qe.Status != 429 || !isQueue {
			// 额度类错误设置冷却
			if strings.Contains(qe.Message, "额度已用尽") || strings.Contains(qe.Message, "112") {
				setCooldown(ckey, 1800, "quota-exhausted")
			} else if strings.Contains(qe.Message, "上限") || strings.Contains(qe.Message, "110") {
				setCooldown(ckey, secondsUntilLocalMidnight(), "daily-limit")
			}
			return 0, "", nil, qe
		}
		wait := toInt(qi["retry_after"])
		if wait > 180 {
			wait = 180
		}
		queueRounds++
		queueTotal += float64(wait)
		if queueRounds > 3 || queueTotal > 600 {
			return 0, "", nil, &QoderError{
				Status: 429,
				Message: fmt.Sprintf("上游持续排队，已等待 %d 秒仍不可用，请稍后重试", int(queueTotal)),
			}
		}
		select {
		case <-time.After(time.Duration(wait) * time.Second):
		case <-ctx.Done():
			return 0, "", nil, ctx.Err()
		}
		resp.Body.Close()
		r, err := doRequest(ctx, "POST", affinityHostVal+chatPath, headers, wireBytes, timeout)
		if err != nil {
			return 0, "", nil, &QoderError{Status: 502, Message: "排队后重试失败: " + trunc(err.Error(), 120)}
		}
		resp = r
	}
}

func secondsUntilLocalMidnight() float64 {
	now := time.Now()
	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	secs := tomorrow.Sub(now).Seconds()
	if secs < 60 {
		secs = 60
	}
	return secs
}
