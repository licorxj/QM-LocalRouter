package routers

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/accounts"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/pluginhost"
)

// 可在单测中替换，避免依赖本机 EchoBird 引擎进程。
var (
	pluginModelsForAccount     = pluginhost.Models
	pluginSavedAccounts        = pluginhost.CachedSavedAccounts
	pluginSurfacedApplications = pluginhost.SurfacedApplications
)

// syncPluginModelGroups 把插件账号物化为可路由的模型组，对应 Python
// account_routing.sync_all 的插件分支（Provider + plugin-managed ApiKey + 模型目录）。
func syncPluginModelGroups(db *gorm.DB) map[string]any {
	groups := []map[string]any{}
	skipped := []string{}
	failures := []string{}
	labels := accounts.AllLabels()

	for _, app := range pluginSurfacedApplications() {
		rows, err := pluginSavedAccounts(app)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %s", app, truncateStr(err.Error(), 120)))
			continue
		}
		for _, account := range rows {
			accountID := asStr(account["id"])
			if accountID == "" {
				skipped = append(skipped, fmt.Sprintf("%s: account without id", app))
				continue
			}
			application := pluginhost.AccountApplication(account)
			if application == "" {
				application = app
			}
			label := labels[application]
			if label == "" {
				label = accounts.Label(application)
			}
			identity := truncRunes(firstNonEmpty(asStr(account["email"]), asStr(account["name"]),
				asStr(account["nickname"]), accountID), 40)
			groupName := truncRunes(fmt.Sprintf("%s %s", label, identity), 100)

			var provider models.Provider
			if db.Where("name = ?", groupName).First(&provider).Error != nil {
				provider = models.Provider{
					Name: groupName, Protocol: "openai", BaseURL: "", AuthType: application,
					Description: fmt.Sprintf("模型组：%s 账号 %s（插件账号）", label, identity),
					IsActive:    true,
				}
				if err := db.Create(&provider).Error; err != nil {
					failures = append(failures, fmt.Sprintf("%s: %s", groupName, truncateStr(err.Error(), 120)))
					continue
				}
			}

			alias := truncRunes("plugin:"+accountID, 100)
			var key models.ApiKey
			if db.Where("provider_id = ? AND alias = ?", provider.ID, alias).First(&key).Error != nil {
				enc, err := crypto.EncryptValue("plugin-managed")
				if err != nil {
					failures = append(failures, fmt.Sprintf("%s: %s", groupName, truncateStr(err.Error(), 120)))
					continue
				}
				key = models.ApiKey{
					ProviderID: provider.ID, KeyValue: enc, Alias: alias,
					Status: "active", Weight: 1, OAuthProfile: application,
				}
				if err := db.Create(&key).Error; err != nil {
					failures = append(failures, fmt.Sprintf("%s: %s", groupName, truncateStr(err.Error(), 120)))
					continue
				}
			}

			synced := 0
			ids, err := pluginModelsForAccount(app, accountID)
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s 模型目录: %s", groupName, truncateStr(err.Error(), 100)))
			} else {
				for _, id := range ids {
					var count int64
					db.Model(&models.ModelRow{}).Where("provider_id = ? AND model_id = ?", provider.ID, id).Count(&count)
					if count > 0 {
						continue
					}
					row := models.ModelRow{
						ProviderID: provider.ID, ModelID: id, DisplayName: id,
						ModelType: "text", IsActive: true, CapVersion: 2,
					}
					if err := db.Create(&row).Error; err == nil {
						synced++
					}
				}
			}

			groups = append(groups, map[string]any{
				"platform": application, "identity": identity, "group": groupName,
				"provider_id": provider.ID, "models_synced": synced,
			})
		}
	}

	return map[string]any{
		"groups": groups, "skipped": skipped, "errors": failures, "at": time.Now().Unix(),
	}
}

func asStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func truncRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
