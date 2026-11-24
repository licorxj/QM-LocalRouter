package routers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/localcli"
	"github.com/licorxj/localrouter/internal/models"
)

func testAccountsRouter(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	config.DATA_DIR = t.TempDir()
	config.ENCRYPTION_KEY = ""
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Provider{}, &models.ApiKey{}, &models.ModelRow{}); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	RegisterAccounts(r, db)
	RegisterCLIImport(r, db)
	return r, db
}

func doJSONRequest(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestAccountsAndCLIImportEndpoints(t *testing.T) {
	r, db := testAccountsRouter(t)

	w := doJSONRequest(r, http.MethodGet, "/api/accounts/platforms", "")
	if w.Code != http.StatusOK {
		t.Fatalf("platforms status=%d body=%s", w.Code, w.Body.String())
	}
	var catalog map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	items, _ := catalog["platforms"].([]any)
	if len(items) != 25 {
		t.Fatalf("platforms=%d", len(items))
	}

	w = doJSONRequest(r, http.MethodGet, "/api/accounts", "")
	if w.Code != http.StatusOK {
		t.Fatalf("accounts status=%d body=%s", w.Code, w.Body.String())
	}

	w = doJSONRequest(r, http.MethodPost, "/api/cli/import",
		`{"platform":"cline","token":"fake-workos-jwt"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("import status=%d body=%s", w.Code, w.Body.String())
	}
	var keyOut map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &keyOut)
	if keyOut["oauth_profile"] != "cline" {
		t.Fatalf("keyOut=%v", keyOut)
	}
	var key models.ApiKey
	if err := db.Where("oauth_profile = ?", "cline").First(&key).Error; err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.DecryptValue(key.KeyValue)
	if err != nil || plain != "fake-workos-jwt" {
		t.Fatalf("plain=%q err=%v", plain, err)
	}

	w = doJSONRequest(r, http.MethodGet, "/api/accounts", "")
	var snapshot map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &snapshot)
	accountsList, _ := snapshot["accounts"].([]any)
	if len(accountsList) != 1 {
		t.Fatalf("accounts=%v", accountsList)
	}
	card := accountsList[0].(map[string]any)
	if card["platform"] != "cline" || card["platform_label"] != "Cline" {
		t.Fatalf("card=%v", card)
	}

	providerID, err := localcli.EnsureProvider(db, "trae", 0)
	if err != nil {
		t.Fatal(err)
	}
	staticKey, err := localcli.StoreKey(db, providerID, "trae", map[string]any{"access_token": "static"}, "")
	if err != nil {
		t.Fatal(err)
	}
	w = doJSONRequest(r, http.MethodPost,
		"/api/accounts/"+strconv.Itoa(staticKey.ID)+"/refresh", "{}")
	if w.Code != http.StatusOK {
		t.Fatalf("refresh status=%d body=%s", w.Code, w.Body.String())
	}

	w = doJSONRequest(r, http.MethodPost, "/api/cli/browser-start",
		`{"platform":"cline","provider_id":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("browser-start status=%d body=%s", w.Code, w.Body.String())
	}
	var session map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &session)
	sid, _ := session["session_id"].(string)
	if sid == "" {
		t.Fatalf("session=%v", session)
	}
	w = doJSONRequest(r, http.MethodGet, "/api/cli/status/"+sid, "")
	if !bytes.Contains(w.Body.Bytes(), []byte(`"pending"`)) {
		t.Fatalf("status body=%s", w.Body.String())
	}

	embedded := base64.StdEncoding.EncodeToString([]byte(
		`{"accessToken":"from-browser","refreshToken":"r2"} trailing`))
	w = doJSONRequest(r, http.MethodGet,
		"/api/cli/callback/"+sid+"?code="+embedded, "")
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("授权成功")) {
		t.Fatalf("callback status=%d body=%s", w.Code, w.Body.String())
	}
	var browserKey models.ApiKey
	if err := db.Where("oauth_profile = ?", "cline").First(&browserKey).Error; err != nil {
		t.Fatal(err)
	}
	plain, _ = crypto.DecryptValue(browserKey.KeyValue)
	if plain != "from-browser" {
		t.Fatalf("browser token=%q", plain)
	}

	w = doJSONRequest(r, http.MethodPost, "/api/cli/import",
		`{"platform":"zcode","token":"fake-zcode-jwt"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("zcode import status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodPost, "/api/cli/zcode/models",
		`{"provider_id":0,"sync":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("zcode models status=%d body=%s", w.Code, w.Body.String())
	}
	var modelCount int64
	db.Model(&models.ModelRow{}).Count(&modelCount)
	if modelCount != 2 {
		t.Fatalf("modelCount=%d", modelCount)
	}
}
