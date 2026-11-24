// plugin_endpoints.go 对应 Python routers/plugins.py + routers/script_plugins.py。
//
// 使用 catch-all 路由兼容 Python 的静态段与 /{id}/... 通配符并存。
package routers

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/plugins"
)

func newTaskID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func pluginSettingsPath() string {
	return filepath.Join(config.DATA_DIR, "plugins", "settings.json")
}

func readPluginSettings() map[string]any {
	out := map[string]any{"region": "auto", "auto_update": false}
	raw, err := os.ReadFile(pluginSettingsPath())
	if err == nil {
		var stored map[string]any
		if json.Unmarshal(raw, &stored) == nil {
			for k, v := range stored {
				out[k] = v
			}
		}
	}
	return out
}

// RegisterPlugins 注册原生插件中心端点。
func RegisterPlugins(r *gin.Engine) {
	r.GET("/api/plugins", func(c *gin.Context) {
		installed := []map[string]any{}
		for _, p := range plugins.ListNative() {
			installed = append(installed, map[string]any{
				"id": p.ID, "name": p.Name, "display_name": p.DisplayName,
				"version": p.Version, "enabled": p.Enabled, "installed_at": p.InstalledAt,
				"applications": p.Applications,
			})
		}
		c.JSON(http.StatusOK, gin.H{
			"platform": "windows.x64", "installed": installed,
			"available": []any{}, "updates": []any{}, "sync": map[string]any{},
			"task": map[string]any{}, "worker_status": map[string]any{"running": false},
			"region":      readPluginSettings()["region"],
			"auto_update": readPluginSettings()["auto_update"],
		})
	})
	r.Any("/api/plugins/*rest", func(c *gin.Context) {
		parts := splitRest(c.Param("rest"))
		if len(parts) == 0 {
			apiError(c, http.StatusNotFound, "not found")
			return
		}
		switch {
		case parts[0] == "check" && c.Request.Method == http.MethodPost:
			c.JSON(http.StatusOK, gin.H{"ok": true, "available": []any{}})
		case parts[0] == "settings" && c.Request.Method == http.MethodPut:
			var in map[string]any
			_ = c.ShouldBindJSON(&in)
			settings := readPluginSettings()
			for _, k := range []string{"region", "auto_update"} {
				if v, ok := in[k]; ok {
					settings[k] = v
				}
			}
			_ = os.MkdirAll(filepath.Dir(pluginSettingsPath()), 0o755)
			b, _ := json.MarshalIndent(settings, "", "  ")
			_ = os.WriteFile(pluginSettingsPath(), b, 0o644)
			c.JSON(http.StatusOK, gin.H{"ok": true, "settings": settings})
		case parts[0] == "task" && c.Request.Method == http.MethodGet:
			task, ok := plugins.LatestInstallTask()
			var out any
			if ok {
				out = task
			}
			c.JSON(http.StatusOK, gin.H{"task": out})
		case len(parts) == 2 && parts[1] == "install" && c.Request.Method == http.MethodPost:
			var in struct {
				DownloadURL string `json:"download_url"`
			}
			_ = c.ShouldBindJSON(&in)
			id := newTaskID("plug-")
			plugins.RecordInstallTask(id, "install")
			go func() {
				err := plugins.InstallNative(parts[0], in.DownloadURL)
				plugins.FinishInstallTask(id, errString(err))
			}()
			c.JSON(http.StatusAccepted, gin.H{"task_id": id})
		case len(parts) == 2 && (parts[1] == "enable" || parts[1] == "disable"):
			p, ok := plugins.SetNativeEnabled(parts[0], parts[1] == "enable")
			if !ok {
				apiError(c, http.StatusNotFound, "plugin not installed")
				return
			}
			c.JSON(http.StatusOK, gin.H{"ok": true, "record": map[string]any{"id": p.ID, "enabled": p.Enabled}})
		case len(parts) == 1 && c.Request.Method == http.MethodDelete:
			plugins.DeleteNative(parts[0])
			c.JSON(http.StatusOK, gin.H{"ok": true})
		default:
			apiError(c, http.StatusNotFound, "not found")
		}
	})
}

// RegisterScriptPlugins 注册脚本插件中心端点。
func RegisterScriptPlugins(r *gin.Engine, db *gorm.DB) {
	r.GET("/api/script-plugins", func(c *gin.Context) {
		items := []map[string]any{}
		for _, p := range plugins.ListScripts() {
			items = append(items, scriptPublic(p))
		}
		c.JSON(http.StatusOK, gin.H{
			"installed": items, "available": []any{}, "catalog": map[string]any{},
			"service_status": map[string]any{}, "task": nil,
		})
	})

	r.Any("/api/script-plugins/*rest", func(c *gin.Context) {
		parts := splitRest(c.Param("rest"))
		if len(parts) == 0 {
			apiError(c, http.StatusNotFound, "not found")
			return
		}
		switch {
		case parts[0] == "check" && c.Request.Method == http.MethodPost:
			c.JSON(http.StatusOK, gin.H{"ok": true, "available": []any{}})
		case parts[0] == "install" && c.Request.Method == http.MethodPost:
			var in struct {
				PluginID    string `json:"plugin_id"`
				DownloadURL string `json:"download_url"`
				SHA256      string `json:"sha256"`
			}
			_ = c.ShouldBindJSON(&in)
			id := newTaskID("install-")
			plugins.RecordInstallTask(id, "install")
			go func() {
				err := plugins.InstallScript(in.PluginID, in.DownloadURL, in.SHA256)
				plugins.FinishInstallTask(id, errString(err))
			}()
			c.JSON(http.StatusAccepted, gin.H{"task_id": id})
		case parts[0] == "task" && c.Request.Method == http.MethodGet:
			c.JSON(http.StatusOK, gin.H{"task": nil})
		case parts[0] == "audit" && c.Request.Method == http.MethodGet:
			limit, _ := strconv.Atoi(c.Query("limit"))
			if limit <= 0 {
				limit = 50
			}
			c.JSON(http.StatusOK, gin.H{"entries": plugins.ListAudit(limit)})
		case parts[0] == "workbuddy-accounts" || parts[0] == "zcode-accounts" || parts[0] == "plugin-accounts":
			c.JSON(http.StatusOK, gin.H{"accounts": pluginAccounts(db, parts[0], c.Query("plugin_id"))})
		case parts[0] == "run-task" && len(parts) == 2 && c.Request.Method == http.MethodGet:
			c.JSON(http.StatusOK, gin.H{"task": nil})
		case len(parts) == 2 && (parts[1] == "enable" || parts[1] == "disable"):
			p, ok := plugins.SetScriptEnabled(parts[0], parts[1] == "enable")
			if !ok {
				apiError(c, http.StatusNotFound, "plugin not installed")
				return
			}
			c.JSON(http.StatusOK, gin.H{"ok": true, "record": scriptPublic(p)})
		case len(parts) == 1 && c.Request.Method == http.MethodDelete:
			plugins.DeleteScript(parts[0])
			c.JSON(http.StatusOK, gin.H{"ok": true})
		case len(parts) == 2 && parts[1] == "settings":
			handlePluginSettings(c, parts[0])
		case len(parts) == 2 && (parts[1] == "run" || parts[1] == "run-async" || parts[1] == "run-batch"):
			handlePluginRun(c, parts[0], parts[1])
		case len(parts) == 2 && (parts[1] == "service-restart" || parts[1] == "service-status"):
			apiError(c, http.StatusBadRequest, "apiserver 插件二进制编排未移植到 Go 版")
		default:
			apiError(c, http.StatusNotFound, "not found")
		}
	})
}

func splitRest(rest string) []string {
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return nil
	}
	return strings.Split(rest, "/")
}

func scriptPublic(p plugins.ScriptPlugin) map[string]any {
	return map[string]any{
		"id": p.ID, "name": p.Name, "description": p.Description,
		"version": p.Version, "entry": p.Entry, "permissions": p.Permissions,
		"enabled": p.Enabled, "installed_at": p.InstalledAt,
		"has_settings": len(p.Settings) > 0, "type": p.Type,
		"service": p.Service, "settings": p.Settings, "settings_values": p.SettingsValues,
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func handlePluginSettings(c *gin.Context, id string) {
	p, ok := plugins.GetScript(id)
	if !ok {
		apiError(c, http.StatusNotFound, "plugin not installed")
		return
	}
	if c.Request.Method == http.MethodGet {
		c.JSON(http.StatusOK, gin.H{
			"settings": p.Settings, "values": p.SettingsValues,
		})
		return
	}
	var in struct {
		Values map[string]any `json:"values"`
	}
	_ = c.ShouldBindJSON(&in)
	if p.SettingsValues == nil {
		p.SettingsValues = map[string]any{}
	}
	for k, v := range in.Values {
		p.SettingsValues[k] = v
	}
	_ = plugins.SaveScript(p)
	c.JSON(http.StatusOK, gin.H{"ok": true, "values": p.SettingsValues})
}

type pluginRunInput struct {
	Params       map[string]any `json:"params"`
	AccountIDs   []string       `json:"account_ids"`
	AllAccounts  bool           `json:"all_accounts"`
	AccountsOnly bool           `json:"accounts_only"`
}

func handlePluginRun(c *gin.Context, id, action string) {
	var in pluginRunInput
	_ = c.ShouldBindJSON(&in)
	if in.Params == nil {
		in.Params = map[string]any{}
	}
	if in.AccountsOnly {
		c.JSON(http.StatusOK, gin.H{"accounts": pluginAccounts(nil, "plugin-accounts", id)})
		return
	}
	if action == "run-async" {
		taskID := newTaskID("run-")
		go plugins.RunPlugin(id, in.Params)
		c.JSON(http.StatusAccepted, gin.H{"task_id": taskID})
		return
	}
	result := plugins.RunPlugin(id, in.Params)
	c.JSON(http.StatusOK, result)
}

func pluginAccounts(db *gorm.DB, kind, pluginID string) []map[string]any {
	out := []map[string]any{}
	if db == nil {
		return out
	}
	profiles := []string{}
	switch kind {
	case "workbuddy-accounts":
		profiles = []string{"workbuddy", "workbuddy-intl"}
	case "zcode-accounts":
		profiles = []string{"zcode"}
	default:
		profiles = []string{pluginID}
	}
	var keys []models.ApiKey
	if len(profiles) == 0 {
		return out
	}
	db.Where("oauth_profile IN ?", profiles).Order("id ASC").Find(&keys)
	for _, k := range keys {
		out = append(out, map[string]any{
			"id": k.ID, "key_id": k.ID, "alias": k.Alias,
			"platform": k.OAuthProfile, "account": k.Alias,
		})
	}
	return out
}
