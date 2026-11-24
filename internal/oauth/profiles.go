// Package oauth 对应 Python app/services/oauth_providers.py + routers/oauth_flow.py。
//
// 平台配置从内置 oauth_profiles.json 加载，并与数据目录下的同名用户文件合并；
// 后者可补填 requires_client_id 平台的 client_id。
package oauth

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/licorxj/localrouter/internal/config"
)

//go:embed oauth_profiles.json
var defaultProfilesRaw []byte

// Profile 是单个平台的 OAuth 配置。
type Profile map[string]any

var profilesPath = func() string {
	return filepath.Join(config.DATA_DIR, "oauth_profiles.json")
}

// LoadProfiles 合并内置默认与用户配置（用户覆盖同名平台）。
func LoadProfiles() map[string]Profile {
	out := map[string]Profile{}
	merge := func(raw []byte) {
		var data map[string]json.RawMessage
		if json.Unmarshal(raw, &data) == nil {
			for k, v := range data {
				if strings.HasPrefix(k, "_") {
					continue
				}
				var p Profile
				if json.Unmarshal(v, &p) == nil {
					out[k] = p
				}
			}
		}
	}
	merge(defaultProfilesRaw)
	path := profilesPath()
	if raw, err := os.ReadFile(path); err == nil {
		merge(raw)
	} else {
		var defaults map[string]json.RawMessage
		if json.Unmarshal(defaultProfilesRaw, &defaults) == nil {
			_ = os.WriteFile(path, defaultProfilesRaw, 0o644)
		}
	}
	return out
}

// GetProfile 返回平台配置；不存在返回 nil。
func GetProfile(id string) Profile {
	return LoadProfiles()[id]
}

// ProfileIDs 返回排序后的平台 id 列表（便于测试与展示）。
func ProfileIDs() []string {
	all := LoadProfiles()
	ids := make([]string, 0, len(all))
	for id := range all {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (p Profile) str(key string) string {
	s, _ := p[key].(string)
	return s
}

func (p Profile) boolean(key string) bool {
	b, _ := p[key].(bool)
	return b
}

func (p Profile) object(key string) Profile {
	m, _ := p[key].(map[string]any)
	return Profile(m)
}
