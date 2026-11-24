package plugins

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/models"
)

func TestInstallAndRunHTTPPlugin(t *testing.T) {
	config.DATA_DIR = t.TempDir()
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"echo":"` + r.URL.Query().Get("q") + `"}`))
	}))
	defer echo.Close()

	manifest := fmt.Sprintf(`{"id":"http-demo","name":"HTTP Demo","type":"script",`+
		`"http":{"method":"GET","url":"%s/?q={{q}}"}}`, echo.URL)
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(manifest))
	}))
	defer catalog.Close()

	if err := InstallScript("http-demo", catalog.URL, ""); err != nil {
		t.Fatal(err)
	}
	result := RunPlugin("http-demo", map[string]any{"q": "hello"})
	if !result.OK {
		t.Fatalf("result=%+v", result)
	}
	if !strings.Contains(fmt.Sprint(result.Result), "hello") {
		t.Fatalf("result=%v", result.Result)
	}
	if len(ListAudit(10)) != 1 {
		t.Fatalf("audit=%v", ListAudit(10))
	}
	p, ok := SetScriptEnabled("http-demo", false)
	if !ok || p.Enabled {
		t.Fatalf("disabled=%+v", p)
	}
	if again := RunPlugin("http-demo", nil); again.OK || !strings.Contains(again.Error, "disabled") {
		t.Fatalf("disabled run=%+v", again)
	}
}

func TestNativePluginStore(t *testing.T) {
	config.DATA_DIR = filepath.Join(t.TempDir(), "data")
	p := NativePlugin{ID: "demo-native", Name: "demo", DisplayName: "Demo", Version: "1.0"}
	if err := SaveNative(p); err != nil {
		t.Fatal(err)
	}
	if _, ok := GetNative("demo-native"); !ok {
		t.Fatal("native plugin missing")
	}
	if _, ok := SetNativeEnabled("demo-native", true); !ok {
		t.Fatal("set enabled failed")
	}
	DeleteNative("demo-native")
	if _, ok := GetNative("demo-native"); ok {
		t.Fatal("delete failed")
	}
}

func TestExecuteTaskWritesRun(t *testing.T) {
	config.DATA_DIR = t.TempDir()
	if err := SaveScript(ScriptPlugin{
		ID: "task-demo", Name: "task demo", Enabled: true,
		HTTP: &HTTPSpec{Method: "GET", URL: "https://example.com/{{q}}"},
	}); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ScheduledTask{}, &models.ScheduledTaskRun{}); err != nil {
		t.Fatal(err)
	}
	task := models.ScheduledTask{Name: "demo", PluginID: "missing-plugin", ParamsJSON: `{}`, ScheduleType: "cron", CronExpr: "* * * * *", Enabled: true}
	_ = db.Create(&task).Error
	run := ExecuteTask(db, &task, "manual")
	if run.OK || !strings.Contains(run.Error, "not installed") {
		t.Fatalf("run=%+v", run)
	}
	var count int64
	db.Model(&models.ScheduledTaskRun{}).Where("task_id = ?", task.ID).Count(&count)
	if count != 1 {
		t.Fatalf("count=%d", count)
	}
	if task.LastOK == nil || *task.LastOK {
		t.Fatalf("last_ok=%v", task.LastOK)
	}
}
