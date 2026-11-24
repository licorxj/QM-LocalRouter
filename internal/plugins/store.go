// Package plugins 对应 Python 的 script_plugin_manager / plugin_manager 最小可用子集。
//
// Go 版不内嵌 CPython：入口为 .py 的脚本插件会被明确拒绝；
// manifest 带 http 段的配置驱动插件可用 Go 原生 HTTP 执行。
package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/licorxj/localrouter/internal/config"
)

// HTTPSpec 是配置驱动插件的执行描述（Go 扩展字段）。
type HTTPSpec struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    any               `json:"body"`
}

// ScriptPlugin 对应 Python _public_record 的超集（含 Go 扩展 http）。
type ScriptPlugin struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Description    string         `json:"description"`
	Version        string         `json:"version"`
	Entry          string         `json:"entry"`
	Function       string         `json:"function"`
	Type           string         `json:"type"`
	Permissions    []string       `json:"permissions"`
	Enabled        bool           `json:"enabled"`
	InstalledAt    string         `json:"installed_at"`
	Settings       []any          `json:"settings"`
	SettingsValues map[string]any `json:"settings_values"`
	Service        map[string]any `json:"service"`
	HTTP           *HTTPSpec      `json:"http,omitempty"`
	DownloadURL    string         `json:"download_url,omitempty"`
	SHA256         string         `json:"sha256,omitempty"`
}

// NativePlugin 是平台原生账号插件记录。
type NativePlugin struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	DisplayName  string   `json:"display_name"`
	Version      string   `json:"version"`
	Enabled      bool     `json:"enabled"`
	InstalledAt  string   `json:"installed_at"`
	Applications []string `json:"applications"`
}

var (
	storeMu sync.Mutex
)

func pluginDir() string {
	return filepath.Join(config.DATA_DIR, "script_plugins")
}

func nativeDir() string {
	return filepath.Join(config.DATA_DIR, "plugins")
}

func readJSONFile[T any](path string, def T) T {
	raw, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	var out T
	if json.Unmarshal(raw, &out) != nil {
		return def
	}
	return out
}

func writeJSONFile(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func scriptPath() string { return filepath.Join(pluginDir(), "installed.json") }
func nativePath() string { return filepath.Join(nativeDir(), "installed.json") }

// ListScripts 返回所有已安装脚本插件（按 id 排序）。
func ListScripts() []ScriptPlugin {
	storeMu.Lock()
	defer storeMu.Unlock()
	all := readJSONFile[map[string]ScriptPlugin](scriptPath(), map[string]ScriptPlugin{})
	out := make([]ScriptPlugin, 0, len(all))
	for id, p := range all {
		if p.ID == "" {
			p.ID = id
		}
		out = append(out, p)
	}
	sortByID(out)
	return out
}

func sortByID(list []ScriptPlugin) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].ID < list[j-1].ID; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// GetScript 返回一个脚本插件。
func GetScript(id string) (ScriptPlugin, bool) {
	for _, p := range ListScripts() {
		if p.ID == id {
			return p, true
		}
	}
	return ScriptPlugin{}, false
}

// SaveScript 写入一个脚本插件记录。
func SaveScript(p ScriptPlugin) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	all := readJSONFile[map[string]ScriptPlugin](scriptPath(), map[string]ScriptPlugin{})
	if p.InstalledAt == "" {
		p.InstalledAt = time.Now().Format("2006-01-02 15:04:05")
	}
	all[p.ID] = p
	return writeJSONFile(scriptPath(), all)
}

// DeleteScript 卸载脚本插件。
func DeleteScript(id string) {
	storeMu.Lock()
	defer storeMu.Unlock()
	all := readJSONFile[map[string]ScriptPlugin](scriptPath(), map[string]ScriptPlugin{})
	delete(all, id)
	_ = writeJSONFile(scriptPath(), all)
}

// SetScriptEnabled 启停脚本插件。
func SetScriptEnabled(id string, enabled bool) (ScriptPlugin, bool) {
	p, ok := GetScript(id)
	if !ok {
		return p, false
	}
	p.Enabled = enabled
	if err := SaveScript(p); err != nil {
		return p, false
	}
	return p, true
}

// ListNative 返回原生插件记录。
func ListNative() []NativePlugin {
	storeMu.Lock()
	defer storeMu.Unlock()
	all := readJSONFile[map[string]NativePlugin](nativePath(), map[string]NativePlugin{})
	out := make([]NativePlugin, 0, len(all))
	for id, p := range all {
		if p.ID == "" {
			p.ID = id
		}
		out = append(out, p)
	}
	return out
}

// SaveNative 写入原生插件记录。
func SaveNative(p NativePlugin) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	all := readJSONFile[map[string]NativePlugin](nativePath(), map[string]NativePlugin{})
	if p.InstalledAt == "" {
		p.InstalledAt = time.Now().Format("2006-01-02 15:04:05")
	}
	all[p.ID] = p
	return writeJSONFile(nativePath(), all)
}

// GetNative 返回一个原生插件记录。
func GetNative(id string) (NativePlugin, bool) {
	for _, p := range ListNative() {
		if p.ID == id {
			return p, true
		}
	}
	return NativePlugin{}, false
}

// SetNativeEnabled 启停原生插件。
func SetNativeEnabled(id string, enabled bool) (NativePlugin, bool) {
	p, ok := GetNative(id)
	if !ok {
		return p, false
	}
	p.Enabled = enabled
	if err := SaveNative(p); err != nil {
		return p, false
	}
	return p, true
}

// DeleteNative 卸载原生插件。
func DeleteNative(id string) {
	storeMu.Lock()
	defer storeMu.Unlock()
	all := readJSONFile[map[string]NativePlugin](nativePath(), map[string]NativePlugin{})
	delete(all, id)
	_ = writeJSONFile(nativePath(), all)
}

func normalizeID(id string) string {
	return strings.TrimSpace(id)
}
