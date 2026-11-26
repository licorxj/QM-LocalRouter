// oauth.go 对应 Python routers/oauth_flow.py + routers/oauth_login.py。
//
// 两部分：① 平台 OAuth 登录（start/callback/status/profiles/refresh）；
// ② LocalRouter 自身的 OAuth 2.0 授权服务器（/oauth/authorize + /oauth/token），
// 供不能静态配置 key 的第三方客户端通过本机 loopback 回调取 JWT。
package routers

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/browserauth"
	"github.com/licorxj/localrouter/internal/localcli"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/oauth"
)

const oauthSuccessPage = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>LocalRouter</title>
<style>body{margin:0;height:100vh;display:flex;align-items:center;justify-content:center;background:#0b1220;
color:#e2e8f0;font-family:system-ui,sans-serif}.c{text-align:center}</style></head>
<body><div class="c"><h2>✓ 授权成功</h2><p>令牌已保存到 LocalRouter，可关闭此窗口</p></div></body></html>`

func oauthFailurePage(errMsg string) string {
	return fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>LocalRouter</title>
<style>body{margin:0;height:100vh;display:flex;align-items:center;justify-content:center;background:#0b1220;
color:#fca5a5;font-family:system-ui,sans-serif}.c{text-align:center}</style></head>
<body><div class="c"><h2>授权失败</h2><p>%s</p></div></body></html>`, html.EscapeString(errMsg))
}

// RegisterOAuth 注册平台 OAuth 与自身授权服务器端点。
func RegisterOAuth(r *gin.Engine, db *gorm.DB) {
	r.POST("/api/oauth/start", func(c *gin.Context) {
		var in struct {
			ProviderID int    `json:"provider_id"`
			ProfileID  string `json:"profile_id"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		var provider models.Provider
		if err := db.First(&provider, in.ProviderID).Error; err != nil {
			apiError(c, http.StatusNotFound, "Provider not found")
			return
		}
		profileID := in.ProfileID
		if profileID == "" {
			profileID = provider.AuthType
		}
		if profileID == "" || profileID == "api_key" {
			apiError(c, http.StatusBadRequest, "This provider is not configured for OAuth login (auth_type is 'api_key')")
			return
		}
		if platform, ok := localcli.Get(profileID); ok {
			if profileID != "cline" {
				apiError(c, http.StatusBadRequest, fmt.Sprintf("CLI platform '%s' 的浏览器授权请用 /api/cli/browser-start", profileID))
				return
			}
			flow := localcli.StartClineSession(in.ProviderID)
			flow["profile_id"] = profileID
			flow["label"] = platform.Label
			c.JSON(http.StatusOK, flow)
			return
		}
		profile := oauth.GetProfile(profileID)
		if profile == nil {
			apiError(c, http.StatusBadRequest, "Unknown OAuth profile: "+profileID)
			return
		}
		flow, err := oauth.StartSession(in.ProviderID, profileID)
		if err != nil {
			apiError(c, http.StatusBadRequest, err.Error())
			return
		}
		flow["profile_id"] = profileID
		flow["label"], _ = profile["label"].(string)
		c.JSON(http.StatusOK, flow)
	})

	r.GET("/api/oauth/callback/:session_id", func(c *gin.Context) {
		id := c.Param("session_id")
		session, ok := oauth.GetSession(id)
		if !ok {
			c.Data(http.StatusGone, "text/html; charset=utf-8", []byte(oauthFailurePage("会话已过期，请重新发起登录")))
			return
		}
		if errMsg := c.Query("error"); errMsg != "" {
			oauth.FailSession(id, errMsg)
			c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(oauthFailurePage(errMsg)))
			return
		}
		if c.Query("state") != session.State || c.Query("code") == "" {
			oauth.FailSession(id, "state mismatch")
			c.Data(http.StatusBadRequest, "text/html; charset=utf-8", []byte(oauthFailurePage("state 校验失败")))
			return
		}
		profile := oauth.GetProfile(session.ProfileID)
		if profile == nil {
			oauth.FailSession(id, "unknown profile")
			c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(oauthFailurePage("unknown profile")))
			return
		}
		tokens, err := oauth.ExchangeCode(profile, c.Query("code"), session)
		if err == nil {
			_, err = oauth.StoreKey(db, session.ProviderID, session.ProfileID, tokens)
		}
		if err != nil {
			oauth.FailSession(id, err.Error())
			c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(oauthFailurePage(err.Error())))
			return
		}
		oauth.CompleteSession(id, 0)
		var key models.ApiKey
		if db.Where("provider_id = ? AND oauth_profile = ?", session.ProviderID, session.ProfileID).
			Order("id DESC").First(&key).Error == nil {
			oauth.CompleteSession(id, key.ID)
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(oauthSuccessPage))
	})

	r.GET("/api/oauth/status/:session_id", func(c *gin.Context) {
		id := c.Param("session_id")
		session, ok := oauth.GetSession(id)
		if !ok {
			cli, exists := localcli.GetSession(id)
			if !exists {
				c.JSON(http.StatusOK, gin.H{"status": "expired"})
				return
			}
			if cli.Flow == "cli-zcode" {
				c.JSON(http.StatusOK, localcli.PollZCodeSession(db, id))
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"status": cli.Status, "key_id": cli.KeyID, "error": cli.Error,
			})
			return
		}
		if (session.Flow == "device" || session.Flow == "codebuddy") && session.Status == "pending" {
			result, err := oauth.PollDeviceSession(db, id)
			if err != nil {
				result = gin.H{"status": "failed", "error": err.Error()}
			}
			result["user_code"] = session.UserCode
			result["verification_uri"] = session.VerificationURI
			c.JSON(http.StatusOK, result)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"status": session.Status, "key_id": session.KeyID, "error": session.Error,
			"user_code": session.UserCode, "verification_uri": session.VerificationURI,
		})
	})

	r.GET("/api/oauth/profiles", func(c *gin.Context) {
		c.JSON(http.StatusOK, oauth.LoadProfiles())
	})

	r.POST("/api/oauth/refresh/:key_id", func(c *gin.Context) {
		keyID, err := strconv.Atoi(c.Param("key_id"))
		if err != nil {
			apiError(c, http.StatusBadRequest, "invalid key_id")
			return
		}
		var key models.ApiKey
		if err := db.First(&key, keyID).Error; err != nil || key.OAuthProfile == "" {
			apiError(c, http.StatusNotFound, "OAuth key not found")
			return
		}
		if err := oauth.EnsureFreshToken(db, &key, true); err != nil {
			apiError(c, http.StatusBadGateway, err.Error())
			return
		}
		c.JSON(http.StatusOK, keyToOut(&key))
	})

	registerSelfOAuth(r)
}

// ---------------------------------------------------------------- 自身授权服务器

type authCodeRecord struct {
	ClientID    string
	RedirectURI string
	Challenge   string
	Method      string
	Expires     time.Time
}

var (
	authCodesMu sync.Mutex
	authCodes   = map[string]authCodeRecord{}
)

const authCodeTTL = 10 * time.Minute

func popExpiredCodes() {
	now := time.Now()
	for k, v := range authCodes {
		if now.After(v.Expires) {
			delete(authCodes, k)
		}
	}
}

func randomCode(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

var loopbackHosts = map[string]bool{
	"localhost": true, "127.0.0.1": true, "::1": true, "[::1]": true,
}

func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	return loopbackHosts[host] || strings.HasSuffix(host, ".localhost")
}

const authPageStyle = `body{margin:0;height:100vh;display:flex;align-items:center;justify-content:center;
background:#0b1220;font-family:system-ui,'Segoe UI',sans-serif;color:#e2e8f0}
.card{width:320px;padding:32px;border-radius:14px;background:#111a2e;box-shadow:0 8px 30px rgba(0,0,0,.4)}
h2{margin:0 0 4px;font-size:20px}p{margin:0 0 18px;font-size:12px;color:#7d8db1}
input{width:100%;box-sizing:border-box;margin-bottom:12px;padding:10px 12px;border-radius:8px;
border:1px solid #27354f;background:#0b1220;color:#e2e8f0;font-size:14px}
button{width:100%;padding:10px;border:0;border-radius:8px;background:#0ea5e9;color:#fff;font-size:14px;font-weight:600;cursor:pointer}
.err{background:#3b1220;border:1px solid #7f1d1d;color:#fca5a5;padding:8px 10px;border-radius:8px;font-size:12px;margin-bottom:12px}`

func authPage(fields map[string]string, errMsg string) string {
	var hidden strings.Builder
	for k, v := range fields {
		hidden.WriteString(fmt.Sprintf(`<input type="hidden" name="%s" value="%s">`, html.EscapeString(k), html.EscapeString(v)))
	}
	errHTML := ""
	if errMsg != "" {
		errHTML = `<div class="err">` + html.EscapeString(errMsg) + `</div>`
	}
	return fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>LocalRouter 登录</title>
<style>%s</style></head><body><div class="card"><h2>LocalRouter</h2><p>浏览器登录授权 · Browser Login</p>
%s<form method="post" action="/oauth/authorize">%s
<input name="username" placeholder="用户名 / Username" autocomplete="username" autofocus>
<input name="password" type="password" placeholder="密码 / Password" autocomplete="current-password">
<button type="submit">登录并授权</button></form></div></body></html>`, authPageStyle, errHTML, hidden.String())
}

func authErrorPage(msg string) string {
	return fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>LocalRouter</title>
<style>%s</style></head><body><div class="card"><h2>授权失败</h2><p>%s</p></div></body></html>`,
		authPageStyle, html.EscapeString(msg))
}

func registerSelfOAuth(r *gin.Engine) {
	r.GET("/api/auth/status", func(c *gin.Context) {
		username, configured := browserauth.AdminCredentials()
		c.JSON(http.StatusOK, gin.H{"configured": configured, "username": usernameIf(configured, username)})
	})

	r.POST("/api/auth/credentials", func(c *gin.Context) {
		var in struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		_ = c.ShouldBindJSON(&in)
		if len(in.Password) < 4 {
			apiError(c, http.StatusBadRequest, "Password must be at least 4 characters")
			return
		}
		browserauth.SetAdminCredentials(in.Username, in.Password)
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	r.POST("/api/auth/login", func(c *gin.Context) {
		var in struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		_ = c.ShouldBindJSON(&in)
		if !browserauth.VerifyAdminLogin(in.Username, in.Password) {
			apiError(c, http.StatusUnauthorized, "Invalid username or password")
			return
		}
		token, ttl := browserauth.MintAccessToken(in.Username, 0)
		c.JSON(http.StatusOK, gin.H{"access_token": token, "token_type": "bearer", "expires_in": ttl})
	})

	r.GET("/oauth/authorize", func(c *gin.Context) {
		popExpiredCodes()
		if c.Query("response_type") != "code" {
			c.Data(http.StatusBadRequest, "text/html; charset=utf-8", []byte(authErrorPage("response_type must be 'code'")))
			return
		}
		redirect := c.Query("redirect_uri")
		if !validRedirect(redirect) {
			c.Data(http.StatusBadRequest, "text/html; charset=utf-8", []byte(authErrorPage("redirect_uri 必须是本机回环地址（localhost / 127.0.0.1）")))
			return
		}
		method := c.Query("code_challenge_method")
		if method != "" && method != "S256" && method != "plain" {
			c.Data(http.StatusBadRequest, "text/html; charset=utf-8", []byte(authErrorPage("code_challenge_method 仅支持 S256 / plain")))
			return
		}
		if !browserauth.IsLoginConfigured() {
			c.Data(http.StatusBadRequest, "text/html; charset=utf-8", []byte(authErrorPage("尚未设置登录密码，请在 系统设置 → 端点设置 中配置")))
			return
		}
		challenge := c.Query("code_challenge")
		if method == "" && challenge != "" {
			method = "S256"
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(authPage(map[string]string{
			"client_id": c.Query("client_id"), "redirect_uri": redirect,
			"state": c.Query("state"), "code_challenge": challenge,
			"code_challenge_method": method,
		}, "")))
	})

	r.POST("/oauth/authorize", func(c *gin.Context) {
		popExpiredCodes()
		form := map[string]string{}
		for _, k := range []string{"client_id", "redirect_uri", "state", "code_challenge", "code_challenge_method", "username", "password"} {
			form[k] = c.PostForm(k)
		}
		if !validRedirect(form["redirect_uri"]) {
			c.Data(http.StatusBadRequest, "text/html; charset=utf-8", []byte(authErrorPage("redirect_uri 无效")))
			return
		}
		if !browserauth.IsLoginConfigured() {
			c.Data(http.StatusBadRequest, "text/html; charset=utf-8", []byte(authErrorPage("尚未设置登录密码，请在系统设置中配置")))
			return
		}
		if !browserauth.VerifyAdminLogin(form["username"], form["password"]) {
			c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(authPage(form, "用户名或密码错误 / Invalid credentials")))
			return
		}
		method := form["code_challenge_method"]
		if method == "" && form["code_challenge"] != "" {
			method = "S256"
		}
		code := randomCode(32)
		authCodesMu.Lock()
		authCodes[code] = authCodeRecord{
			ClientID: form["client_id"], RedirectURI: form["redirect_uri"],
			Challenge: form["code_challenge"], Method: method,
			Expires: time.Now().Add(authCodeTTL),
		}
		authCodesMu.Unlock()
		sep := "?"
		if strings.Contains(form["redirect_uri"], "?") {
			sep = "&"
		}
		location := form["redirect_uri"] + sep + "code=" + url.QueryEscape(code)
		if form["state"] != "" {
			location += "&state=" + url.QueryEscape(form["state"])
		}
		c.Redirect(http.StatusFound, location)
	})

	r.POST("/oauth/token", func(c *gin.Context) {
		popExpiredCodes()
		body := map[string]string{}
		if strings.Contains(c.GetHeader("Content-Type"), "application/json") {
			var jsonBody map[string]any
			if err := c.ShouldBindJSON(&jsonBody); err != nil {
				oauthTokenError(c, "invalid_request", "")
				return
			}
			for k, v := range jsonBody {
				body[k] = fmt.Sprint(v)
			}
		} else {
			for _, k := range []string{"grant_type", "code", "redirect_uri", "code_verifier"} {
				body[k] = c.PostForm(k)
			}
		}
		if body["grant_type"] != "authorization_code" {
			oauthTokenError(c, "unsupported_grant_type", "")
			return
		}
		authCodesMu.Lock()
		record, ok := authCodes[body["code"]]
		delete(authCodes, body["code"]) // 单次使用
		authCodesMu.Unlock()
		if !ok {
			oauthTokenError(c, "invalid_grant", "code is invalid or expired")
			return
		}
		if record.RedirectURI != body["redirect_uri"] {
			oauthTokenError(c, "invalid_grant", "redirect_uri mismatch")
			return
		}
		if record.Challenge != "" {
			if record.Method == "S256" {
				sum := sha256.Sum256([]byte(body["code_verifier"]))
				calc := base64.RawURLEncoding.EncodeToString(sum[:])
				if subtle.ConstantTimeCompare([]byte(calc), []byte(record.Challenge)) != 1 {
					oauthTokenError(c, "invalid_grant", "PKCE verification failed")
					return
				}
			} else if body["code_verifier"] != record.Challenge {
				oauthTokenError(c, "invalid_grant", "PKCE verification failed")
				return
			}
		}
		token, ttl := browserauth.MintAccessToken("admin", 0)
		c.JSON(http.StatusOK, gin.H{"access_token": token, "token_type": "bearer", "expires_in": ttl})
	})
}

func oauthTokenError(c *gin.Context, code, description string) {
	payload := gin.H{"error": code}
	if description != "" {
		payload["error_description"] = description
	}
	c.JSON(http.StatusBadRequest, payload)
}

func usernameIf(configured bool, username string) string {
	if !configured {
		return ""
	}
	return username
}
