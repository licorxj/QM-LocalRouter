// Package zcode 对应 Python app/services/zcode.py + zcode_system.py。
//
// ZCode 对话端点是带客户端指纹校验的 Anthropic 兼容协议：
//   - 双头 Bearer JWT / x-api-key（同一令牌，来自 key_value 解密）
//   - 完整 ZCode 3.16.3 darwin 指纹头（缺头被 WAF 405/3012 拦截）
//   - system 必须恰好官方 3 段身份块，客户端 system 拼进第 3 块
//   - 设备身份 device_mid = uuid5(DNS, "zcode-gw."+sub)，必须稳定
//   - OpenAI 请求先转 Anthropic，上游 SSE 再翻译回 OpenAI
package zcode

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/licorxj/localrouter/internal/adapter"
)

type M = adapter.M

const (
	apiBase        = "https://zcode.z.ai"
	messagesPath   = "/api/v1/zcode-plan/anthropic/v1/messages"
	clientVersion  = "3.16.3"
	chatUASuffix   = " ai-sdk/provider-utils/4.0.27 runtime/node.js/24"
	clientPlatform = "darwin-x64"
	osCategory     = "macos"
	timezone       = "Europe/Bucharest"
	chatOSVersion  = "21.6.0"
	anthropicVer   = "2023-06-01"
	anthropicBeta  = "mid-conversation-system-2026-04-07"
	defaultModel   = "GLM-5.3"
	maxTokensLimit = 131072
	defaultMaxTok  = 4096
)

var (
	modelNameMap = map[string]string{
		"glm-5.3": "GLM-5.3", "glm-5.3-flash": "GLM-5.3-Flash",
		"glm-5.2": "GLM-5.2", "glm-5-turbo": "GLM-5-Turbo", "glm-turbo": "GLM-5-Turbo",
		"glm-5.1": "GLM-5.1", "glm-4.7": "GLM-4.7",
		"zcode glm 5.3": "GLM-5.3", "zcode glm 5.3 flash": "GLM-5.3-Flash",
		"claude-fable-5-1": "GLM-5.3", "fable": "GLM-5.3",
		"claude-opus-4-8": "GLM-5.3", "claude-opus-5-5": "GLM-5.3", "opus": "GLM-5.3",
		"claude-sonnet-4-6": "GLM-5.3-Flash", "claude-sonnet-5-5": "GLM-5.3-Flash",
		"sonnet": "GLM-5.3-Flash", "claude-3-5-haiku-latest": "GLM-5.3-Flash",
		"claude-haiku-5-5": "GLM-5.3-Flash", "haiku": "GLM-5.3-Flash",
	}
	cannedOpeners = []string{
		"Before your first tool call, say in a sentence what you're about to do; while working, give brief updates when you find something load-bearing or change direction.",
		`Lead with the outcome. Your first sentence after finishing should answer "what happened" or "what did you find" — the thing the user would ask for if they said "just give me the TLDR." Supporting detail and reasoning come after, for readers who want them.`,
	}
)

const codeWAF = 3012
const codeCaptcha = 3007
const codeQuota = 1005

var quotaCodes429 = map[int]bool{
	1113: true, 1308: true, 1309: true, 1310: true, 1311: true, 1313: true,
	1316: true, 1317: true, 1318: true, 1319: true, 1320: true, 1321: true,
}

// 确定性替身（黄金样本录制冻结 time=1700000000、uuid4 从 int=1 递增）。
var nowUnix = func() int64 { return time.Now().Unix() }
var newUUID = func() string { return strings.ToLower(uuid.NewString()) }

// ZcodeError 对应 Python ZcodeError。
type ZcodeError struct {
	Status     int
	Message    string
	Code       string
	RetryAfter *int
}

func (e *ZcodeError) Error() string { return e.Message }

// jwtPayload 解出 JWT payload dict（best-effort，失败返回 nil）。
func jwtPayload(jwt string) M {
	parts := strings.Split(jwt, ".")
	if len(parts) < 2 {
		return nil
	}
	p := parts[1]
	p += strings.Repeat("=", (4-len(p)%4)%4)
	raw, err := base64.URLEncoding.DecodeString(p)
	if err != nil {
		raw, err = base64.RawURLEncoding.DecodeString(p)
		if err != nil {
			return nil
		}
	}
	var m M
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

func jwtSub(jwt string) string {
	p := jwtPayload(jwt)
	if p == nil {
		return ""
	}
	if s, ok := p["sub"].(string); ok && s != "" {
		return s
	}
	if s, ok := p["user_id"].(string); ok {
		return s
	}
	return ""
}

func jwtExp(jwt string) int64 {
	p := jwtPayload(jwt)
	if p == nil {
		return 0
	}
	switch v := p["exp"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return 0
}

// deviceMid 对应 device_mid：uuid5(NAMESPACE_DNS, "zcode-gw."+sub/或jwt)。
func deviceMid(jwt string) string {
	name := jwtSub(jwt)
	if name == "" {
		name = jwt
	}
	// Go 的 uuid.NewSHA1 == RFC 4122 v5（与 Python uuid.uuid5 一致）。
	return uuid.NewSHA1(uuid.NameSpaceDNS, []byte("zcode-gw."+name)).String()
}

// sessionID 对应 session_id_for：sha256("zcode-session."+mid)[:32] 前缀。
func sessionID(mid string) string {
	if mid == "" {
		mid = "anon"
	}
	sum := sha256Sum("zcode-session." + mid)
	return "session_" + hex.EncodeToString(sum)[:32]
}

func sha256Sum(s string) []byte {
	h := sha256.New()
	h.Write([]byte(s))
	return h.Sum(nil)
}

// ChatHeaders 对应 chat_headers：ZCode 3.16.3 darwin 完整指纹头。
func ChatHeaders(jwt, mid, queryID, traceID, requestID string) M {
	if queryID == "" {
		queryID = newUUID()
	}
	if requestID == "" {
		requestID = newUUID()
	}
	if traceID == "" {
		traceID = newUUID()
	}
	if mid == "" {
		mid = deviceMid(jwt)
	}
	return M{
		"content-type":         "application/json",
		"Authorization":        "Bearer " + jwt,
		"anthropic-beta":       anthropicBeta,
		"anthropic-version":    anthropicVer,
		"HTTP-Referer":         apiBase,
		"User-Agent":           "ZCode/" + clientVersion + chatUASuffix,
		"x-api-key":            jwt,
		"X-ZCode-App-Version":  clientVersion,
		"X-Title":              "Z Code@electron",
		"X-ZCode-Agent":        "glm",
		"X-Platform":           clientPlatform,
		"X-Release-Channel":    "production",
		"X-Client-Language":    "en-US",
		"X-Client-Timezone":    timezone,
		"X-Os-Category":        osCategory,
		"X-Os-Version":         chatOSVersion,
		"x-query-id":           queryID,
		"x-session-id":         sessionID(mid),
		"x-request-id":         requestID,
		"x-zcode-query-source": "main_turn",
		"x-zcode-session-type": "main",
		"x-zcode-trace-id":     traceID,
		"Connection":           "close",
	}
}

func mapModel(modelID string) string {
	key := strings.ToLower(strings.TrimSpace(modelID))
	if v, ok := modelNameMap[key]; ok {
		return v
	}
	m := strings.TrimSpace(modelID)
	if m == "" {
		return defaultModel
	}
	return m
}

// 供其它文件复用的小工具（对应 Python 里散落的 str()/int() 容错）。
func asStr(v any) string {
	s, _ := v.(string)
	return s
}
func asBool(v any) bool {
	b, _ := v.(bool)
	return b
}
func asM(v any) M {
	if m, ok := v.(M); ok {
		return m
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}
func asS(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}
// ValidateJWT 本地校验凭据 JWT 结构（解析出 sub 且 exp 未过期）。
// 用于 key 探测：ZCode 无模型目录 API，用本地 JWT 校验避免消耗真实配额。
func ValidateJWT(jwt string) error {
	payload := jwtPayload(jwt)
	if payload == nil {
		return &ZcodeError{Status: 401, Message: "JWT 格式无效（无法解析 payload）", Code: "invalid_jwt"}
	}
	if jwtSub(jwt) == "" {
		return &ZcodeError{Status: 401, Message: "JWT 缺少 sub/user_id", Code: "invalid_jwt"}
	}
	exp := jwtExp(jwt)
	if exp > 0 && exp < nowUnix() {
		return &ZcodeError{Status: 401, Message: "JWT 已过期", Code: "token_expired"}
	}
	return nil
}

// pyString 生成 Python json.dumps 兼容的字符串字面量（紧凑，ASCII 值为主）。
func pyString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func toInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case string:
		var x int
		_, _ = fmt.Sscanf(n, "%d", &x)
		return x
	}
	return 0
}
