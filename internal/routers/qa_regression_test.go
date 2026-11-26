package routers

import (
	"net/http"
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

func setupQARouter(t *testing.T) (*gin.Engine, *gorm.DB, int, int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	config.DATA_DIR = t.TempDir()
	settings.Init(filepath.Join(config.DATA_DIR, "app_settings.json"))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Provider{}, &models.ApiKey{}, &models.ModelRow{},
		&models.Strategy{}, &models.StrategyRule{}, &models.ScheduledTask{}, &models.ScheduledTaskRun{}); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	RegisterApiKeys(r, db)
	RegisterAccounts(r, db)
	return r, db, 0, 0
}

func TestKeyTestAPIPrefixAlias(t *testing.T) {
	r, db := func() (*gin.Engine, *gorm.DB) {
		r, db, _, _ := setupQARouter(t)
		return r, db
	}()
	provider := models.Provider{Name: "QA", Protocol: "openai", BaseURL: "http://127.0.0.1:1", AuthType: "api_key", IsActive: true}
	_ = db.Create(&provider).Error
	enc, _ := crypto.EncryptValue("sk-test")
	key := models.ApiKey{ProviderID: provider.ID, KeyValue: enc, Alias: "k", Status: "active"}
	_ = db.Create(&key).Error

	for _, path := range []string{
		"/api/api-keys/" + strconv.Itoa(key.ID) + "/test",
		"/api/providers/" + strconv.Itoa(provider.ID) + "/keys/test-all",
	} {
		w := doJSONRequest(r, http.MethodPost, path, "{}")
		if w.Code != http.StatusOK {
			t.Fatalf("%s -> %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestStrategyTestEndpointsRegistered(t *testing.T) {
	_, db, _, _ := setupQARouter(t)
	s := models.Strategy{Name: "qa-strategy", IsActive: true, Timeout: 5}
	_ = db.Create(&s).Error
	r := gin.New()
	RegisterStrategies(r, db)
	for _, path := range []string{
		"/api/strategies/" + strconv.Itoa(s.ID) + "/test-rules",
		"/api/strategies/" + strconv.Itoa(s.ID) + "/test",
	} {
		w := doJSONRequest(r, http.MethodPost, path, "{}")
		if w.Code != http.StatusOK {
			t.Fatalf("%s -> %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestAccountLoginEndpoints(t *testing.T) {
	r, _, _, _ := setupQARouter(t)
	for _, platform := range []string{"claude", "codex", "github-copilot"} {
		w := doJSONRequest(r, http.MethodPost, "/api/accounts/"+platform+"/login", "{}")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "session_id") {
			t.Fatalf("%s login -> %d %s", platform, w.Code, w.Body.String())
		}
	}
}
