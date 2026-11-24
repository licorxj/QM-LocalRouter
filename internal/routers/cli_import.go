// cli_import.go 对应 Python routers/cli_import.py：CLI 凭据检测/导入/浏览器回调。
package routers

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/localcli"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/providers/zcode"
)

const cliSuccessPage = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>LocalRouter</title>
<style>body{margin:0;height:100vh;display:flex;align-items:center;justify-content:center;background:#0b1220;
color:#e2e8f0;font-family:system-ui,sans-serif}.c{text-align:center}</style></head>
<body><div class="c"><h2>✓ 授权成功</h2><p>令牌已保存到 LocalRouter，可关闭此窗口</p></div></body></html>`

func cliFailurePage(errMsg string) string {
	return fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>LocalRouter</title>
<style>body{margin:0;height:100vh;display:flex;align-items:center;justify-content:center;background:#0b1220;
color:#fca5a5;font-family:system-ui,sans-serif}.c{text-align:center}</style></head>
<body><div class="c"><h2>授权失败</h2><p>%s</p></div></body></html>`, errMsg)
}

type cliImportInput struct {
	Platform     string `json:"platform"`
	ProviderID   int    `json:"provider_id"`
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Region       string `json:"region"`
	Code         string `json:"code"`
	RedirectURI  string `json:"redirect_uri"`
	DetectedPath string `json:"detected_path"`
	ServerURL    string `json:"server_url"`
}

type cliBrowserStartInput struct {
	Platform     string `json:"platform"`
	ProviderID   int    `json:"provider_id"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Region       string `json:"region"`
}

type cliModelsInput struct {
	ProviderID int    `json:"provider_id"`
	KeyID      int    `json:"key_id"`
	Region     string `json:"region"`
	Sync       bool   `json:"sync"`
}

// RegisterCLIImport 注册 /api/cli/* 端点。
func RegisterCLIImport(r *gin.Engine, db *gorm.DB) {
	g := r.Group("/api/cli")

	g.GET("/platforms", func(c *gin.Context) {
		c.JSON(http.StatusOK, localcli.Catalog())
	})

	g.POST("/detect", func(c *gin.Context) {
		var in struct {
			Platform string `json:"platform"`
		}
		_ = c.ShouldBindJSON(&in)
		c.JSON(http.StatusOK, gin.H{
			"platform": in.Platform, "candidates": localcli.DetectCredentials(in.Platform),
		})
	})

	g.POST("/import", func(c *gin.Context) {
		var in cliImportInput
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if _, ok := localcli.Get(in.Platform); !ok {
			apiError(c, http.StatusNotFound, "Unknown CLI platform: "+in.Platform)
			return
		}
		cred := map[string]any{}
		if strings.TrimSpace(in.Code) != "" {
			code := localcli.ParseCodeFromPaste(in.Code)
			redirect := strings.TrimSpace(in.RedirectURI)
			if redirect == "" && strings.HasPrefix(strings.TrimSpace(in.Code), "http") {
				if u, err := url.Parse(strings.TrimSpace(in.Code)); err == nil {
					redirect = u.Scheme + "://" + u.Host + u.Path
				}
			}
			if redirect == "" {
				redirect = fmt.Sprintf("http://127.0.0.1:%d/api/cli/callback/paste", config.BACKEND_PORT)
			}
			providerID, err := localcli.EnsureProvider(db, in.Platform, in.ProviderID)
			if err != nil {
				apiError(c, http.StatusInternalServerError, err.Error())
				return
			}
			var key *models.ApiKey
			if in.Platform == "cline" {
				key, err = localcli.CompleteClineCode(db, providerID, code, redirect)
			} else {
				err = fmt.Errorf("Paste-back code not supported for platform '%s'", in.Platform)
			}
			if err != nil {
				apiError(c, http.StatusBadRequest, err.Error())
				return
			}
			c.JSON(http.StatusCreated, keyToOut(key))
			return
		}

		if strings.TrimSpace(in.DetectedPath) != "" {
			var err error
			cred, err = localcli.ExtractCredentials(in.Platform, in.DetectedPath)
			if err != nil {
				apiError(c, http.StatusBadRequest, err.Error())
				return
			}
		} else {
			for k, v := range map[string]string{
				"access_token": in.Token, "refresh_token": in.RefreshToken,
				"client_id": in.ClientID, "client_secret": in.ClientSecret, "region": in.Region,
			} {
				if v != "" {
					cred[k] = strings.TrimSpace(v)
				}
			}
			if len(cred) == 0 && !localcli.Platforms[in.Platform].NoCredentialOK {
				apiError(c, http.StatusBadRequest, "No credential provided (token or refresh_token)")
				return
			}
		}
		if region, ok := workbuddyRegion(in.Platform); ok {
			if in.Region != "" {
				cred["region"] = strings.TrimSpace(in.Region)
			} else {
				cred["region"] = region
			}
		}
		providerID, err := localcli.EnsureProvider(db, in.Platform, in.ProviderID)
		if err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		if strings.TrimSpace(in.ServerURL) != "" && in.Platform == "opencode" {
			var provider models.Provider
			if db.First(&provider, providerID).Error == nil {
				provider.BaseURL = strings.TrimRight(strings.TrimSpace(in.ServerURL), "/")
				_ = db.Save(&provider).Error
			}
		}
		accountKey := ""
		if in.Platform == "zcode" {
			access, _ := cred["access_token"].(string)
			accountKey = localcli.ZCodeAccountKey(cred, access)
		}
		key, err := localcli.StoreKey(db, providerID, in.Platform, cred, accountKey)
		if err != nil {
			apiError(c, http.StatusBadRequest, err.Error())
			return
		}
		c.JSON(http.StatusCreated, keyToOut(key))
	})

	g.POST("/browser-start", func(c *gin.Context) {
		var in cliBrowserStartInput
		_ = c.ShouldBindJSON(&in)
		if in.Platform == "cline" {
			c.JSON(http.StatusOK, localcli.StartClineSession(in.ProviderID))
			return
		}
		apiError(c, http.StatusBadRequest, fmt.Sprintf("浏览器授权暂不支持平台 '%s'（可用 /api/oauth/*）", in.Platform))
	})

	g.GET("/callback/:session_id", func(c *gin.Context) {
		sessionID := c.Param("session_id")
		session, ok := localcli.GetSession(sessionID)
		if !ok {
			c.Data(http.StatusGone, "text/html; charset=utf-8", []byte(cliFailurePage("会话已过期，请重新发起授权")))
			return
		}
		if errMsg := c.Query("error"); errMsg != "" {
			localcli.CompleteSession(sessionID, 0, errMsg)
			c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(cliFailurePage(errMsg)))
			return
		}
		providerID, err := localcli.EnsureProvider(db, session.PlatformID, session.ProviderID)
		if err == nil && session.Flow == "cli-cline" {
			_, err = localcli.CompleteClineCode(db, providerID, c.Query("code"), session.RedirectURI)
		} else if err == nil {
			err = fmt.Errorf("unknown flow: %s", session.Flow)
		}
		if err != nil {
			localcli.CompleteSession(sessionID, 0, truncateStr(err.Error(), 200))
			c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(cliFailurePage(truncateStr(err.Error(), 200))))
			return
		}
		keyID := 0
		var latest models.ApiKey
		if db.Where("provider_id = ? AND oauth_profile = ?", providerID, "cline").Order("id DESC").First(&latest).Error == nil {
			keyID = latest.ID
		}
		localcli.CompleteSession(sessionID, keyID, "")
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(cliSuccessPage))
	})

	g.GET("/status/:session_id", func(c *gin.Context) {
		session, ok := localcli.GetSession(c.Param("session_id"))
		if !ok {
			c.JSON(http.StatusOK, gin.H{"status": "expired"})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"status": session.Status, "key_id": session.KeyID, "error": session.Error,
		})
	})

	g.POST("/workbuddy/models", func(c *gin.Context) {
		var in cliModelsInput
		_ = c.ShouldBindJSON(&in)
		provider, err := findCLIProvider(db, in.ProviderID, "workbuddy", "workbuddy-intl")
		if err != nil {
			apiError(c, http.StatusNotFound, err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"provider_id": provider.ID, "region": defaultStr(in.Region, workbuddyRegionOf(provider.AuthType)),
			"account": "", "models": []any{}, "synced": 0,
		})
	})

	g.POST("/zcode/models", func(c *gin.Context) {
		var in cliModelsInput
		_ = c.ShouldBindJSON(&in)
		provider, err := findCLIProvider(db, in.ProviderID, "zcode")
		if err != nil {
			apiError(c, http.StatusNotFound, err.Error())
			return
		}
		items := zcode.DefaultModels()
		if in.Sync {
			for _, m := range items {
				mid, _ := m["model_id"].(string)
				if mid == "" {
					continue
				}
				var row models.ModelRow
				if db.Where("provider_id = ? AND model_id = ?", provider.ID, mid).First(&row).Error != nil {
					row = models.ModelRow{
						ProviderID: provider.ID, ModelID: mid,
						DisplayName: asString(m["display_name"]), ModelType: "text",
					}
					_ = db.Create(&row).Error
				}
			}
		}
		c.JSON(http.StatusOK, gin.H{"provider_id": provider.ID, "models": items, "synced": len(items)})
	})
}

func workbuddyRegion(platform string) (string, bool) {
	if platform == "workbuddy" {
		return "cn", true
	}
	if platform == "workbuddy-intl" {
		return "intl", true
	}
	return "", false
}

func workbuddyRegionOf(auth string) string {
	if v, ok := workbuddyRegion(auth); ok {
		return v
	}
	return ""
}

func findCLIProvider(db *gorm.DB, providerID int, authTypes ...string) (*models.Provider, error) {
	var provider models.Provider
	if providerID > 0 {
		if err := db.First(&provider, providerID).Error; err != nil {
			return nil, fmt.Errorf("未找到供应商，请先完成 CLI 导入")
		}
		return &provider, nil
	}
	if err := db.Where("auth_type IN ?", authTypes).Order("id ASC").First(&provider).Error; err != nil {
		return nil, fmt.Errorf("未找到供应商，请先完成 CLI 导入")
	}
	return &provider, nil
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}
