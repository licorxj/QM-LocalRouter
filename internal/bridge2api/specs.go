// Package bridge2api 把社区维护的 Go 2api 网关 release 作为可安装插件接入基座。
//
// 插件进程独立运行，对外暴露 OpenAI 兼容 /v1 端点；本包负责下载 release、
// 生成配置、启动/停止进程、拉取模型目录并把它们登记为平台 Provider/ApiKey。
package bridge2api

// Spec 描述一个外部 2api release 插件。
type Spec struct {
	ID          string
	Name        string
	Platforms   []string
	Repo        string // owner/repo
	Tag         string
	Assets      map[string]string // GOOS-GOARCH -> release asset 文件名
	Checksum    string            // 可选 checksum asset 文件名
	Exe         string            // 解压后可执行文件名（按目标平台）
	Args        []string
	Env         map[string]string
	Port        int
	HealthPath  string
	ModelsPath  string
	ConfigFile  string
	ConfigJSONF func(port int, apiKey string) string `json:"-"`
	NeedKey     bool                                 // true 表示网关密钥由插件自身管理面板生成
	License     string
}

var builtin = []Spec{
	{
		ID:        "wb2api-panel",
		Name:      "WorkBuddy / TRAE / Qoder 多平台网关",
		Platforms: []string{"workbuddy", "trae", "qoder"},
		Repo:      "xu20060420fan-cell/workbuddy2api-trae-qoder-minimax-panel",
		Tag:       "v1.15.14-panel",
		Assets: map[string]string{
			"windows-amd64": "wb2api-panel-v1.15.14-panel-windows-amd64.zip",
			"linux-amd64":   "wb2api-panel-v1.15.14-panel-linux-amd64.tar.gz",
			"darwin-amd64":  "wb2api-panel-v1.15.14-panel-darwin-amd64.tar.gz",
			"darwin-arm64":  "wb2api-panel-v1.15.14-panel-darwin-arm64.tar.gz",
		},
		Checksum:   "checksums.txt",
		Exe:        "wb2api.exe",
		Args:       []string{"-config", "config.json"},
		Port:       7863,
		HealthPath: "/healthz",
		ModelsPath: "/v1/models",
		ConfigFile: "config.json",
		ConfigJSONF: func(port int, apiKey string) string {
			return jsonConfig(map[string]any{
				"listen":     listenAddr(port),
				"api_key":    apiKey,
				"auth_dir":   "./auths",
				"state_file": "./data/state.json",
				"server":     map[string]any{"read_timeout": "300s"},
			})
		},
		License: "MIT",
	},
	{
		ID:        "zcode2api",
		Name:      "ZCode 反代网关",
		Platforms: []string{"zcode"},
		Repo:      "7sen1ot/zcode2api",
		Tag:       "v1.7.5",
		Assets: map[string]string{
			"windows-amd64": "zcode2api_v1.7.5_windows_amd64.zip",
			"windows-arm64": "zcode2api_v1.7.5_windows_arm64.zip",
			"linux-amd64":   "zcode2api_v1.7.5_linux_amd64.tar.gz",
			"linux-arm64":   "zcode2api_v1.7.5_linux_arm64.tar.gz",
			"darwin-amd64":  "zcode2api_v1.7.5_darwin_amd64.tar.gz",
			"darwin-arm64":  "zcode2api_v1.7.5_darwin_arm64.tar.gz",
		},
		Checksum: "SHA256SUMS",
		Exe:      "zcode2api.exe",
		Port:     6780,
		Env: map[string]string{
			"ZCODE2API_GATEWAY_PORT": "{{port}}",
			"ZCODE2API_WEB_PORT":     "{{webport}}",
		},
		HealthPath: "/healthz",
		ModelsPath: "/v1/models",
		NeedKey:    true,
		License:    "Apache-2.0",
	},
	{
		ID:        "opencode2api",
		Name:      "OpenCode Zen / Go 网关",
		Platforms: []string{"opencode"},
		Repo:      "jasonxu114514/opencode2api",
		Tag:       "v1.5.2",
		Assets: map[string]string{
			"windows-amd64": "opencode2api_v1.5.2_windows_amd64.zip",
			"windows-arm64": "opencode2api_v1.5.2_windows_arm64.zip",
			"linux-amd64":   "opencode2api_v1.5.2_linux_amd64.tar.gz",
			"linux-arm64":   "opencode2api_v1.5.2_linux_arm64.tar.gz",
			"darwin-amd64":  "opencode2api_v1.5.2_darwin_amd64.tar.gz",
			"darwin-arm64":  "opencode2api_v1.5.2_darwin_arm64.tar.gz",
		},
		Exe:        "opencode2api.exe",
		Args:       []string{"-config", "config.json"},
		Port:       8080,
		HealthPath: "/v1/models",
		ModelsPath: "/v1/models",
		ConfigFile: "config.json",
		ConfigJSONF: func(port int, apiKey string) string {
			return jsonConfig(map[string]any{
				"listen":      listenAddr(port),
				"server_keys": []string{apiKey},
				"zen_keys":    []string{},
				"go_keys":     []string{},
				// opencode2api v1.5.2 refuses to start when all upstream
				// credentials are empty and anonymous access is disabled.
				"anonymous": true,
				"webui":     map[string]any{"enabled": false},
			})
		},
		License: "GPL-3.0（仅以独立进程插件使用，不链接进主程序）",
	},
	{
		ID:        "cline2api",
		Name:      "Cline 免费模型网关",
		Platforms: []string{"cline"},
		Repo:      "luawei1/cline2api",
		Tag:       "v1.6.7",
		Assets: map[string]string{
			"windows-amd64": "cline-proxy-desktop.exe",
			"linux-amd64":   "cline-proxy-desktop-linux-amd64",
			"darwin-arm64":  "cline-proxy-desktop-darwin-arm64",
		},
		Exe:        "cline-proxy-desktop.exe",
		Args:       []string{"-port", "{{port}}"},
		Port:       3457,
		HealthPath: "/health",
		ModelsPath: "/v1/models",
		NeedKey:    true,
		License:    "MIT",
	},
}

// All 返回内置插件规格副本。
func All() []Spec {
	out := make([]Spec, len(builtin))
	copy(out, builtin)
	return out
}

// Get 按插件 id 查找规格。
func Get(id string) (Spec, bool) {
	for _, s := range builtin {
		if s.ID == id {
			return s, true
		}
	}
	return Spec{}, false
}

// PlatformsOf 返回插件覆盖的平台列表副本。
func PlatformsOf(s Spec) []string {
	return append([]string{}, s.Platforms...)
}
