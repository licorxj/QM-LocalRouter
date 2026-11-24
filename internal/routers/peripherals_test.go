package routers

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/settings"
)

func TestPeripheralEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	config.DATA_DIR = t.TempDir()
	settings.Init(filepath.Join(config.DATA_DIR, "app_settings.json"))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.AutoMigrate(&models.Provider{}, &models.RequestLog{}, &models.ApiKey{})

	r := gin.New()
	RegisterProviders(r, db)
	RegisterPeripherals(r, db)

	checks := []struct {
		path string
		want string
	}{
		{"/api/providers/supported", `"id"`},
		{"/api/providers/hot-providers", `"`},
		{"/api/providers/online-providers", `"providers"`},
		{"/api/monitor/recent", `"model_stats"`},
		{"/api/update/status", `"phase"`},
	}
	for _, check := range checks {
		w := doJSONRequest(r, http.MethodGet, check.path, "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), check.want) {
			t.Fatalf("%s status=%d body=%s", check.path, w.Code, w.Body.String())
		}
	}
	w := doJSONRequest(r, http.MethodPost, "/api/update/apply", `{"dry_run":false}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Go 版的自更新落地未移植") {
		t.Fatalf("apply status=%d body=%s", w.Code, w.Body.String())
	}
}
