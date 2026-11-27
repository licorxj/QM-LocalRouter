package routers

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
)

func TestSyncPluginModelGroups(t *testing.T) {
	config.DATA_DIR = t.TempDir()
	oldSaved, oldModels, oldApps := pluginSavedAccounts, pluginModelsForAccount, pluginSurfacedApplications
	pluginSurfacedApplications = func() []string { return []string{"workbuddy"} }
	pluginSavedAccounts = func(app string) ([]map[string]any, error) {
		if app != "workbuddy" {
			return nil, nil
		}
		return []map[string]any{{
			"id": "acc-1", "email": "user@example.com", "edition": "workbuddyai",
		}}, nil
	}
	pluginModelsForAccount = func(app, accountID string) ([]string, error) {
		if app != "workbuddy" || accountID != "acc-1" {
			t.Fatalf("unexpected args app=%q account=%q", app, accountID)
		}
		return []string{"auto", "glm-5.2"}, nil
	}
	defer func() {
		pluginSavedAccounts, pluginModelsForAccount, pluginSurfacedApplications = oldSaved, oldModels, oldApps
	}()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Provider{}, &models.ApiKey{}, &models.ModelRow{}); err != nil {
		t.Fatal(err)
	}

	result := syncPluginModelGroups(db)
	groups, _ := result["groups"].([]map[string]any)
	if len(groups) != 1 {
		t.Fatalf("groups=%v", groups)
	}
	group := groups[0]
	if group["platform"] != "workbuddyai" || group["models_synced"] != 2 {
		t.Fatalf("group=%v", group)
	}

	var provider models.Provider
	if err := db.Where("name = ?", group["group"]).First(&provider).Error; err != nil {
		t.Fatal(err)
	}
	var key models.ApiKey
	if err := db.Where("provider_id = ? AND alias = ?", provider.ID, "plugin:acc-1").First(&key).Error; err != nil {
		t.Fatal(err)
	}
	if plain, err := crypto.DecryptValue(key.KeyValue); err != nil || plain != "plugin-managed" {
		t.Fatalf("plain=%q err=%v", plain, err)
	}
	var count int64
	db.Model(&models.ModelRow{}).Where("provider_id = ?", provider.ID).Count(&count)
	if count != 2 {
		t.Fatalf("models=%d", count)
	}
}
