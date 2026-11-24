// Package localcli 对应 Python app/services/local_cli.py。
//
// 负责扫描本机已安装 CLI/IDE 的凭据文件、导入为 ApiKey，并按平台刷新令牌。
package localcli

// DetectPath 是凭据文件扫描模板（pattern 可含 ~ 和 *）。
type DetectPath struct {
	Pattern string
	Kind    string
	Source  string
}

// RefreshConfig 是令牌刷新配置。
type RefreshConfig struct {
	URL               string
	Style             string // json / form
	Field             string // json 风格的 refresh token 字段名
	ClientID          string // form 风格固定 client_id
	ClientSecretField string
	AWSSSO            bool
	Custom            string // workbuddy 等平台由专用客户端处理
}

// Platform 描述一个可从本机导入凭据的平台。
type Platform struct {
	ID                string
	Label             string
	ImportModes       []string
	DetectPaths       []DetectPath
	TokenFields       []string
	Refresh           *RefreshConfig
	Upstream          map[string]any
	NoCredentialOK    bool
	TokenLifetimeDays int
	EchoImport        bool
}

// Platforms 与 Python CLI_PLATFORMS 逐项对齐。
var Platforms = map[string]Platform{
	"cline": {
		ID: "cline", Label: "Cline / ClinePass",
		ImportModes: []string{"detect", "paste"},
		DetectPaths: []DetectPath{
			{"~/.cline/config.json", "json", "cline CLI"},
			{"~/Library/Application Support/Code/User/globalStorage/saoudrizwan.claude-dev/settings/cline_mcp_settings.json", "scan", "Cline VS Code"},
			{"%APPDATA%/Code/User/globalStorage/saoudrizwan.claude-dev/settings/cline_mcp_settings.json", "scan", "Cline VS Code"},
		},
		TokenFields: []string{"access_token", "refresh_token"},
		Refresh:     &RefreshConfig{URL: "https://api.cline.bot/api/v1/auth/refresh", Style: "json", Field: "refreshToken"},
		Upstream: map[string]any{
			"api_base": "https://api.cline.bot/api/v1", "auth": "cline-bearer",
			"profile_id": "cline", "extra_headers": map[string]any{},
			"protocols": []string{"openai", "custom"},
		},
	},
	"trae": {
		ID: "trae", Label: "Trae (SOLO)", ImportModes: []string{"paste"}, TokenLifetimeDays: 14,
		Upstream: map[string]any{
			"api_base": "https://api.trae.ai", "chat_path": "/v1/chat/completions",
			"auth":          "cloud-ide-jwt",
			"extra_headers": map[string]any{"X-Trae-Client-Type": "web", "Referer": "https://solo.trae.ai/"},
			"protocols":     []string{"openai", "custom"},
		},
	},
	"opencode": {
		ID: "opencode", Label: "OpenCode (本地服务端 / Zen 免费模型)",
		ImportModes: []string{"add", "detect", "paste"}, NoCredentialOK: true,
		DetectPaths: []DetectPath{
			{"~/.config/opencode/config.json", "opencode_server", "OpenCode 服务端配置"},
			{"~/.local/share/opencode/auth.json", "opencode_auth", "OpenCode CLI"},
			{"%USERPROFILE%/.config/opencode/config.json", "opencode_server", "OpenCode 服务端配置"},
			{"%USERPROFILE%/.local/share/opencode/auth.json", "opencode_auth", "OpenCode CLI"},
		},
		Upstream: map[string]any{
			"api_base": "http://127.0.0.1:4096", "auth": "opencode-basic",
			"protocols": []string{"opencode", "custom"},
		},
	},
	"amazon-q": {
		ID: "amazon-q", Label: "Amazon Q (Kiro 凭据导入)",
		ImportModes: []string{"detect", "paste"},
		DetectPaths: []DetectPath{{"~/.aws/sso/cache/*.json", "aws_sso", "AWS SSO / Kiro cache"}},
		TokenFields: []string{"refresh_token", "client_id", "client_secret", "region"},
		Refresh:     &RefreshConfig{AWSSSO: true, URL: "https://oidc.us-east-1.amazonaws.com/token"},
		Upstream: map[string]any{
			"api_base": "", "auth": "bearer",
			"protocols": []string{"openai", "custom"}, "pending": "CodeWhisperer eventstream adapter",
		},
	},
	"antigravity": {
		ID: "antigravity", Label: "Antigravity / AGY CLI (Google)",
		ImportModes: []string{"detect", "paste"},
		DetectPaths: []DetectPath{
			{"~/.antigravity/oauth_creds.json", "json", "Antigravity CLI"},
			{"~/.agy/oauth_creds.json", "json", "AGY CLI"},
			{"~/.config/antigravity/oauth_creds.json", "json", "Antigravity CLI (linux)"},
		},
		TokenFields: []string{"refresh_token", "client_id", "client_secret"},
		Refresh: &RefreshConfig{
			URL: "https://oauth2.googleapis.com/token", Style: "form", Field: "refresh_token",
			ClientID: "1071006060591-tmhssin2h21lcre235vtolojh4g403ep", ClientSecretField: "client_secret",
		},
		Upstream: map[string]any{
			"api_base": "", "auth": "bearer",
			"protocols": []string{"openai", "custom"}, "pending": "Google Code Assist v1internal adapter",
		},
	},
	"workbuddy": {
		ID: "workbuddy", Label: "WorkBuddy / CodeBuddy 国内版 (cn)",
		ImportModes: []string{"browser", "detect", "paste"},
		DetectPaths: []DetectPath{
			{"~/.workbuddy/auth.json", "json", "WorkBuddy CLI"},
			{"~/.codebuddy/auth.json", "json", "CodeBuddy CLI"},
			{"%USERPROFILE%/.workbuddy/auth.json", "json", "WorkBuddy CLI"},
			{"%USERPROFILE%/.codebuddy/auth.json", "json", "CodeBuddy CLI"},
		},
		TokenFields: []string{"access_token", "refresh_token", "uid", "enterprise_id", "department", "region"},
		Refresh:     &RefreshConfig{Custom: "workbuddy"},
		Upstream: map[string]any{
			"api_base": "https://www.workbuddy.cn", "chat_path": "/v2/chat/completions",
			"auth": "bearer", "protocols": []string{"openai", "custom"},
		},
	},
	"workbuddy-intl": {
		ID: "workbuddy-intl", Label: "WorkBuddy / CodeBuddy 国际版 (gl)",
		ImportModes: []string{"browser", "paste"},
		TokenFields: []string{"access_token", "refresh_token", "uid", "enterprise_id", "department", "region"},
		Refresh:     &RefreshConfig{Custom: "workbuddy"},
		Upstream: map[string]any{
			"api_base": "https://www.workbuddy.ai", "chat_path": "/v2/chat/completions",
			"auth": "bearer", "protocols": []string{"openai", "custom"},
		},
	},
	"zcode": {
		ID: "zcode", Label: "ZCode (z.ai · GLM)",
		ImportModes: []string{"detect", "browser", "paste"},
		DetectPaths: []DetectPath{
			{"~/.zcode/v2/credentials.json", "zcode_creds", "ZCode 官方客户端凭据"},
			{"%USERPROFILE%/.zcode/v2/credentials.json", "zcode_creds", "ZCode 官方客户端凭据"},
		},
		TokenFields: []string{"access_token"},
		Upstream: map[string]any{
			"api_base": "https://zcode.z.ai", "chat_path": "/api/v1/zcode-plan/anthropic",
			"auth": "zcode", "profile_id": "zcode", "protocols": []string{"openai", "custom"},
		},
	},
	"qoder": {
		ID: "qoder", Label: "Qoder (国际版 · CLI)", ImportModes: []string{"detect"},
		DetectPaths: []DetectPath{
			{"~/.qoder/.auth/user*", "qoder_cli", "Qoder CLI 凭证"},
			{"%USERPROFILE%/.qoder/.auth/user*", "qoder_cli", "Qoder CLI 凭证"},
		},
		TokenFields: []string{"access_token", "device_token"}, EchoImport: true,
		Upstream: map[string]any{
			"api_base": "https://api3.qoder.sh", "auth": "qoder",
			"profile_id": "qoder", "protocols": []string{"openai", "custom"},
		},
	},
	"qodercn": {
		ID: "qodercn", Label: "Qoder CN (国内版 · CLI)", ImportModes: []string{"detect"},
		DetectPaths: []DetectPath{
			{"~/.qoder.cn/.auth/user*", "qoder_cli", "Qoder CN CLI 凭证"},
			{"%USERPROFILE%/.qoder.cn/.auth/user*", "qoder_cli", "Qoder CN CLI 凭证"},
		},
		TokenFields: []string{"access_token", "device_token"}, EchoImport: true,
		Upstream: map[string]any{
			"api_base": "https://gateway.qoder.com.cn", "auth": "qoder",
			"profile_id": "qodercn", "protocols": []string{"openai", "custom"},
		},
	},
}

var workbuddyRegionByPlatform = map[string]string{"workbuddy": "cn", "workbuddy-intl": "intl"}

// Get 返回一个平台的配置副本。
func Get(id string) (Platform, bool) {
	p, ok := Platforms[id]
	return p, ok
}

var platformOrder = []string{
	"cline", "trae", "opencode", "amazon-q", "antigravity",
	"workbuddy", "workbuddy-intl", "zcode", "qoder", "qodercn",
}

// Catalog 生成 GET /api/cli/platforms 的响应（与 Python cli_platforms 同字段）。
func Catalog() []map[string]any {
	out := make([]map[string]any, 0, len(platformOrder))
	for _, id := range platformOrder {
		p := Platforms[id]
		paths := make([]string, 0, len(p.DetectPaths))
		for _, dp := range p.DetectPaths {
			if dp.Pattern != "" {
				paths = append(paths, dp.Pattern)
			}
		}
		out = append(out, map[string]any{
			"id": id, "label": p.Label, "import_modes": p.ImportModes,
			"detect_paths": paths, "upstream": p.Upstream,
			"refresh_supported": p.Refresh != nil,
			"token_lifetime_days": func() any {
				if p.TokenLifetimeDays > 0 {
					return p.TokenLifetimeDays
				}
				return nil
			}(),
		})
	}
	return out
}
