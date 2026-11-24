package oauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/models"
)

func TestProfilesAndAuthCodeSession(t *testing.T) {
	config.DATA_DIR = t.TempDir()
	ids := ProfileIDs()
	if len(ids) < 8 {
		t.Fatalf("profiles=%v", ids)
	}
	found := false
	for _, id := range ids {
		if id == "claude" {
			found = true
		}
	}
	if !found {
		t.Fatalf("claude profile missing: %v", ids)
	}

	session, err := StartSession(7, "claude")
	if err != nil {
		t.Fatal(err)
	}
	authorizeURL, _ := session["authorize_url"].(string)
	for _, part := range []string{"response_type=code", "code_challenge=", "code_challenge_method=S256", "state="} {
		if !strings.Contains(authorizeURL, part) {
			t.Fatalf("authorize_url=%s missing %s", authorizeURL, part)
		}
	}
	sid, _ := session["session_id"].(string)
	s, ok := GetSession(sid)
	if !ok || s.Flow != "authorization_code" || s.Verifier == "" {
		t.Fatalf("session=%+v", s)
	}
	if _, err := StartSession(7, "kimi-coding"); err == nil {
		t.Fatal("kimi-coding without client_id should fail")
	}
}

func TestDeviceFlowPollAndStore(t *testing.T) {
	config.DATA_DIR = t.TempDir()
	attempt := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/device":
			_, _ = w.Write([]byte(`{"device_code":"dc-1","user_code":"ABCD","verification_uri":"https://example.com/verify","interval":0}`))
		case "/token":
			attempt++
			_ = r.ParseForm()
			if r.Form.Get("device_code") != "dc-1" {
				t.Errorf("device_code=%q", r.Form.Get("device_code"))
			}
			if attempt == 1 {
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"device-token","refresh_token":"device-refresh","expires_in":3600}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	profile := map[string]any{
		"label": "测试设备流", "flow": "device",
		"client_id": "test-client", "device_code_url": srv.URL + "/device",
		"token_url":          srv.URL + "/token",
		"device_code_params": map[string]string{"client_id": "test-client"},
		"device_grant":       "urn:ietf:params:oauth:grant-type:device_code",
		"poll_interval":      0,
	}
	raw, _ := json.Marshal(map[string]any{"test-device": profile})
	if err := os.WriteFile(filepath.Join(config.DATA_DIR, "oauth_profiles.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if GetProfile("test-device") == nil {
		t.Fatal("user profile not loaded")
	}

	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Provider{}, &models.ApiKey{}); err != nil {
		t.Fatal(err)
	}
	flow, err := StartSession(0, "test-device")
	if err != nil {
		t.Fatal(err)
	}
	sid, _ := flow["session_id"].(string)
	if flow["user_code"] != "ABCD" {
		t.Fatalf("flow=%v", flow)
	}

	first, err := PollDeviceSession(db, sid)
	if err != nil {
		t.Fatal(err)
	}
	if first["status"] != "pending" {
		t.Fatalf("first=%v", first)
	}
	second, err := PollDeviceSession(db, sid)
	if err != nil {
		t.Fatal(err)
	}
	if second["status"] != "success" {
		t.Fatalf("second=%v", second)
	}
	var key models.ApiKey
	if err := db.Where("oauth_profile = ?", "test-device").First(&key).Error; err != nil {
		t.Fatal(err)
	}
	if key.OAuthProfile != "test-device" || key.Alias != "OAuth-test-device" {
		t.Fatalf("key=%+v", key)
	}
}
