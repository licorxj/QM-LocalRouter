package routers

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/settings"
)

func TestSelfOAuthServer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	config.DATA_DIR = t.TempDir()
	settings.Init(filepath.Join(config.DATA_DIR, "app_settings.json"))
	r := gin.New()
	RegisterOAuth(r, nil)

	w := doJSONRequest(r, http.MethodPost, "/api/auth/credentials",
		`{"username":"admin","password":"secret"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("credentials status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodGet, "/api/auth/status", "")
	if !strings.Contains(w.Body.String(), `"configured":true`) {
		t.Fatalf("status body=%s", w.Body.String())
	}
	w = doJSONRequest(r, http.MethodPost, "/api/auth/login", `{"username":"admin","password":"secret"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "access_token") {
		t.Fatalf("login status=%d body=%s", w.Code, w.Body.String())
	}

	verifier := "verifier-0123456789-abcdefghijklmnopqrstuvwxyz"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	redirect := "http://127.0.0.1:54321/callback"
	authURL := "/oauth/authorize?response_type=code&client_id=test-client&redirect_uri=" +
		url.QueryEscape(redirect) + "&state=xyz&code_challenge=" + url.QueryEscape(challenge) +
		"&code_challenge_method=S256"
	w = doJSONRequest(r, http.MethodGet, authURL, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `name="state" value="xyz"`) {
		t.Fatalf("authorize page status=%d body=%s", w.Code, w.Body.String())
	}

	form := url.Values{
		"client_id": {"test-client"}, "redirect_uri": {redirect}, "state": {"xyz"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"username": {"admin"}, "password": {"secret"},
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("authorize submit status=%d body=%s", w.Code, w.Body.String())
	}
	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	code := location.Query().Get("code")
	if code == "" || location.Query().Get("state") != "xyz" {
		t.Fatalf("location=%s", location.String())
	}

	tokenBody, _ := json.Marshal(map[string]string{
		"grant_type": "authorization_code", "code": code,
		"redirect_uri": redirect, "code_verifier": verifier,
	})
	w = doJSONRequest(r, http.MethodPost, "/oauth/token", string(tokenBody))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "access_token") {
		t.Fatalf("token status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodPost, "/oauth/token", string(tokenBody))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_grant") {
		t.Fatalf("replay status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestSelfOAuthRejectsNonLoopbackRedirect(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterOAuth(r, nil)
	w := doJSONRequest(r, http.MethodGet,
		"/oauth/authorize?response_type=code&redirect_uri=https://evil.example/cb", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
