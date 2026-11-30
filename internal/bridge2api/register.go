package bridge2api

import (
	"fmt"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
)

// RegisteredProvider 描述插件登记到基座后的平台记录。
type RegisteredProvider struct {
	Platform   string `json:"platform"`
	ProviderID int    `json:"provider_id"`
	KeyID      int    `json:"key_id"`
	BaseURL    string `json:"base_url"`
	ModelCount int    `json:"model_count"`
}

var fetchModels = FetchModels

// Register 把插件的 /v1 端点登记为可路由的 Provider + ApiKey + 模型行。
// 重复调用幂等：按 auth_type / alias / model_id 去重。
func Register(db *gorm.DB, item Installed) ([]RegisteredProvider, error) {
	if db == nil {
		return nil, fmt.Errorf("数据库未初始化")
	}
	ids, err := fetchModels(item)
	if err != nil {
		// 插件尚未导入账号时 /v1/models 可能返回错误；平台记录仍应先登记，
		// 等用户在插件面板完成账号接入后再点击 register 同步模型。
		ids = []string{}
	}
	out := make([]RegisteredProvider, 0, len(item.Platforms))
	baseURL := fmt.Sprintf("http://127.0.0.1:%d/v1", item.Port)
	secret := item.APIKey
	if item.NeedKey {
		secret = ""
	}
	enc, err := crypto.EncryptValue(secret)
	if err != nil {
		return nil, err
	}

	for _, platform := range item.Platforms {
		authType := "bridge2api:" + item.ID + ":" + platform
		var provider models.Provider
		if db.Where("auth_type = ?", authType).First(&provider).Error != nil {
			provider = models.Provider{
				Name:        fmt.Sprintf("2API %s · %s", item.Name, platform),
				Protocol:    "openai",
				BaseURL:     baseURL,
				AuthType:    authType,
				Description: fmt.Sprintf("2api plugin %s@%s (repo %s)", item.ID, item.Tag, item.Repo),
				IsActive:    true,
			}
			if err := db.Create(&provider).Error; err != nil {
				return out, err
			}
		} else {
			provider.BaseURL = baseURL
			provider.IsActive = true
			_ = db.Save(&provider).Error
		}

		alias := "bridge2api:" + item.ID + ":" + platform
		var key models.ApiKey
		if db.Where("provider_id = ? AND alias = ?", provider.ID, alias).First(&key).Error != nil {
			key = models.ApiKey{
				ProviderID:   provider.ID,
				KeyValue:     enc,
				Alias:        alias,
				Status:       "active",
				Weight:       1,
				OAuthProfile: platform,
			}
			if err := db.Create(&key).Error; err != nil {
				return out, err
			}
		}

		count := 0
		for _, id := range ids {
			var row models.ModelRow
			if db.Where("provider_id = ? AND model_id = ?", provider.ID, id).First(&row).Error == nil {
				continue
			}
			row = models.ModelRow{
				ProviderID: provider.ID, ModelID: id, DisplayName: id,
				ModelType: "text", IsActive: true, CapVersion: 2,
			}
			if err := db.Create(&row).Error; err == nil {
				count++
			}
		}
		out = append(out, RegisteredProvider{
			Platform: platform, ProviderID: provider.ID, KeyID: key.ID,
			BaseURL: baseURL, ModelCount: count,
		})
	}
	return out, nil
}
