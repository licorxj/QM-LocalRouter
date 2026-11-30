package bridge2api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
)

func TestSpecsCoverSixPlatforms(t *testing.T) {
	want := map[string]bool{
		"workbuddy": true, "zcode": true, "opencode": true,
		"cline": true, "qoder": true, "trae": true,
	}
	got := map[string]bool{}
	for _, spec := range All() {
		if spec.Tag == "" || spec.Repo == "" || len(spec.Assets) == 0 || spec.Exe == "" {
			t.Fatalf("spec incomplete: %+v", spec)
		}
		for _, p := range spec.Platforms {
			got[p] = true
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("coverage=%v want=%v", got, want)
	}
}

func TestSpecsAreJSONSerializable(t *testing.T) {
	if _, err := json.Marshal(All()); err != nil {
		t.Fatalf("specs json marshal: %v", err)
	}
}

func TestVerifyChecksum(t *testing.T) {
	payload := []byte("release-binary")
	sum := fmt.Sprintf("%x  plugin.exe\n", sha256Sum(payload))
	if err := verifyChecksum([]byte(sum), "plugin.exe", payload); err != nil {
		t.Fatal(err)
	}
	if err := verifyChecksum([]byte(sum), "plugin.exe", []byte("tampered")); err == nil {
		t.Fatal("expected checksum failure")
	}
}

func TestRenderArgs(t *testing.T) {
	got := renderArgs([]string{"-port", "{{port}}", "-web", "{{webport}}"}, 9010)
	want := []string{"-port", "9010", "-web", "9011"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%v want=%v", got, want)
	}
}

func TestRuntimeSpecFixes(t *testing.T) {
	cline, ok := Get("cline2api")
	if !ok || cline.HealthPath != "/health" {
		t.Fatalf("cline health path=%q ok=%v", cline.HealthPath, ok)
	}
	opencode, ok := Get("opencode2api")
	if !ok {
		t.Fatal("missing opencode2api spec")
	}
	cfg := opencode.ConfigJSONF(opencode.Port, "sk-test")
	if !strings.Contains(cfg, `"anonymous": true`) {
		t.Fatalf("opencode config must allow anonymous startup: %s", cfg)
	}
	if !strings.Contains(cfg, `"server_keys": [`) || !strings.Contains(cfg, "sk-test") {
		t.Fatalf("opencode config must keep local server key: %s", cfg)
	}
}

func TestEnsurePluginConfigRefreshesExisting(t *testing.T) {
	dir := t.TempDir()
	spec, _ := Get("opencode2api")
	if err := os.WriteFile(filepath.Join(dir, spec.ConfigFile), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensurePluginConfig(spec, dir, "sk-refresh"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, spec.ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "sk-refresh") {
		t.Fatalf("config not refreshed: %s", raw)
	}
}

func TestRegisterProviders(t *testing.T) {
	config.DATA_DIR = t.TempDir()
	old := fetchModels
	fetchModels = func(Installed) ([]string, error) { return []string{"auto", "glm-5.2"}, nil }
	defer func() { fetchModels = old }()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Provider{}, &models.ApiKey{}, &models.ModelRow{}); err != nil {
		t.Fatal(err)
	}

	item := Installed{
		ID: "wb2api-panel", Name: "多平台网关", Port: 7863, APIKey: "sk-test",
		Platforms: []string{"workbuddy", "trae", "qoder"},
	}
	first, err := Register(db, item)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 3 {
		t.Fatalf("registered=%v", first)
	}
	second, err := Register(db, item)
	if err != nil || len(second) != 3 {
		t.Fatalf("second=%v err=%v", second, err)
	}
	for _, row := range second {
		if row.ModelCount != 0 {
			t.Fatalf("idempotent register created models: %+v", row)
		}
		var key models.ApiKey
		if err := db.First(&key, row.KeyID).Error; err != nil {
			t.Fatal(err)
		}
		plain, err := crypto.DecryptValue(key.KeyValue)
		if err != nil || plain != "sk-test" {
			t.Fatalf("plain=%q err=%v", plain, err)
		}
	}

	// 模型从插件列表消失后，基座应把对应 ModelRow 置为失效。
	fetchModels = func(Installed) ([]string, error) { return []string{"auto"}, nil }
	third, err := Register(db, item)
	if err != nil || len(third) != 3 {
		t.Fatalf("third=%v err=%v", third, err)
	}
	var active models.ModelRow
	if err := db.Where("provider_id = ? AND model_id = ?", third[0].ProviderID, "auto").First(&active).Error; err != nil || !active.IsActive {
		t.Fatalf("active row=%+v err=%v", active, err)
	}
	var stale models.ModelRow
	if err := db.Where("provider_id = ? AND model_id = ?", third[0].ProviderID, "glm-5.2").First(&stale).Error; err != nil || stale.IsActive {
		t.Fatalf("stale row=%+v err=%v", stale, err)
	}
}

func sha256Sum(data []byte) [32]byte {
	return sha256.Sum256(data)
}
