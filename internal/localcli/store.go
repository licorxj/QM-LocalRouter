package localcli

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
)

var refreshHTTP = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		Proxy:           nil, // Python: trust_env=False
		DialContext:     (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	},
}

// EnsureProvider 返回平台对应的 provider id；不存在则自动建档（幂等）。
func EnsureProvider(db *gorm.DB, platformID string, providerID int) (int, error) {
	if providerID > 0 {
		return providerID, nil
	}
	platform := Platforms[platformID]
	var found models.Provider
	if err := db.Where("auth_type = ?", platformID).Order("id ASC").First(&found).Error; err == nil {
		if found.BaseURL == "" {
			if base, ok := platform.Upstream["api_base"].(string); ok && base != "" {
				found.BaseURL = base
				_ = db.Save(&found).Error
			}
		}
		return found.ID, nil
	}
	base, _ := platform.Upstream["api_base"].(string)
	p := models.Provider{
		Name: platform.Label + " (CLI)", Protocol: "openai", BaseURL: base,
		AuthType: platformID, Description: "Imported from local CLI (" + platformID + ")",
		IsActive: true,
	}
	if err := db.Create(&p).Error; err != nil {
		return 0, err
	}
	return p.ID, nil
}

var credentialFieldMap = map[string]string{
	"refreshToken": "refresh_token", "clientId": "client_id",
	"clientSecret": "client_secret", "accessToken": "access_token",
	"region": "region", "startUrl": "start_url",
}

func normalizeCredential(cred map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range cred {
		if target, ok := credentialFieldMap[k]; ok {
			out[target] = v
		} else {
			out[k] = v
		}
	}
	return out
}

// StoreKey 把凭据落库为 ApiKey；同一平台默认替换旧 key（zcode 按 alias 多账号共存）。
func StoreKey(db *gorm.DB, providerID int, platformID string, credential map[string]any, accountKey string) (*models.ApiKey, error) {
	norm := normalizeCredential(credential)
	access := ""
	for _, field := range []string{"access_token", "refresh_token", "id_token"} {
		if s, ok := norm[field].(string); ok && s != "" {
			access = s
			break
		}
	}
	platform := Platforms[platformID]
	if access == "" && !platform.NoCredentialOK {
		return nil, fmt.Errorf("credential payload has no usable token")
	}
	if platformID == "zcode" && strings.HasPrefix(access, "enc:") {
		plain, err := crypto.DecryptZCodeBlob(access)
		if err != nil {
			return nil, fmt.Errorf("ZCode 凭据解密失败：%v（新版 enc:v2:os 格式暂不支持，请改用浏览器授权）", err)
		}
		access = plain
		if _, ok := norm["access_token"]; ok {
			norm["access_token"] = plain
		}
	}
	blob := map[string]any{}
	for k, v := range norm {
		if k != "access_token" {
			blob[k] = v
		}
	}
	encAccess, err := crypto.EncryptValue(access)
	if err != nil {
		return nil, err
	}
	encBlob := ""
	if len(blob) > 0 {
		raw, _ := json.Marshal(blob)
		encBlob, err = crypto.EncryptValue(string(raw))
		if err != nil {
			return nil, err
		}
	}
	q := db.Where("provider_id = ? AND oauth_profile = ?", providerID, platformID)
	if accountKey != "" {
		q = q.Where("alias = ?", accountKey)
	}
	var old []models.ApiKey
	if err := q.Find(&old).Error; err != nil {
		return nil, err
	}
	for i := range old {
		if err := db.Delete(&old[i]).Error; err != nil {
			return nil, err
		}
	}
	expiresAt := int64(0)
	if platform.TokenLifetimeDays > 0 {
		expiresAt = time.Now().Unix() + int64(platform.TokenLifetimeDays)*86400
	}
	alias := accountKey
	if alias == "" {
		alias = "CLI-" + platformID
	}
	key := models.ApiKey{
		ProviderID: providerID, KeyValue: encAccess, Alias: alias,
		Weight: 1, Status: "active", OAuthProfile: platformID,
		OAuthRefresh: encBlob, OAuthExpiresAt: expiresAt,
	}
	if err := db.Create(&key).Error; err != nil {
		return nil, err
	}
	return &key, nil
}

// ParseCodeFromPaste 接受原始 code 或完整回调 URL。
func ParseCodeFromPaste(pasted string) string {
	pasted = strings.TrimSpace(pasted)
	if strings.Contains(pasted, "code=") {
		if u, err := url.Parse(pasted); err == nil {
			if values, err := url.ParseQuery(u.RawQuery); err == nil {
				if codes := values["code"]; len(codes) > 0 && codes[0] != "" {
					return codes[0]
				}
			}
		}
	}
	return pasted
}

// ZCodeAccountKey 用 email 或 token 指纹生成稳定的多账号区分键。
func ZCodeAccountKey(cred map[string]any, access string) string {
	for _, k := range []string{"email", "user", "nickname", "name"} {
		if v, ok := cred[k].(string); ok && strings.TrimSpace(v) != "" {
			return "zcode:" + strings.ToLower(strings.TrimSpace(v))
		}
	}
	seed := access
	if seed == "" {
		seed, _ = cred["zcodejwttoken"].(string)
	}
	sum := sha256.Sum256([]byte(seed))
	return "zcode:" + hex.EncodeToString(sum[:])[:16]
}

func decryptBlob(enc string) map[string]any {
	out := map[string]any{}
	if enc == "" {
		return out
	}
	plain, err := crypto.DecryptValue(enc)
	if err != nil {
		return out
	}
	_ = json.Unmarshal([]byte(plain), &out)
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// RefreshToken 按平台刷新凭据；成功时写库并清除失败状态。
func RefreshToken(db *gorm.DB, key *models.ApiKey) error {
	platform, ok := Platforms[key.OAuthProfile]
	if !ok || platform.Refresh == nil {
		return nil // 静态 token / 无需鉴权的平台
	}
	cfg := platform.Refresh
	if cfg.Custom == "workbuddy" {
		return fmt.Errorf("WorkBuddy 刷新需专用客户端，请在账号页重新授权")
	}
	blob := decryptBlob(key.OAuthRefresh)
	var access, newRefresh string
	var expires float64 = 3600

	if cfg.AWSSSO {
		refresh := str(blob["refresh_token"])
		if refresh == "" {
			return fmt.Errorf("缺少 refresh_token")
		}
		body := map[string]any{
			"clientId": str(blob["client_id"]), "clientSecret": str(blob["client_secret"]),
			"grantType": "refresh_token", "refreshToken": refresh,
		}
		data, err := postJSON(cfg.URL, body, nil)
		if err != nil {
			return err
		}
		access = str(data["accessToken"])
		newRefresh = str(data["refreshToken"])
		if n, ok := data["expiresIn"].(float64); ok {
			expires = n
		}
	} else {
		if cfg.Style == "form" {
			form := url.Values{}
			form.Set("grant_type", "refresh_token")
			form.Set("refresh_token", str(blob["refresh_token"]))
			clientID := cfg.ClientID
			if clientID == "" {
				clientID = str(blob["client_id"])
			}
			form.Set("client_id", clientID)
			if secret := str(blob["client_secret"]); secret != "" {
				form.Set("client_secret", secret)
			}
			data, err := postForm(cfg.URL, form)
			if err != nil {
				return err
			}
			access = str(data["access_token"])
			newRefresh = str(data["refresh_token"])
			if n, ok := data["expires_in"].(float64); ok {
				expires = n
			}
		} else {
			field := cfg.Field
			if field == "" {
				field = "refreshToken"
			}
			body := map[string]any{field: str(blob["refresh_token"])}
			if blob["refresh_token"] != "" {
				body["grantType"] = "refresh_token"
			}
			data, err := postJSON(cfg.URL, body, nil)
			if err != nil {
				return err
			}
			// Cline 返回 {data:{...}}，其他平台兼容顶层字段。
			if inner, ok := data["data"].(map[string]any); ok {
				data = inner
			}
			access = firstString(data, "accessToken", "access_token")
			newRefresh = firstString(data, "refreshToken", "refresh_token")
			if n, ok := data["expiresAt"].(float64); ok {
				expires = n
			} else if n, ok := data["expires_in"].(float64); ok {
				expires = n
			}
		}
	}
	if access == "" {
		return fmt.Errorf("刷新响应缺少 access token")
	}
	encAccess, err := crypto.EncryptValue(access)
	if err != nil {
		return err
	}
	key.KeyValue = encAccess
	if newRefresh != "" {
		blob["refresh_token"] = newRefresh
		raw, _ := json.Marshal(blob)
		enc, err := crypto.EncryptValue(string(raw))
		if err != nil {
			return err
		}
		key.OAuthRefresh = enc
	}
	if expires <= 0 {
		expires = 3600
	}
	// 与 Python 一致：把响应里的 expiresAt/expires_in 当作相对秒数累加。
	key.OAuthExpiresAt = time.Now().Unix() + int64(expires)
	key.Status = "active"
	key.LastError = nil
	key.FailCount = 0
	key.CooldownUntil = 0
	key.LastFailureKind = ""
	return db.Save(key).Error
}

func firstString(data map[string]any, names ...string) string {
	for _, n := range names {
		if v, ok := data[n]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func postJSON(rawURL string, body map[string]any, headers map[string]string) (map[string]any, error) {
	payload, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, rawURL, strings.NewReader(string(payload)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return doJSON(req)
}

func postForm(rawURL string, form url.Values) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodPost, rawURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return doJSON(req)
}

func doJSON(req *http.Request) (map[string]any, error) {
	resp, err := refreshHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("刷新响应非 JSON: %v", err)
	}
	return data, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
