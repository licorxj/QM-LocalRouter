package routers

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/settings"
)

func setupMultiRouter(t *testing.T) (*gin.Engine, int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	config.DATA_DIR = t.TempDir()
	settings.Init(filepath.Join(config.DATA_DIR, "app_settings.json"))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.Header.Get("Content-Type"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n\ndata: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte(`{"id":"c1","choices":[{"message":{"role":"assistant","content":"OK"}}]}`))
	}))
	t.Cleanup(upstream.Close)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Provider{}, &models.ModelRow{}, &models.ApiKey{},
		&models.Strategy{}, &models.StrategyRule{}, &models.RotationState{}); err != nil {
		t.Fatal(err)
	}
	provider := models.Provider{Name: "MultiTest", Protocol: "openai", BaseURL: upstream.URL, AuthType: "api_key", IsActive: true}
	_ = db.Create(&provider).Error
	model := models.ModelRow{ProviderID: provider.ID, ModelID: "chat-model", ModelType: "text", IsActive: true}
	_ = db.Create(&model).Error
	enc, _ := crypto.EncryptValue("upstream-key")
	_ = db.Create(&models.ApiKey{ProviderID: provider.ID, KeyValue: enc, Alias: "k", Status: "active", Weight: 1}).Error
	strategy := models.Strategy{Name: "s1", IsActive: true, Timeout: 120}
	_ = db.Create(&strategy).Error
	_ = db.Create(&models.StrategyRule{StrategyID: strategy.ID, ProviderID: provider.ID, ModelID: model.ID, IsActive: true}).Error

	r := gin.New()
	RegisterProxy(r, db)
	return r, provider.ID
}

func TestMultiChatEndpoint(t *testing.T) {
	r, providerID := setupMultiRouter(t)
	body := `{"targets":[{"strategy":"s1"},{"provider_id":` + strconv.Itoa(providerID) +
		`,` + `"model_id":"chat-model"},{"bogus":1}],` +
		`"messages":[{"role":"user","content":"hi"}],"options":{"temperature":0.3}}`
	w := doJSONRequest(r, http.MethodPost, "/v1/multi/chat/completions", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	for _, part := range []string{`"target":"s1"`, `"content":"OK"`, `"target":"MultiTest/chat-model"`, `"success":false`} {
		if !strings.Contains(w.Body.String(), part) {
			t.Fatalf("body=%s missing %s", w.Body.String(), part)
		}
	}
}

func TestMultiStreamEndpoint(t *testing.T) {
	r, providerID := setupMultiRouter(t)
	body := `{"targets":[{"provider_id":` + strconv.Itoa(providerID) + `,"model_id":"chat-model"}],` +
		`"messages":[{"role":"user","content":"hi"}]}`
	w := doJSONRequest(r, http.MethodPost, "/v1/multi/stream/chat/completions", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "target: MultiTest/chat-model") || !strings.Contains(w.Body.String(), "OK") {
		t.Fatalf("body=%s", w.Body.String())
	}
}
