// Package settings 对应 Python 端 app/routers/settings.py 的存储层。
//
// 与 Python 一致：设置持久化在 data/app_settings.json，任意键均可存放
// （含 jwt_secret / admin_password_hash 等敏感键），读侧做 mtime 校验的
// 进程内缓存。转发热路径每请求读取多次，文件未变直接返回副本。
package settings

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Defaults 与 Python 端 DEFAULTS 一致。
func Defaults() map[string]any {
	return map[string]any{
		"output_protocol":    "openai",
		"default_model":      "",
		"default_provider_id": 0,
		"lan_access":         false,
		"auth_mode":          "open",
		"enabled_groups":     map[string]any{"openai": true, "media": true, "multi": true, "alias": true},
		"oauth_token_hours":  24,
	}
}

var (
	mu          sync.RWMutex
	cache       map[string]any
	cacheMTime  time.Time
	setingsPath string
)

// Init 指定设置文件路径（main 启动时调用一次）。
func Init(path string) { setingsPath = path }

func path() string { return setingsPath }

// Get 读取设置（mtime 缓存；文件缺失/损坏回退 DEFAULTS）。返回副本。
func Get() map[string]any {
	mu.Lock()
	defer mu.Unlock()
	if path() == "" {
		return Defaults()
	}
	fi, err := os.Stat(path())
	var mtime time.Time
	if err == nil {
		mtime = fi.ModTime()
	}
	if cache != nil && err == nil && mtime.Equal(cacheMTime) {
		return copyMap(cache)
	}
	merged := Defaults()
	raw, err := os.ReadFile(path())
	if err == nil {
		// Python 读文件用 utf-8-sig：容忍 BOM。
		raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
		var stored map[string]any
		if json.Unmarshal(raw, &stored) == nil {
			for k, v := range stored {
				merged[k] = v
			}
		}
	}
	if err != nil {
		return merged
	}
	cache = merged
	cacheMTime = mtime
	return copyMap(merged)
}

// SaveMap 写回设置文件（覆盖语义，缩进 2、不转义 HTML，与 Python json.dump 一致）。
func SaveMap(data map[string]any) error {
	mu.Lock()
	defer mu.Unlock()
	if path() == "" {
		return os.ErrInvalid
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(data); err != nil {
		return err
	}
	if err := os.WriteFile(path(), buf.Bytes(), 0o644); err != nil {
		return err
	}
	fi, err := os.Stat(path())
	if err == nil {
		cache = copyMap(data)
		cacheMTime = fi.ModTime()
	}
	return nil
}

// SetValue 读取-修改-写回单个键（browser_auth 持久化 jwt_secret 用）。
func SetValue(key string, value any) error {
	cur := Get()
	cur[key] = value
	return SaveMap(cur)
}

// SeedDefault 仅在文件不存在时写入首次安装默认值（对应 seed._seed_app_settings）。
func SeedDefault(defaultModel string, defaultProviderID int) {
	if path() == "" {
		return
	}
	if _, err := os.Stat(path()); err == nil {
		return
	}
	s := Defaults()
	s["default_model"] = defaultModel
	s["default_provider_id"] = defaultProviderID
	_ = SaveMap(s)
}

// ---- 类型化读取辅助（转发热路径用，避免到处类型断言）----

func GetString(data map[string]any, key, def string) string {
	if v, ok := data[key].(string); ok && v != "" {
		return v
	}
	return def
}

func GetBool(data map[string]any, key string, def bool) bool {
	if v, ok := data[key].(bool); ok {
		return v
	}
	return def
}

func GetInt(data map[string]any, key string, def int) int {
	switch v := data[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return def
}

// GetGroupEnabled 读取 enabled_groups 中某组开关（缺省视为开启）。
func GetGroupEnabled(data map[string]any, group string) bool {
	groups, ok := data["enabled_groups"].(map[string]any)
	if !ok {
		return true
	}
	v, ok := groups[group].(bool)
	if !ok {
		return true
	}
	return v
}

func copyMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// DataPath 供包外构造路径使用。
func DataPath(dataDir string) string { return filepath.Join(dataDir, "app_settings.json") }
