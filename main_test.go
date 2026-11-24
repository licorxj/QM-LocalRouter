package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/database"
	"github.com/licorxj/localrouter/internal/routers"
	"github.com/licorxj/localrouter/internal/settings"
)

// TestAllRoutesRegister 是 T-19 的路由注册冒烟：一次性挂载全部路由，
// 捕获 Gin 的静态段/通配符冲突或遗漏注册（真实账号回归仍需人工）。
func TestAllRoutesRegister(t *testing.T) {
	gin.SetMode(gin.TestMode)
	config.DATA_DIR = t.TempDir()
	settings.Init(filepath.Join(config.DATA_DIR, "app_settings.json"))
	db, err := database.Open(filepath.Join(config.DATA_DIR, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close(db)
	if err := database.EnsureSchema(db); err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	routers.RegisterSystem(r)
	routers.RegisterProviders(r, db)
	routers.RegisterApiKeys(r, db)
	routers.RegisterLogs(r, db)
	routers.RegisterDashboard(r, db)
	routers.RegisterConversations(r, db)
	routers.RegisterClientKeys(r, db)
	routers.RegisterModels(r, db)
	routers.RegisterStrategies(r, db)
	routers.RegisterBackup(r)
	routers.RegisterIcons(r)
	routers.RegisterSettings(r)
	routers.RegisterSystemExtras(r)
	routers.RegisterScheduledTasks(r, db)
	routers.RegisterProxy(r, db)
	routers.RegisterAccounts(r, db)
	routers.RegisterCLIImport(r, db)
	routers.RegisterOAuth(r, db)
	routers.RegisterPlugins(r)
	routers.RegisterScriptPlugins(r, db)
	routers.RegisterPeripherals(r, db)

	paths := []string{
		"/api/health", "/api/version", "/api/providers", "/api/strategies",
		"/api/models", "/api/scheduled-tasks", "/api/script-plugins",
		"/api/plugins", "/api/monitor/recent", "/api/providers/supported",
	}
	for _, path := range paths {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code >= 500 {
			t.Fatalf("GET %s -> %d: %s", path, w.Code, w.Body.String())
		}
	}
}
