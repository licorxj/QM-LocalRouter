package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/localcli"
	"github.com/licorxj/localrouter/internal/models"
)

const sessionTTL = 10 * time.Minute

// Session 是 provider OAuth 的临时授权会话。
type Session struct {
	ID              string
	ProviderID      int
	ProfileID       string
	Flow            string
	Verifier        string
	RedirectURI     string
	State           string
	DeviceCode      string
	UserCode        string
	VerificationURI string
	Interval        time.Duration
	LastPoll        time.Time
	Status          string
	KeyID           int
	Error           string
	ExpiresAt       time.Time
}

var (
	sessionMu sync.Mutex
	sessions  = map[string]*Session{}
)

func randomURLSafe(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func b64url(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

func putSession(s *Session) {
	sessionMu.Lock()
	sessions[s.ID] = s
	sessionMu.Unlock()
}

// GetSession 读取未过期会话。
func GetSession(id string) (*Session, bool) {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	s, ok := sessions[id]
	if !ok {
		return nil, false
	}
	if time.Now().After(s.ExpiresAt) {
		delete(sessions, id)
		return nil, false
	}
	copy := *s
	return &copy, true
}

func updateSession(id string, fn func(*Session)) {
	sessionMu.Lock()
	if s, ok := sessions[id]; ok {
		fn(s)
	}
	sessionMu.Unlock()
}

// CompleteSession 标记会话成功。
func CompleteSession(id string, keyID int) {
	updateSession(id, func(s *Session) { s.Status = "success"; s.KeyID = keyID })
}

// FailSession 标记会话失败。
func FailSession(id string, errMsg string) {
	updateSession(id, func(s *Session) {
		s.Status = "failed"
		s.Error = truncate(errMsg, 200)
	})
}

var httpClient = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		Proxy:           nil, // Python: trust_env=False
		DialContext:     (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	},
}

func requestJSON(req *http.Request) (map[string]any, error) {
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("HTTP %d 响应非 JSON: %v", resp.StatusCode, err)
	}
	if resp.StatusCode >= 400 && data["error"] == nil {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return data, nil
}

func postForm(rawURL string, values url.Values, headers map[string]string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodPost, rawURL, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return requestJSON(req)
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
	return requestJSON(req)
}

func getJSON(rawURL string, headers map[string]string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return requestJSON(req)
}

func headersOf(profile Profile, key string) map[string]string {
	out := map[string]string{}
	for k, v := range profile.object(key) {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func paramsOf(profile Profile, key string) map[string]string {
	out := map[string]string{}
	for k, v := range profile.object(key) {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

// StartSession 发起 provider OAuth 登录（authorization_code / device / codebuddy）。
func StartSession(providerID int, profileID string) (map[string]any, error) {
	profile := GetProfile(profileID)
	if profile == nil {
		return nil, fmt.Errorf("Unknown OAuth profile: %s", profileID)
	}
	flow := profile.str("flow")
	s := &Session{
		ID: randomURLSafe(24), ProviderID: providerID, ProfileID: profileID,
		Flow: flow, Status: "pending", ExpiresAt: time.Now().Add(sessionTTL),
	}
	switch flow {
	case "device":
		return s.startDevice(profile)
	case "codebuddy":
		return s.startCodeBuddy(profile)
	default:
		return s.startAuthCode(profile)
	}
}

func (s *Session) startAuthCode(profile Profile) (map[string]any, error) {
	if profile.boolean("requires_client_id") && profile.str("client_id") == "" {
		return nil, fmt.Errorf("Platform '%s' needs its public client_id filled in oauth_profiles.json first", s.ProfileID)
	}
	s.Flow = "authorization_code"
	s.Verifier = randomURLSafe(48)
	s.State = s.ID
	s.RedirectURI = fmt.Sprintf("http://127.0.0.1:%d/api/oauth/callback/%s", config.BACKEND_PORT, s.ID)
	params := map[string]string{
		"response_type": "code", "client_id": profile.str("client_id"),
		"redirect_uri": s.RedirectURI, "state": s.State,
	}
	if scopes := profile.str("scopes"); scopes != "" {
		params["scope"] = scopes
	}
	for k, v := range paramsOf(profile, "extra_params") {
		params[k] = v
	}
	if profile.boolean("pkce") {
		sum := sha256.Sum256([]byte(s.Verifier))
		params["code_challenge"] = b64url(sum[:])
		params["code_challenge_method"] = "S256"
	}
	authorizeURL := profile.str("authorize_url")
	if authorizeURL == "" {
		return nil, fmt.Errorf("profile %s has no authorize_url", s.ProfileID)
	}
	putSession(s)
	return map[string]any{
		"session_id": s.ID, "flow": s.Flow, "authorize_url": authorizeURL + "?" + encodeParams(params),
	}, nil
}

func (s *Session) startDevice(profile Profile) (map[string]any, error) {
	if profile.boolean("requires_client_id") && profile.str("client_id") == "" {
		return nil, fmt.Errorf("Platform '%s' needs its public client_id filled in oauth_profiles.json first", s.ProfileID)
	}
	params := paramsOf(profile, "device_code_params")
	if params == nil {
		params = map[string]string{}
	}
	if params["client_id"] == "" {
		params["client_id"] = profile.str("client_id")
	}
	headers := headersOf(profile, "device_code_headers")
	if len(headers) == 0 {
		headers = map[string]string{"Accept": "application/json"}
	}
	data, err := postForm(profile.str("device_code_url"), encodeValues(params), headers)
	if err != nil {
		return nil, err
	}
	if code, ok := data["error"].(string); ok && code != "" {
		return nil, fmt.Errorf("Device flow start failed: %s", code)
	}
	s.DeviceCode = str(data["device_code"])
	s.UserCode = str(data["user_code"])
	s.VerificationURI = str(data["verification_uri"])
	if s.VerificationURI == "" {
		s.VerificationURI = profile.str("verification_uri")
	}
	s.Interval = time.Duration(intOr(data["interval"], intOr(profile["poll_interval"], 5))) * time.Second
	putSession(s)
	return map[string]any{
		"session_id": s.ID, "flow": s.Flow, "user_code": s.UserCode,
		"verification_uri": s.VerificationURI, "authorize_url": s.VerificationURI,
	}, nil
}

func (s *Session) startCodeBuddy(profile Profile) (map[string]any, error) {
	ua := profile.str("user_agent")
	if ua == "" {
		ua = "CodeBuddy CLI"
	}
	headers := map[string]string{
		"Content-Type": "application/json", "Accept": "application/json",
		"User-Agent": ua, "X-Requested-With": "XMLHttpRequest",
		"X-Domain": "copilot.tencent.com", "X-Product": "SaaS",
	}
	data, err := postJSON(profile.str("state_url")+"?platform=CLI", map[string]any{}, headers)
	if err != nil {
		return nil, err
	}
	if intOr(data["code"], -1) != 0 {
		return nil, fmt.Errorf("CodeBuddy state error: %v", str(data["msg"]))
	}
	inner, _ := data["data"].(map[string]any)
	state := str(inner["state"])
	if state == "" {
		return nil, fmt.Errorf("CodeBuddy state error: no state in response")
	}
	s.DeviceCode = state
	s.UserCode = state
	s.VerificationURI = str(inner["authUrl"])
	if s.VerificationURI == "" {
		s.VerificationURI = str(inner["url"])
	}
	s.Interval = time.Duration(maxInt(1, intOr(profile["poll_interval"], 5))) * time.Second
	putSession(s)
	return map[string]any{
		"session_id": s.ID, "flow": s.Flow, "user_code": state,
		"verification_uri": s.VerificationURI, "authorize_url": s.VerificationURI,
	}, nil
}

// ExchangeCode 用授权码换取 token。
func ExchangeCode(profile Profile, code string, s *Session) (map[string]any, error) {
	body := map[string]any{
		"grant_type": "authorization_code", "code": code,
		"client_id": profile.str("client_id"), "redirect_uri": s.RedirectURI,
	}
	if s.Verifier != "" && profile.boolean("pkce") {
		body["code_verifier"] = s.Verifier
	}
	if profile.str("token_request_style") == "json" {
		return postJSON(profile.str("token_url"), body, nil)
	}
	return postForm(profile.str("token_url"), encodeValuesAny(body), nil)
}

// PollDeviceSession 推进一步 device / codebuddy 轮询。
func PollDeviceSession(db *gorm.DB, id string) (map[string]any, error) {
	session, ok := GetSession(id)
	if !ok {
		return map[string]any{"status": "expired"}, nil
	}
	if session.Status != "pending" {
		return sessionResult(session), nil
	}
	if time.Since(session.LastPoll) < session.Interval {
		return sessionResult(session), nil
	}
	updateSession(id, func(s *Session) { s.LastPoll = time.Now() })
	profile := GetProfile(session.ProfileID)
	if profile == nil {
		return map[string]any{"status": "expired"}, nil
	}
	var data map[string]any
	var err error
	if session.Flow == "codebuddy" {
		ua := profile.str("user_agent")
		if ua == "" {
			ua = "CodeBuddy CLI"
		}
		data, err = getJSON(profile.str("token_url")+"?state="+url.QueryEscape(session.DeviceCode), map[string]string{
			"User-Agent": ua, "X-Requested-With": "XMLHttpRequest",
			"X-Domain": "copilot.tencent.com", "X-Product": "SaaS",
		})
	} else {
		params := paramsOf(profile, "token_params")
		if params == nil {
			params = map[string]string{"client_id": profile.str("client_id")}
		}
		params["device_code"] = session.DeviceCode
		grant := profile.str("device_grant")
		if grant == "" {
			grant = "urn:ietf:params:oauth:grant-type:device_code"
		}
		params["grant_type"] = grant
		headers := headersOf(profile, "token_headers")
		if len(headers) == 0 {
			headers = map[string]string{"Accept": "application/json"}
		}
		if profile.str("token_request_style") == "json" {
			data, err = postJSON(profile.str("token_url"), map[string]any{
				"client_id": params["client_id"], "device_code": params["device_code"],
				"grant_type": params["grant_type"],
			}, headers)
		} else {
			data, err = postForm(profile.str("token_url"), encodeValues(params), headers)
		}
	}
	if err != nil {
		result := sessionResult(session)
		result["transport_error"] = truncate(err.Error(), 100)
		return result, nil
	}

	var tokens map[string]any
	if session.Flow == "codebuddy" {
		inner, _ := data["data"].(map[string]any)
		switch intOr(data["code"], -1) {
		case 0:
			if str(inner["accessToken"]) == "" {
				FailSession(id, "codebuddy returned no accessToken")
				return map[string]any{"status": "failed", "error": "codebuddy returned no accessToken"}, nil
			}
			tokens = map[string]any{
				"access_token": str(inner["accessToken"]), "refresh_token": str(inner["refreshToken"]),
				"expires_in": intOr(inner["expiresIn"], 3600),
			}
		case 11217:
			return sessionResult(session), nil
		default:
			msg := str(data["msg"])
			if msg == "" {
				msg = fmt.Sprint(data["code"])
			}
			FailSession(id, msg)
			return map[string]any{"status": "failed", "error": msg}, nil
		}
	} else if access := str(data["access_token"]); access != "" {
		var exchangeErr error
		tokens, exchangeErr = maybeExchange(profile, access)
		if exchangeErr != nil {
			FailSession(id, exchangeErr.Error())
			return map[string]any{"status": "failed", "error": exchangeErr.Error()}, nil
		}
	} else {
		errCode := str(data["error"])
		switch errCode {
		case "authorization_pending":
			return sessionResult(session), nil
		case "slow_down":
			updateSession(id, func(s *Session) { s.Interval += 5 * time.Second })
			return sessionResult(session), nil
		default:
			msg := errCode
			if msg == "" {
				msg = "device flow failed"
			}
			FailSession(id, msg)
			return map[string]any{"status": "failed", "error": msg}, nil
		}
	}
	key, err := StoreKey(db, session.ProviderID, session.ProfileID, tokens)
	if err != nil {
		FailSession(id, err.Error())
		return map[string]any{"status": "failed", "error": err.Error()}, nil
	}
	CompleteSession(id, key.ID)
	return map[string]any{"status": "success", "key_id": key.ID}, nil
}

func sessionResult(s *Session) map[string]any {
	out := map[string]any{"status": s.Status, "key_id": s.KeyID, "error": s.Error}
	if s.UserCode != "" {
		out["user_code"] = s.UserCode
	}
	if s.VerificationURI != "" {
		out["verification_uri"] = s.VerificationURI
	}
	return out
}

func maybeExchange(profile Profile, credential string) (map[string]any, error) {
	exchangeURL := profile.str("exchange_url")
	if exchangeURL == "" {
		return map[string]any{"access_token": credential}, nil
	}
	prefix := "Bearer "
	if profile.str("exchange_auth_style") == "token" {
		prefix = "token "
	}
	data, err := getJSON(exchangeURL, map[string]string{"Authorization": prefix + credential})
	if err != nil {
		return nil, err
	}
	field := profile.str("exchange_token_field")
	if field == "" {
		field = "token"
	}
	token := str(data[field])
	if token == "" {
		return nil, fmt.Errorf("Exchange returned no '%s' field", field)
	}
	expiresField := profile.str("expires_field")
	expires := 0.0
	if expiresField != "" {
		expires = floatOr(data[expiresField], 0)
	}
	return map[string]any{
		"access_token": token, "refresh_token": credential, "expires_at": expires,
	}, nil
}

// StoreKey 把 token 响应落库为 OAuth ApiKey（替换同 provider+profile 的旧 key）。
func StoreKey(db *gorm.DB, providerID int, profileID string, tokens map[string]any) (*models.ApiKey, error) {
	access := str(tokens["access_token"])
	if access == "" {
		return nil, fmt.Errorf("token endpoint returned no access_token")
	}
	providerID, err := EnsureProvider(db, providerID, profileID)
	if err != nil {
		return nil, err
	}
	var old []models.ApiKey
	if err := db.Where("provider_id = ? AND oauth_profile = ?", providerID, profileID).Find(&old).Error; err != nil {
		return nil, err
	}
	for i := range old {
		_ = db.Delete(&old[i]).Error
	}
	encAccess, err := crypto.EncryptValue(access)
	if err != nil {
		return nil, err
	}
	encRefresh := ""
	if refresh := str(tokens["refresh_token"]); refresh != "" {
		encRefresh, err = crypto.EncryptValue(refresh)
		if err != nil {
			return nil, err
		}
	}
	expiresAt := int64(floatOr(tokens["expires_at"], 0))
	if expiresAt <= 0 {
		expiresAt = time.Now().Unix() + int64(floatOr(tokens["expires_in"], 3600))
	}
	key := models.ApiKey{
		ProviderID: providerID, KeyValue: encAccess, Alias: "OAuth-" + profileID,
		Weight: 1, Status: "active", OAuthProfile: profileID,
		OAuthRefresh: encRefresh, OAuthExpiresAt: expiresAt,
	}
	if err := db.Create(&key).Error; err != nil {
		return nil, err
	}
	return &key, nil
}

// EnsureProvider 复用 auth_type=profile 的 provider，否则按 profile.upstream 建档。
func EnsureProvider(db *gorm.DB, providerID int, profileID string) (int, error) {
	if providerID > 0 {
		return providerID, nil
	}
	var found models.Provider
	if err := db.Where("auth_type = ?", profileID).Order("id ASC").First(&found).Error; err == nil {
		return found.ID, nil
	}
	profile := GetProfile(profileID)
	upstream := Profile{}
	protocols := []string{"openai"}
	if profile != nil {
		upstream = profile.object("upstream")
		if list, ok := upstream["protocols"].([]any); ok && len(list) > 0 {
			protocols = nil
			for _, v := range list {
				if s, ok := v.(string); ok {
					protocols = append(protocols, s)
				}
			}
		}
	}
	p := models.Provider{
		Name: profile.str("label") + " (OAuth)", AuthType: profileID,
		Protocol: first(protocols, "openai"), BaseURL: upstream.str("api_base"),
		Description: "OAuth login via account center (" + profileID + ")", IsActive: true,
	}
	if p.Name == " (OAuth)" {
		p.Name = profileID + " (OAuth)"
	}
	if err := db.Create(&p).Error; err != nil {
		return 0, err
	}
	return p.ID, nil
}

// RefreshForProfile 按 profile 的 refresh_style 刷新 token。
func RefreshForProfile(profile Profile, refreshToken string) (map[string]any, error) {
	style := profile.str("refresh_style")
	if style == "" {
		if profile.str("token_request_style") == "json" {
			style = "json"
		} else {
			style = "form"
		}
	}
	rawURL := profile.str("refresh_url")
	if rawURL == "" {
		rawURL = profile.str("token_url")
	}
	switch style {
	case "header":
		ua := profile.str("user_agent")
		if ua == "" {
			ua = "CodeBuddy CLI"
		}
		data, err := postJSON(rawURL, map[string]any{}, map[string]string{
			"User-Agent": ua, "X-Requested-With": "XMLHttpRequest",
			"X-Domain": "copilot.tencent.com", "X-Refresh-Token": refreshToken,
			"X-Auth-Refresh-Source": "plugin", "X-Product": "SaaS",
		})
		if err != nil {
			return nil, err
		}
		if intOr(data["code"], -1) != 0 {
			return nil, fmt.Errorf("Refresh returned no token: %v", str(data["msg"]))
		}
		inner, _ := data["data"].(map[string]any)
		access := str(inner["accessToken"])
		if access == "" {
			return nil, fmt.Errorf("Refresh returned no token")
		}
		newRefresh := str(inner["refreshToken"])
		if newRefresh == "" {
			newRefresh = refreshToken
		}
		return map[string]any{
			"access_token": access, "refresh_token": newRefresh,
			"expires_in": intOr(inner["expiresIn"], 3600),
		}, nil
	case "form":
		headers := map[string]string{
			"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json",
		}
		for k, v := range headersOf(profile, "refresh_headers") {
			headers[k] = v
		}
		return postForm(rawURL, encodeValues(map[string]string{
			"grant_type": "refresh_token", "refresh_token": refreshToken,
			"client_id": profile.str("client_id"),
		}), headers)
	default:
		return postJSON(rawURL, map[string]any{
			"grant_type": "refresh_token", "refresh_token": refreshToken,
			"client_id": profile.str("client_id"),
		}, nil)
	}
}

// EnsureFreshToken 刷新 OAuth key；CLI 平台复用 localcli 的刷新逻辑。
func EnsureFreshToken(db *gorm.DB, key *models.ApiKey, force bool) error {
	profileID := key.OAuthProfile
	if profileID == "" {
		return nil
	}
	if _, ok := localcli.Get(profileID); ok {
		return localcli.RefreshToken(db, key)
	}
	refresh := ""
	if key.OAuthRefresh != "" {
		plain, err := crypto.DecryptValue(key.OAuthRefresh)
		if err == nil {
			var blob map[string]any
			if json.Unmarshal([]byte(plain), &blob) == nil && str(blob["refresh_token"]) != "" {
				refresh = str(blob["refresh_token"])
			} else {
				refresh = plain
			}
		}
	}
	if refresh == "" {
		return nil
	}
	if !force && key.OAuthExpiresAt > time.Now().Unix()+120 {
		return nil
	}
	profile := GetProfile(profileID)
	if profile == nil {
		return fmt.Errorf("Unknown OAuth profile: %s", profileID)
	}
	tokens, err := RefreshForProfile(profile, refresh)
	if err != nil {
		return err
	}
	access := firstString(tokens, "access_token", "accessToken")
	if access == "" {
		return fmt.Errorf("refresh response has no access_token")
	}
	enc, err := crypto.EncryptValue(access)
	if err != nil {
		return err
	}
	key.KeyValue = enc
	if next := firstString(tokens, "refresh_token", "refreshToken"); next != "" && next != refresh {
		encRefresh, err := crypto.EncryptValue(next)
		if err != nil {
			return err
		}
		key.OAuthRefresh = encRefresh
	}
	key.OAuthExpiresAt = time.Now().Unix() + int64(floatOr(tokens["expires_in"], 3600))
	key.Status = "active"
	key.LastError = nil
	key.FailCount = 0
	key.CooldownUntil = 0
	key.LastFailureKind = ""
	return db.Save(key).Error
}

func firstString(data map[string]any, names ...string) string {
	for _, n := range names {
		if s, ok := data[n].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func encodeParams(m map[string]string) string {
	values := url.Values{}
	for k, v := range m {
		values.Set(k, v)
	}
	return values.Encode()
}

func encodeValues(m map[string]string) url.Values {
	values := url.Values{}
	for k, v := range m {
		values.Set(k, v)
	}
	return values
}

func encodeValuesAny(m map[string]any) url.Values {
	values := url.Values{}
	for k, v := range m {
		if s, ok := v.(string); ok {
			values.Set(k, s)
		} else if v != nil {
			values.Set(k, fmt.Sprint(v))
		}
	}
	return values
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func intOr(v any, def int) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		if n, err := strconv.Atoi(x); err == nil {
			return n
		}
	}
	return def
}

func floatOr(v any, def float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	}
	return def
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func first(list []string, def string) string {
	if len(list) > 0 && list[0] != "" {
		return list[0]
	}
	return def
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
