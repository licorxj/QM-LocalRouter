package routers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/plugins"
	"github.com/licorxj/localrouter/internal/settings"
)

func TestPluginEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	config.DATA_DIR = t.TempDir()
	settings.Init(filepath.Join(config.DATA_DIR, "app_settings.json"))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.AutoMigrate(&models.ScheduledTask{}, &models.ScheduledTaskRun{}, &models.ApiKey{})
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"echo":"` + r.URL.Query().Get("q") + `"}`))
	}))
	defer echo.Close()
	if err := plugins.SaveScript(plugins.ScriptPlugin{
		ID: "echo", Name: "echo", Enabled: true,
		HTTP: &plugins.HTTPSpec{Method: "GET", URL: fmt.Sprintf("%s/?q={{q}}", echo.URL)},
	}); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	RegisterPlugins(r)
	RegisterScriptPlugins(r, db)
	RegisterScheduledTasks(r, db)

	w := doJSONRequest(r, http.MethodGet, "/api/plugins", "")
	if w.Code != http.StatusOK {
		t.Fatalf("plugins status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodGet, "/api/script-plugins", "")
	if !strings.Contains(w.Body.String(), `"id":"echo"`) {
		t.Fatalf("script plugins body=%s", w.Body.String())
	}
	w = doJSONRequest(r, http.MethodPost, "/api/script-plugins/echo/run", `{"params":{"q":"hi"}}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"echo":"hi"`) {
		t.Fatalf("run status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodGet, "/api/script-plugins/audit?limit=5", "")
	if w.Code != http.StatusOK {
		t.Fatalf("audit status=%d body=%s", w.Code, w.Body.String())
	}

	w = doJSONRequest(r, http.MethodPost, "/api/scheduled-tasks",
		`{"name":"demo","plugin_id":"missing","schedule_type":"cron","cron_expr":"* * * * *","enabled":true}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create task status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodGet, "/api/scheduled-tasks/stats", "")
	if w.Code != http.StatusOK {
		t.Fatalf("stats status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodPost, "/api/scheduled-tasks/1/run", "{}")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "not installed") {
		t.Fatalf("manual run status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodGet, "/api/scheduled-tasks/runs", "")
	if !strings.Contains(w.Body.String(), "missing") {
		t.Fatalf("runs body=%s", w.Body.String())
	}
}
