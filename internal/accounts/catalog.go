// Package accounts 对应 Python app/services/account_hub.py 的平台目录与账号卡片。
package accounts

import (
	"encoding/json"
	"sort"

	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
)

// Platform 是账号接入页展示的平台条目。
type Platform struct {
	ID         string
	Label      string
	Domain     string
	Website    string
	Kind       string // browser / oauth / import / plugin / echo / unsupported
	Quota      bool
	Claim      bool
	Icon       string
	Note       string
	PluginID   string
	LoginReady bool
}

var platforms = []Platform{
	{"workbuddy", "WorkBuddy", "codebuddy.cn", "https://www.codebuddy.cn/work/", "plugin", true, true, "workbuddy", "腾讯 CodeBuddy 国内版（插件账号引擎授权）", "echobird-community.workbuddy-accounts", true},
	{"workbuddy-intl", "WorkBuddy AI", "workbuddy.ai", "https://www.workbuddy.ai/", "plugin", true, false, "workbuddyai", "WorkBuddy 国际版（插件账号引擎授权）", "echobird-community.workbuddy-accounts", true},
	{"zcode", "ZCode · BigModel", "bigmodel.cn", "https://bigmodel.cn/glm-coding", "browser", true, false, "zcode", "z.ai / 智谱 GLM Coding Plan", "", true},
	{"claude", "Claude Code", "claude.ai", "https://claude.ai/", "oauth", true, false, "claudecode", "Pro/Max 订阅 OAuth", "", true},
	{"codex", "ChatGPT / Codex", "openai.com", "https://openai.com/", "oauth", true, false, "codex", "ChatGPT 订阅 OAuth", "", true},
	{"cline", "Cline", "cline.bot", "https://cline.bot/cli", "browser", false, false, "cline", "免费模型通道", "", true},
	{"antigravity", "Antigravity", "antigravity.google", "https://antigravity.google/download", "browser", false, false, "antigravity", "Google AGY CLI", "", true},
	{"github-copilot", "GitHub Copilot", "github.com", "https://github.com/features/copilot", "oauth", false, false, "copilot", "设备码授权", "", true},
	{"codebuddy-cn", "CodeBuddy CN", "copilot.tencent.com", "https://copilot.tencent.com/", "oauth", false, false, "codebuddy", "腾讯 CodeBuddy 插件通道", "", true},
	{"kimi-coding", "Kimi Code", "kimi.com", "https://www.kimi.com/", "oauth", false, false, "kimi", "Kimi Coding Plan（需填 client_id）", "", false},
	{"xai-oauth", "Grok", "x.ai", "https://x.ai/", "oauth", false, false, "grok", "xAI OAuth（需填 client_id）", "", false},
	{"amazon-q", "Amazon Q", "aws.amazon.com", "https://aws.amazon.com/q/developer/", "browser", false, false, "amazonq", "Kiro / AWS SSO", "", true},
	{"opencode", "OpenCode", "opencode.ai", "https://opencode.ai/", "import", false, false, "opencode", "本地服务端接入，在平台管理页导入", "", true},
	{"claudedesktop", "Claude Desktop", "claude.com", "https://claude.com/download", "plugin", true, false, "claudedesktop", "需安装 Claude Desktop 插件", "echobird-community.claude-desktop-accounts", false},
	{"doubaowork", "豆包工作", "doubao.com", "https://www.doubao.com/work", "plugin", true, true, "doubaowork", "需安装豆包工作插件", "echobird-community.doubao-work-accounts", false},
	{"dola", "Dola", "dola.com", "https://www.dola.com/download/desktop", "plugin", true, true, "dola", "需安装 Dola 插件", "echobird-community.dola-accounts", false},
	{"trae", "TRAE", "trae.ai", "https://www.trae.ai/", "plugin", true, true, "trae", "需安装 TRAE 插件（国际版）", "echobird-community.trae-accounts", false},
	{"traecn", "TRAE CN", "trae.cn", "https://www.trae.cn/", "plugin", true, true, "traecn", "需安装 TRAE CN 插件（国内版）", "echobird-community.trae-cn-accounts", false},
	{"deepseek", "DeepSeek Harness", "deepseek.com", "https://www.deepseek.com/", "echo", true, false, "deepseek", "浏览器 PKCE 授权，余额按 CNY/USD 钱包显示", "", true},
	{"kilo", "Kilo", "kilo.ai", "https://kilo.ai/", "echo", true, false, "kilo", "官方设备码授权", "", true},
	{"qoder", "Qoder", "qoder.com", "https://qoder.com/", "echo", true, true, "qoder", "浏览器授权（国际版）", "", true},
	{"qodercn", "Qoder CN", "qoder.com.cn", "https://qoder.cn/", "echo", true, true, "qodercn", "浏览器授权（国内版）", "", true},
	{"qwenwork", "QwenWork", "qwenwork.ai", "https://qwenwork.ai/", "echo", true, false, "qwenwork", "需已装 QwenWork 官方客户端", "", true},
	{"qwenworkcn", "QwenWork CN", "qwenwork.cn", "https://qwenwork.cn/", "echo", true, false, "qwenworkcn", "需已装 QwenWork CN 官方客户端", "", true},
	{"cursor", "Cursor", "cursor.com", "https://cursor.com/", "unsupported", false, false, "cursor", "暂未支持", "", true},
}

var byID = func() map[string]Platform {
	m := make(map[string]Platform, len(platforms))
	for _, p := range platforms {
		m[p.ID] = p
	}
	return m
}()

// SupportedQuotaPlatforms 与 Python account_quota.SUPPORTED_QUOTA_PLATFORMS 一致。
var SupportedQuotaPlatforms = []string{
	"workbuddy", "workbuddy-intl", "zcode", "claude", "codex", "qoder", "qodercn",
}

// Get 返回平台目录项。
func Get(id string) (Platform, bool) {
	p, ok := byID[id]
	return p, ok
}

// Label 返回平台显示名；未知平台原样返回 id。
func Label(id string) string {
	if p, ok := byID[id]; ok {
		return p.Label
	}
	return id
}

// AllLabels 返回平台 id -> 显示名（供插件账号卡片复用）。
func AllLabels() map[string]string {
	out := map[string]string{}
	for id, p := range byID {
		out[id] = p.Label
	}
	return out
}

// Catalog 生成 /api/accounts/platforms 的平台目录。
func Catalog(counts map[string]int) map[string]any {
	items := make([]map[string]any, 0, len(platforms))
	for _, p := range platforms {
		items = append(items, map[string]any{
			"id": p.ID, "label": p.Label, "domain": p.Domain, "website": p.Website,
			"kind": p.Kind, "quota": p.Quota, "claim": p.Claim, "icon": p.Icon,
			"note": p.Note, "plugin_id": p.PluginID, "login_ready": p.LoginReady,
			"account_count": counts[p.ID],
		})
	}
	return map[string]any{"platforms": items}
}

// AccountCard 把 ApiKey 转成账号卡片（绝不包含 token）。
func AccountCard(key *models.ApiKey, provider *models.Provider) map[string]any {
	platformID := key.OAuthProfile
	meta := byID[platformID]
	blobPlain := key.OAuthRefresh
	if plain, err := crypto.DecryptValue(key.OAuthRefresh); err == nil {
		blobPlain = plain
	}
	identity := identityFromBlob(blobPlain)
	if identity == "" {
		alias := key.Alias
		if alias != "" && !startsWithAny(alias, "CLI-", "OAuth-") {
			identity = alias
		} else {
			identity = Label(platformID)
		}
	}
	quota := map[string]any{}
	if key.QuotaCache != "" {
		_ = json.Unmarshal([]byte(key.QuotaCache), &quota)
	}
	plan, _ := quota["plan"]
	providerName := ""
	if provider != nil {
		providerName = provider.Name
	}
	return map[string]any{
		"id": key.ID, "platform": orElse(platformID, "unknown"),
		"platform_label": Label(platformID), "provider_id": key.ProviderID,
		"provider_name": providerName, "identity": identity, "alias": key.Alias,
		"plan": plan, "status": key.Status, "token_expires_at": key.OAuthExpiresAt,
		"quota": quota, "quota_fetched_at": key.QuotaFetchedAt,
		"supports_quota": meta.Quota, "supports_claim": meta.Claim,
		"last_error": lastError(key),
	}
}

func identityFromBlob(enc string) string {
	if enc == "" {
		return ""
	}
	// oauth_refresh 为 Fernet 密文，解密在调用方完成；这里接收的是明文 JSON 的兼容入口。
	var blob map[string]any
	if json.Unmarshal([]byte(enc), &blob) != nil {
		return ""
	}
	for _, k := range []string{"email", "nickname", "user", "name"} {
		if s, ok := blob[k].(string); ok && s != "" {
			return s
		}
	}
	if v, ok := blob["uid"]; ok && v != nil && v != "" {
		return stringify(v)
	}
	return ""
}

// IdentityFromDecryptedBlob 供路由层解密后调用。
func IdentityFromDecryptedBlob(plain string) string { return identityFromBlob(plain) }

func lastError(key *models.ApiKey) string {
	if key.LastError != nil {
		return *key.LastError
	}
	return ""
}

func orElse(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func startsWithAny(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if len(s) >= len(p) && s[:len(p)] == p {
			return true
		}
	}
	return false
}

func stringify(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// SortCards 按平台目录顺序排序账号卡片。
func SortCards(cards []map[string]any) {
	order := map[string]int{}
	for i, p := range platforms {
		order[p.ID] = i
	}
	sort.SliceStable(cards, func(i, j int) bool {
		a, _ := cards[i]["platform"].(string)
		b, _ := cards[j]["platform"].(string)
		ai, aok := order[a]
		bi, bok := order[b]
		if !aok {
			ai = 999
		}
		if !bok {
			bi = 999
		}
		if ai != bi {
			return ai < bi
		}
		aid, _ := cards[i]["id"].(int)
		bid, _ := cards[j]["id"].(int)
		return aid < bid
	})
}
