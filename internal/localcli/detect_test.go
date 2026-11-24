package localcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupHome(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("APPDATA", tmp)
	return tmp
}

func writeJSON(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectAndExtractCline(t *testing.T) {
	home := setupHome(t)
	writeJSON(t, filepath.Join(home, ".cline", "config.json"),
		`{"accessToken":"atk","refreshToken":"rtk"}`)

	candidates := DetectCredentials("cline")
	if len(candidates) != 1 {
		t.Fatalf("candidates=%v", candidates)
	}
	if !strings.HasPrefix(candidates[0]["path"].(string), "~/") {
		t.Fatalf("path=%v", candidates[0]["path"])
	}
	fields := candidates[0]["fields"].([]string)
	if len(fields) != 2 || fields[0] != "accessToken" || fields[1] != "refreshToken" {
		t.Fatalf("fields=%v", fields)
	}
	cred, err := ExtractCredentials("cline", candidates[0]["path"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if cred["access_token"] != "atk" || cred["refresh_token"] != "rtk" {
		t.Fatalf("cred=%v", cred)
	}
}

func TestDetectAndExtractOpenCode(t *testing.T) {
	home := setupHome(t)
	writeJSON(t, filepath.Join(home, ".config", "opencode", "config.json"),
		`{"server":{"password":"local-pw"}}`)

	candidates := DetectCredentials("opencode")
	if len(candidates) != 1 || candidates[0]["source"] != "OpenCode 服务端配置" {
		t.Fatalf("candidates=%v", candidates)
	}
	cred, err := ExtractCredentials("opencode", candidates[0]["path"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if cred["access_token"] != "local-pw" {
		t.Fatalf("cred=%v", cred)
	}
}

func TestExtractZCodeEncrypted(t *testing.T) {
	home := setupHome(t)
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "unit-test-secret")
	writeJSON(t, filepath.Join(home, ".zcode", "v2", "credentials.json"),
		`{"zcodejwttoken":"enc:v1:AAECAwQFBgcICQoL.fxX3wPbJTFJMd8jMBP5MHw.TMnr7EFo5Am6"}`)
	cred, err := ExtractCredentials("zcode", "~/.zcode/v2/credentials.json")
	if err != nil {
		t.Fatal(err)
	}
	if cred["access_token"] != "jwt-token" {
		t.Fatalf("cred=%v", cred)
	}
}

func TestParseCodeAndAccountKey(t *testing.T) {
	code := ParseCodeFromPaste("http://127.0.0.1:12002/api/cli/callback/x?code=abc%2Bdef&state=1")
	if code != "abc+def" {
		t.Fatalf("code=%q", code)
	}
	if got := ZCodeAccountKey(map[string]any{"email": "User@Example.com"}, "x"); got != "zcode:user@example.com" {
		t.Fatalf("key=%q", got)
	}
	if got := ZCodeAccountKey(map[string]any{}, "abc"); !strings.HasPrefix(got, "zcode:") || len(got) != 22 {
		t.Fatalf("key=%q", got)
	}
}
