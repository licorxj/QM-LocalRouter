package localcli

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
)

const zcodeOAuthBase = "https://zcode.z.ai/api/v1"
const zcodeOAuthTTL = 300 * time.Second

var zcodeHTTP = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		Proxy:           nil,
		DialContext:     (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	},
}

// StartZCodeSession 对应 Python start_zcode_session：向 z.ai 注册 CLI 授权 flow。
func StartZCodeSession(providerID int) (map[string]any, error) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	pollToken := hex.EncodeToString(b)
	body, _ := json.Marshal(map[string]any{"provider": "zai"})
	req, err := http.NewRequest(http.MethodPost, zcodeOAuthBase+"/oauth/cli/init", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+pollToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := zcodeHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ZCode OAuth init 请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("ZCode OAuth init HTTP %d: %s", resp.StatusCode, string(raw[:minInt(len(raw), 160)]))
	}
	var payload struct {
		Data struct {
			FlowID       string `json:"flow_id"`
			AuthorizeURL string `json:"authorize_url"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Data.FlowID == "" || payload.Data.AuthorizeURL == "" {
		return nil, fmt.Errorf("ZCode OAuth init 返回数据不完整")
	}
	s := NewSession(providerID, "zcode", "cli-zcode")
	s.PollToken, s.FlowID, s.AuthorizeURL = pollToken, payload.Data.FlowID, payload.Data.AuthorizeURL
	return map[string]any{
		"session_id": s.ID, "flow": "cli-zcode",
		"authorize_url": s.AuthorizeURL, "expires_in": int(zcodeOAuthTTL.Seconds()),
	}, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// PollZCodeSession 轮询授权结果；成功后把 JWT 凭据写入 api_keys。
func PollZCodeSession(db *gorm.DB, id string) map[string]any {
	s, ok := GetSession(id)
	if !ok || s.Flow != "cli-zcode" {
		return map[string]any{"status": "expired"}
	}
	if s.Status != "pending" {
		return map[string]any{"status": s.Status, "key_id": s.KeyID, "error": s.Error}
	}
	if time.Since(s.CreatedAt) > zcodeOAuthTTL {
		CompleteSession(id, 0, "authorization timed out")
		return map[string]any{"status": "failed", "error": "authorization timed out"}
	}
	req, _ := http.NewRequest(http.MethodGet, zcodeOAuthBase+"/oauth/cli/poll/"+s.FlowID, nil)
	req.Header.Set("Authorization", "Bearer "+s.PollToken)
	req.Header.Set("Accept", "application/json")
	resp, err := zcodeHTTP.Do(req)
	if err != nil {
		return map[string]any{"status": "pending", "authorize_url": s.AuthorizeURL}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return map[string]any{"status": "pending", "authorize_url": s.AuthorizeURL}
	}
	var payload struct {
		Data struct {
			Status string `json:"status"`
			Token  string `json:"token"`
			User   struct {
				Email string `json:"email"`
			} `json:"user"`
			Message string `json:"message"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return map[string]any{"status": "pending", "authorize_url": s.AuthorizeURL}
	}
	data := payload.Data
	if data.Status == "failed" {
		msg := data.Message
		if msg == "" {
			msg = "authorization failed or was denied"
		}
		CompleteSession(id, 0, msg)
		return map[string]any{"status": "failed", "error": msg}
	}
	if data.Status != "ready" || data.Token == "" {
		return map[string]any{"status": "pending", "authorize_url": s.AuthorizeURL}
	}
	credential := map[string]any{"access_token": data.Token}
	if data.User.Email != "" {
		credential["email"] = data.User.Email
	}
	blob, _ := json.Marshal(credential)
	encBlob, err := crypto.EncryptValue(string(blob))
	if err != nil {
		CompleteSession(id, 0, err.Error())
		return map[string]any{"status": "failed", "error": err.Error()}
	}
	alias := "zcode:" + data.User.Email
	if data.User.Email == "" {
		alias = "zcode:" + hex.EncodeToString([]byte(data.Token)[:8])
	}
	key := models.ApiKey{
		ProviderID: s.ProviderID, KeyValue: encBlob, OAuthRefresh: encBlob,
		Alias: alias, Status: "active", Weight: 1,
	}
	if err := db.Create(&key).Error; err != nil {
		CompleteSession(id, 0, err.Error())
		return map[string]any{"status": "failed", "error": err.Error()}
	}
	CompleteSession(id, key.ID, "")
	return map[string]any{"status": "success", "key_id": key.ID, "account": data.User.Email}
}
