package localcli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	lccrypto "github.com/licorxj/localrouter/internal/crypto"
)

var winEnvRE = regexp.MustCompile(`%([A-Za-z_][A-Za-z0-9_]*)%`)

func expandPath(pattern string) string {
	if strings.HasPrefix(pattern, "~/") || pattern == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			pattern = home + strings.TrimPrefix(pattern, "~")
		}
	}
	pattern = winEnvRE.ReplaceAllStringFunc(pattern, func(m string) string {
		name := strings.Trim(m, "%")
		return os.Getenv(name)
	})
	return os.ExpandEnv(pattern)
}

func displayPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil {
		path = strings.ReplaceAll(path, home, "~")
	}
	return filepath.ToSlash(path)
}

func readJSONObject(path string) (map[string]any, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return nil, false
	}
	return data, true
}

func nonEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(x) != ""
	case bool:
		return x
	case float64:
		return x != 0
	}
	return true
}

func mapOf(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// DetectCredentials 扫描本机凭据文件，返回脱敏候选（不含任何 token 值）。
func DetectCredentials(platformID string) []map[string]any {
	platform, ok := Get(platformID)
	if !ok {
		return []map[string]any{}
	}
	found := []map[string]any{}
	seen := map[string]bool{}
	for _, dp := range platform.DetectPaths {
		if dp.Pattern == "" {
			continue
		}
		path := expandPath(dp.Pattern)
		matches := []string{path}
		if strings.Contains(path, "*") {
			matches, _ = filepath.Glob(path)
		}
		for _, mp := range matches {
			if _, err := os.Stat(mp); err != nil {
				continue
			}
			resolved, err := filepath.EvalSymlinks(mp)
			if err != nil {
				resolved, _ = filepath.Abs(mp)
			}
			if seen[resolved] {
				continue
			}
			seen[resolved] = true
			data, ok := readJSONObject(mp)
			if !ok {
				continue
			}
			candidate := scanCandidate(dp.Kind, dp.Source, mp, data)
			if candidate != nil {
				found = append(found, candidate)
			}
		}
	}
	return found
}

func scanCandidate(kind, source, path string, data map[string]any) map[string]any {
	fields := map[string]bool{}
	switch kind {
	case "json":
		if !(nonEmpty(data["refresh_token"]) || nonEmpty(data["access_token"]) ||
			nonEmpty(data["refreshToken"]) || nonEmpty(data["accessToken"])) {
			return nil
		}
		for k := range data {
			lower := strings.ToLower(k)
			if strings.Contains(lower, "token") || k == "client_id" || k == "client_secret" || k == "region" {
				fields[k] = true
			}
		}
	case "aws_sso":
		if !nonEmpty(data["refreshToken"]) {
			return nil
		}
		for _, k := range []string{"refreshToken", "clientId", "clientSecret", "region", "startUrl"} {
			if nonEmpty(data[k]) {
				fields[k] = true
			}
		}
	case "opencode_auth":
		entry := mapOf(data["opencode"])
		if !nonEmpty(entry["key"]) && !nonEmpty(entry["api_key"]) {
			return nil
		}
		fields["zen api key"] = true
	case "opencode_server":
		srv := mapOf(data["server"])
		if !nonEmpty(srv["password"]) && !nonEmpty(data["password"]) {
			return nil
		}
		fields["server password"] = true
	case "zcode_creds":
		if !nonEmpty(data["zcodejwttoken"]) && !nonEmpty(data["oauth:zai:access_token"]) {
			return nil
		}
		fields["zcode JWT（本机自动解密）"] = true
	case "scan":
		fields["manual review"] = true
	default:
		return nil
	}
	return map[string]any{
		"path": displayPath(path), "source": source, "fields": sortedKeys(fields),
	}
}

// ExtractCredentials 读取检测到的凭据文件，返回可用于入库的完整字段。
func ExtractCredentials(platformID, path string) (map[string]any, error) {
	platform, ok := Get(platformID)
	if !ok {
		return nil, fmt.Errorf("Unknown platform: %s", platformID)
	}
	path = expandPath(path)
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("File not found: %s", path)
	}
	data, ok := readJSONObject(path)
	if !ok {
		return map[string]any{}, nil
	}
	if platformID == "zcode" {
		return extractZCode(data)
	}
	if platformID == "opencode" {
		out := map[string]any{}
		entry := mapOf(data["opencode"])
		key := entry["key"]
		if !nonEmpty(key) {
			key = entry["api_key"]
		}
		if !nonEmpty(key) {
			srv := mapOf(data["server"])
			key = srv["password"]
		}
		if !nonEmpty(key) {
			key = data["password"]
		}
		if nonEmpty(key) {
			out["access_token"] = key
		}
		return out, nil
	}
	out := map[string]any{}
	for _, field := range platform.TokenFields {
		if v, ok := data[field]; ok {
			out[field] = v
			continue
		}
		camel := camelCase(field)
		if v, ok := data[camel]; ok {
			out[field] = v
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("No credential fields found in file")
	}
	return out, nil
}

func extractZCode(data map[string]any) (map[string]any, error) {
	raw := ""
	if v, ok := data["zcodejwttoken"].(string); ok {
		raw = v
	}
	if raw == "" {
		if v, ok := data["oauth:zai:access_token"].(string); ok {
			raw = v
		}
	}
	if raw == "" {
		return nil, fmt.Errorf("credentials.json 中没有可用令牌；请先在官方 ZCode 客户端登录，或使用「浏览器授权登录」/粘贴 JWT")
	}
	token, err := lccrypto.DecryptZCodeBlob(raw)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"access_token": token}
	if infoRaw, ok := data["oauth:zai:user_info"].(string); ok && infoRaw != "" {
		if plain, err := lccrypto.DecryptZCodeBlob(infoRaw); err == nil {
			var info map[string]any
			if json.Unmarshal([]byte(plain), &info) == nil {
				if email, ok := info["email"].(string); ok && email != "" {
					out["email"] = email
				}
			}
		}
	}
	return out, nil
}

func camelCase(s string) string {
	parts := strings.Split(s, "_")
	for i := 1; i < len(parts); i++ {
		if parts[i] == "" {
			continue
		}
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return strings.Join(parts, "")
}
