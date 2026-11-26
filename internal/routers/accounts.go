// accounts.go 对应 Python routers/accounts.py（账号接入中心）。
//
// 用单个 catch-all 路由兼容 Python 的 /api/accounts/{platform}/... 与
// /api/accounts/{key_id}/... 两种同层路径（Gin 不允许静态段与通配符同层共存）。
package routers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/accounts"
	"github.com/licorxj/localrouter/internal/localcli"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/oauth"
	"github.com/licorxj/localrouter/internal/pluginhost"
)

// RegisterAccounts 注册账号中心端点。
func RegisterAccounts(r *gin.Engine, db *gorm.DB) {
	r.GET("/api/accounts", func(c *gin.Context) { listAccounts(c, db) })
	r.Any("/api/accounts/*rest", func(c *gin.Context) { accountsDispatch(c, db) })
}

func accountsDispatch(c *gin.Context, db *gorm.DB) {
	rest := strings.Trim(c.Param("rest"), "/")
	parts := []string{}
	if rest != "" {
		parts = strings.Split(rest, "/")
	}
	if len(parts) == 0 {
		if c.Request.Method == http.MethodGet {
			listAccounts(c, db)
			return
		}
		apiError(c, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	switch parts[0] {
	case "platforms":
		if len(parts) == 1 && c.Request.Method == http.MethodGet {
			counts := map[string]int{}
			var rows []struct {
				OAuthProfile string `gorm:"column:oauth_profile"`
				Count        int    `gorm:"column:cnt"`
			}
			_ = db.Raw("SELECT oauth_profile, COUNT(*) AS cnt FROM api_keys WHERE oauth_profile <> '' GROUP BY oauth_profile").Scan(&rows).Error
			for _, row := range rows {
				counts[row.OAuthProfile] = row.Count
			}
			c.JSON(http.StatusOK, accounts.Catalog(counts))
			return
		}
	case "zcode":
		if len(parts) == 2 && parts[1] == "login" && c.Request.Method == http.MethodPost {
			startAccountLogin(c, db, "zcode")
			return
		}
		if len(parts) >= 2 && parts[1] == "status" && c.Request.Method == http.MethodGet {
			c.JSON(http.StatusOK, gin.H{"installed": false, "node_ready": false, "message": "ZCode 签到未移植"})
			return
		}
	case "claim-all":
		if c.Request.Method == http.MethodPost {
			c.JSON(http.StatusOK, gin.H{"results": []any{}, "message": "签到功能未移植"})
			return
		}
	case "qoder":
		if len(parts) == 2 && parts[1] == "login" && c.Request.Method == http.MethodPost {
			apiError(c, http.StatusBadRequest, "Qoder 原生登录未移植到 Go 版，请在平台管理页使用 CLI 凭据导入")
			return
		}
		if len(parts) >= 3 && parts[1] == "cli" {
			if parts[2] == "scan" && c.Request.Method == http.MethodGet {
				c.JSON(http.StatusOK, []any{})
				return
			}
			if parts[2] == "import" && c.Request.Method == http.MethodPost {
				apiError(c, http.StatusBadRequest, "Qoder CLI 导入需 EchoBird 本机解密，请在平台页使用浏览器授权")
				return
			}
		}
	case "plugin-login":
		if len(parts) >= 2 {
			if len(parts) == 2 && c.Request.Method == http.MethodGet {
				result := pluginhost.PollLogin(parts[1])
				if result["status"] == "success" {
					app := strOr(result["application"], "")
					if account, ok := result["account"].(map[string]any); ok {
						result["account"] = pluginhost.Card(app, accounts.Label(app), account)
					}
				}
				c.JSON(http.StatusOK, result)
				return
			}
			if len(parts) == 3 && parts[2] == "cancel" && c.Request.Method == http.MethodPost {
				pluginhost.CancelLogin(parts[1])
				c.JSON(http.StatusOK, gin.H{"ok": true})
				return
			}
		}
	case "echo-login":
		if len(parts) >= 2 {
			c.JSON(http.StatusOK, gin.H{"status": "expired", "error": "EchoBird 原生登录未移植到 Go 版"})
			return
		}
	case "plugin":
		if len(parts) >= 4 {
			app, accountID, action := parts[1], parts[2], parts[3]
			op := ""
			if action == "refresh" || action == "claim" {
				op = "account." + action
			}
			if op != "" && c.Request.Method == http.MethodPost {
				data, err := pluginhost.AccountOperation(app, op, accountID)
				if err != nil {
					apiError(c, http.StatusBadGateway, err.Error())
					return
				}
				c.JSON(http.StatusOK, data)
				return
			}
			if action == "" && c.Request.Method == http.MethodDelete {
				_, err := pluginhost.AccountOperation(app, "account.remove", accountID)
				if err != nil {
					apiError(c, http.StatusBadGateway, err.Error())
					return
				}
				c.JSON(http.StatusOK, gin.H{"ok": true})
				return
			}
		}
	case "echo":
		apiError(c, http.StatusBadRequest, "EchoBird 原生账号操作未移植到 Go 版")
		return
	case "sync-model-groups":
		if c.Request.Method == http.MethodPost {
			c.JSON(http.StatusOK, gin.H{"synced": 0, "message": "账号模型组同步未移植"})
			return
		}
	default:
		if len(parts) == 2 && parts[1] == "login" && c.Request.Method == http.MethodPost {
			startAccountLogin(c, db, parts[0])
			return
		}
	}

	if len(parts) < 2 {
		apiError(c, http.StatusNotFound, "Account endpoint not found")
		return
	}
	keyID, err := strconv.Atoi(parts[0])
	if err != nil {
		apiError(c, http.StatusNotFound, "Account endpoint not found")
		return
	}
	action := parts[1]
	if action == "refresh" && c.Request.Method == http.MethodPost {
		refreshAccount(c, db, keyID)
		return
	}
	if action == "claim" && c.Request.Method == http.MethodPost {
		apiError(c, http.StatusBadRequest, "签到功能未移植")
		return
	}
	apiError(c, http.StatusNotFound, "Account endpoint not found")
}

func listAccounts(c *gin.Context, db *gorm.DB) {
	var keys []models.ApiKey
	err := db.Where("oauth_profile <> '' AND alias NOT LIKE 'plugin:%' AND alias NOT LIKE 'echo:%'").
		Order("id ASC").Find(&keys).Error
	if err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	cards := make([]map[string]any, 0, len(keys))
	for i := range keys {
		var provider models.Provider
		if db.First(&provider, keys[i].ProviderID).Error != nil {
			cards = append(cards, accounts.AccountCard(&keys[i], nil))
		} else {
			cards = append(cards, accounts.AccountCard(&keys[i], &provider))
		}
	}
	// echo: 前缀的 OCR 账号在 Python 侧由 EchoBird 本地存储聚合；Go 版先直接从库里的账号记录还原。
	var echoKeys []models.ApiKey
	_ = db.Where("oauth_profile <> '' AND alias LIKE 'echo:%'").Order("id ASC").Find(&echoKeys).Error
	for i := range echoKeys {
		var provider models.Provider
		var card map[string]any
		if db.First(&provider, echoKeys[i].ProviderID).Error == nil {
			card = accounts.AccountCard(&echoKeys[i], &provider)
		} else {
			card = accounts.AccountCard(&echoKeys[i], nil)
		}
		card["identity"] = strings.TrimPrefix(echoKeys[i].Alias, "echo:")
		cards = append(cards, card)
	}

	// 插件账号（WorkBuddy / Claude Desktop / 豆包等）由插件引擎 accounts.saved 提供。
	cards = append(cards, pluginhost.AllCards(accounts.AllLabels())...)

	accounts.SortCards(cards)
	c.JSON(http.StatusOK, gin.H{
		"accounts": cards, "stale": false,
		"supported_quota": accounts.SupportedQuotaPlatforms,
	})
}

func refreshAccount(c *gin.Context, db *gorm.DB, keyID int) {
	var key models.ApiKey
	if err := db.First(&key, keyID).Error; err != nil {
		apiError(c, http.StatusNotFound, "Account not found")
		return
	}
	if key.OAuthProfile != "" {
		if err := localcli.RefreshToken(db, &key); err != nil {
			msg := truncateStr(err.Error(), 200)
			key.LastError = &msg
			_ = db.Save(&key).Error
		}
	}
	var provider models.Provider
	var p *models.Provider
	if db.First(&provider, key.ProviderID).Error == nil {
		p = &provider
	}
	c.JSON(http.StatusOK, accounts.AccountCard(&key, p))
}

func strOr(v any, def string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return def
}

// accountProviderID 复用或创建 OAuth/CLI 登录用的平台记录。
func accountProviderID(db *gorm.DB, platform accounts.Platform) int {
	var provider models.Provider
	if db.Where("auth_type = ? OR name = ?", platform.ID, platform.Label).First(&provider).Error == nil {
		return provider.ID
	}
	provider = models.Provider{
		Name: platform.Label + " (Account)", Protocol: "openai",
		AuthType: platform.ID, Description: "Account login provider: " + platform.ID, IsActive: true,
	}
	_ = db.Create(&provider).Error
	return provider.ID
}

// startAccountLogin 对应 Python accounts.start_login：按平台 kind 分派到
// 插件账号引擎 / OAuth profile / 本地 CLI 浏览器授权。
func startAccountLogin(c *gin.Context, db *gorm.DB, platformID string) {
	platform, ok := accounts.Get(platformID)
	if !ok {
		apiError(c, http.StatusNotFound, "未知平台: "+platformID)
		return
	}
	withMeta := func(flow map[string]any) {
		flow["platform"] = platformID
		flow["label"] = platform.Label
		c.JSON(http.StatusOK, flow)
	}
	switch platform.Kind {
	case "plugin":
		app := platform.Icon
		if app == "" {
			app = platformID
		}
		flow, err := pluginhost.StartLogin(app)
		if err != nil {
			apiError(c, http.StatusBadGateway, err.Error())
			return
		}
		flow["flow"] = "plugin-" + app
		withMeta(flow)
	case "oauth":
		flow, err := oauth.StartSession(accountProviderID(db, platform), platformID)
		if err != nil {
			apiError(c, http.StatusBadRequest, err.Error())
			return
		}
		withMeta(flow)
	case "browser":
		providerID := accountProviderID(db, platform)
		switch platformID {
		case "cline":
			withMeta(localcli.StartClineSession(providerID))
		case "zcode":
			flow, err := localcli.StartZCodeSession(providerID)
			if err != nil {
				apiError(c, http.StatusBadGateway, err.Error())
				return
			}
			withMeta(flow)
		default:
			apiError(c, http.StatusBadRequest,
				"平台 '"+platformID+"' 的浏览器授权需在平台管理页导入 CLI 凭据；Go 版暂未提供该平台的在线登录")
		}
	default:
		apiError(c, http.StatusBadRequest, "该平台暂未支持在线接入")
	}
}
