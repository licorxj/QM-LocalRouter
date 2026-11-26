package localcli

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/models"
)

const sessionTTL = 10 * time.Minute

// Session 是浏览器授权回调的临时会话（不做数据库持久化，与 Python 一致）。
type Session struct {
	ID           string
	ProviderID   int
	PlatformID   string
	Flow         string
	RedirectURI  string
	Status       string
	KeyID        int
	Error        string
	PollToken    string
	FlowID       string
	AuthorizeURL string
	CreatedAt    time.Time
}

var (
	sessionMu   sync.Mutex
	cliSessions = map[string]*Session{}
)

func newSessionID() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NewSession 创建并返回一个浏览器授权会话。
func NewSession(providerID int, platformID, flow string) *Session {
	s := &Session{
		ID: newSessionID(), ProviderID: providerID, PlatformID: platformID,
		Flow: flow, Status: "pending", CreatedAt: time.Now(),
	}
	sessionMu.Lock()
	cliSessions[s.ID] = s
	sessionMu.Unlock()
	return s
}

// GetSession 读取未过期会话；过期会话会被清理。
func GetSession(id string) (*Session, bool) {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	s, ok := cliSessions[id]
	if !ok {
		return nil, false
	}
	if time.Since(s.CreatedAt) > sessionTTL {
		delete(cliSessions, id)
		return nil, false
	}
	copy := *s
	return &copy, true
}

// CompleteSession 标记会话成功或失败。
func CompleteSession(id string, keyID int, errMsg string) {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	if s, ok := cliSessions[id]; ok {
		if errMsg != "" {
			s.Status = "failed"
			s.KeyID = 0
			s.Error = errMsg
		} else {
			s.Status = "success"
			s.KeyID = keyID
		}
	}
}

// StartClineSession 发起 Cline 浏览器授权（authorization code 内嵌 token）。
func StartClineSession(providerID int) map[string]any {
	s := NewSession(providerID, "cline", "cli-cline")
	redirect := fmt.Sprintf("http://127.0.0.1:%d/api/cli/callback/%s", config.BACKEND_PORT, s.ID)
	s.RedirectURI = redirect
	q := url.Values{}
	q.Set("client_type", "extension")
	q.Set("callback_url", redirect)
	q.Set("redirect_uri", redirect)
	return map[string]any{
		"session_id": s.ID, "flow": "cli-cline",
		"authorize_url": "https://api.cline.bot/api/v1/auth/authorize?" + q.Encode(),
		"redirect_uri":  redirect,
	}
}

// CompleteClineCode 把授权 code 换成凭据并入库。
func CompleteClineCode(db *gorm.DB, providerID int, code, redirectURI string) (*models.ApiKey, error) {
	decoded, err := url.QueryUnescape(code)
	if err != nil {
		decoded = code
	}
	decoded = strings.TrimSpace(decoded)
	tokenData := decodeEmbeddedToken(decoded)
	if tokenData == nil {
		body := map[string]any{
			"grant_type": "authorization_code", "code": code,
			"client_type": "extension", "redirect_uri": redirectURI,
		}
		data, err := postJSON("https://api.cline.bot/api/v1/auth/token", body, nil)
		if err != nil {
			return nil, err
		}
		if inner, ok := data["data"].(map[string]any); ok {
			tokenData = inner
		} else {
			tokenData = data
		}
	}
	access := firstString(tokenData, "accessToken", "access_token")
	if access == "" {
		return nil, fmt.Errorf("Cline token exchange returned no accessToken")
	}
	cred := map[string]any{
		"access_token":  access,
		"refresh_token": firstString(tokenData, "refreshToken", "refresh_token"),
	}
	key, err := StoreKey(db, providerID, "cline", cred, "")
	if err != nil {
		return nil, err
	}
	if expires := firstString(tokenData, "expiresAt"); expires != "" {
		if t, err := time.Parse(time.RFC3339, strings.ReplaceAll(expires, "Z", "+00:00")); err == nil {
			key.OAuthExpiresAt = t.Unix()
			_ = db.Save(key).Error
		}
	}
	return key, nil
}

func decodeEmbeddedToken(code string) map[string]any {
	if code == "" {
		return nil
	}
	raw, err := decodeBase64Loose(code)
	if err != nil {
		return nil
	}
	text := string(raw)
	if end := strings.LastIndex(text, "}"); end >= 0 {
		text = text[:end+1]
	}
	var data map[string]any
	if json.Unmarshal([]byte(text), &data) != nil {
		return nil
	}
	if firstString(data, "accessToken", "access_token") == "" {
		return nil
	}
	return data
}

func decodeBase64Loose(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if rem := len(s) % 4; rem != 0 {
		s += strings.Repeat("=", 4-rem)
	}
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	return base64.URLEncoding.DecodeString(s)
}
