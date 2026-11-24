// seed.go 对应 Python 端 app/seed.py。
//
// 仅在全新数据库（providers 表为空）时写入种子数据：DeepSeek 平台 +
// 默认模型 + 11 个策略；老库一律不动。
package database

import (
	"log"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/settings"
)

const (
	deepseekName     = "DeepSeek"
	deepseekBaseURL  = "https://api.deepseek.com/v1"
	deepseekHomepage = "https://api-docs.deepseek.com/quick_start/pricing"
	deepseekIcon     = "https://unpkg.com/@lobehub/icons-static-png@latest/light/deepseek.png"
	deepseekDesc     = "DeepSeek 官方平台。填入 API Key 后即可使用（密钥留空不影响查看配置）。"

	defaultModelID   = "deepseek-v4.1-flash"
	defaultModelName = "DeepSeek V4.1 Flash"
)

var extraModels = [][2]string{
	{"deepseek-v4-flash", "DeepSeek V4 Flash"},
	{"deepseek-v4-pro", "DeepSeek V4 Pro"},
}

// strategySeeds: 名称 / 说明 / 负载均衡策略 / 超时 / 重试次数
// 与 VideoLingo 现网使用的策略保持一致（对齐 Python STRATEGY_SEEDS）。
var strategySeeds = [][5]any{
	{"vlf-01", "流连视听videolingoFlow的默认模型", "token_threshold", 60, 1},
	{"vlf-02", "流连视听字幕纠错阶段模型", "failover", 60, 1},
	{"vlf-03", "流连视听句子分割模型", "round_robin", 60, 1},
	{"vlf-04", "流连视听-内容总结阶段模型", "failover", 60, 1},
	{"vlf-05", "流连视听-逐句翻译阶段模型", "round_robin", 60, 1},
	{"vlf-06", "流连视听-反思翻译阶段模型", "round_robin", 60, 1},
	{"vlf-07", "流连视听 字幕对齐阶段模型", "round_robin", 60, 1},
	{"vlf-08", "流连视听  配音任务制作阶段模型", "round_robin", 60, 1},
	{"vlf-agent", "流连视听  智能体专用模型", "failover", 60, 1},
	{"vlf-09", "流连视听 -字幕缩减阶段模型", "failover", 60, 0},
	{"vlf-create", "流连视听创意创作专业模型", "failover", 120, 1},
}

// NewInstall 在 providers 表为空时写入种子数据；返回是否执行了写入。
func NewInstall(db *gorm.DB, settingsPath string) bool {
	var count int64
	if err := db.Model(&models.Provider{}).Count(&count).Error; err != nil || count > 0 {
		return false
	}

	provider := models.Provider{
		Name: deepseekName, Protocol: "openai", BaseURL: deepseekBaseURL,
		AuthType: "api_key", KeyStrategy: "round_robin", KeySwitchMode: "none",
		Description: deepseekDesc, Icon: deepseekIcon, Homepage: deepseekHomepage,
		IsActive: true,
	}
	if err := db.Create(&provider).Error; err != nil {
		log.Printf("[seed] 创建默认平台失败: %v", err)
		return false
	}

	defaultModel := models.ModelRow{
		ProviderID: provider.ID, ModelID: defaultModelID, DisplayName: defaultModelName,
		ModelType: "text", ModelTypes: "text", IsActive: true,
	}
	if err := db.Create(&defaultModel).Error; err != nil {
		log.Printf("[seed] 创建默认模型失败: %v", err)
		return false
	}
	for _, m := range extraModels {
		db.Create(&models.ModelRow{ProviderID: provider.ID, ModelID: m[0], DisplayName: m[1], ModelType: "text", IsActive: true})
	}

	for _, s := range strategySeeds {
		strategy := models.Strategy{
			Name: s[0].(string), Description: s[1].(string), LBStrategy: s[2].(string),
			KeyStrategy: "round_robin", KeySwitchMode: "none",
			IsActive: true, Timeout: s[3].(int), RetryCount: s[4].(int),
		}
		if err := db.Create(&strategy).Error; err != nil {
			continue // 同名策略已存在则跳过（对齐 Python existing_names 检查）
		}
		db.Create(&models.StrategyRule{
			StrategyID: strategy.ID, ProviderID: provider.ID,
			ModelID: defaultModel.ID, Priority: 0, Weight: 1, IsActive: true,
		})
	}

	settings.SeedDefault(defaultModelID, provider.ID)
	log.Printf("[seed] 已初始化默认配置: 平台=%s 默认模型=%s 策略=%d 个", deepseekName, defaultModelID, len(strategySeeds))
	return true
}
