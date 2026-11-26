// Package pluginhost 是 EchoBird 账号插件引擎的最小宿主（Go 原生）。
//
// 协议与 Python plugin_host.py 一致：启动包内 echobird-account-engine，
// stdin 握手拿端口，随后 POST /operation 调 accounts.saved。
// 只实现账号读取；登录/签到/刷新仍由 Python 插件生态提供。
package pluginhost

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/licorxj/localrouter/internal/config"
)

var envWhitelist = map[string]bool{
	"SystemRoot": true, "windir": true, "PATH": true, "Path": true,
	"HOME": true, "USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true,
	"PROGRAMDATA": true, "TEMP": true, "TMP": true, "COMSPEC": true,
	"CLAUDE_CONFIG_DIR": true, "LANG": true, "LC_ALL": true, "TERM": true,
}

type installedRecord struct {
	Enabled  bool           `json:"enabled"`
	Path     string         `json:"path"`
	Manifest pluginManifest `json:"manifest"`
}

type pluginManifest struct {
	EchoBird struct {
		Contributes struct {
			Providers []struct {
				ID           string   `json:"id"`
				Applications []string `json:"applications"`
			} `json:"providers"`
		} `json:"contributes"`
	} `json:"echobird"`
}

func installedFile() string {
	return filepath.Join(config.DATA_DIR, "plugins", "installed.json")
}

func installedRecords() map[string]installedRecord {
	raw, err := os.ReadFile(installedFile())
	if err != nil {
		return map[string]installedRecord{}
	}
	var out map[string]installedRecord
	if json.Unmarshal(raw, &out) != nil {
		return map[string]installedRecord{}
	}
	return out
}

// applicationsOf 返回已启用插件覆盖的 application 列表。
func applicationsOf(rec installedRecord) []string {
	apps := []string{}
	for _, p := range rec.Manifest.EchoBird.Contributes.Providers {
		apps = append(apps, p.Applications...)
	}
	return apps
}

func allApplications() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, rec := range installedRecords() {
		if !rec.Enabled {
			continue
		}
		for _, app := range applicationsOf(rec) {
			if !seen[app] {
				seen[app] = true
				out = append(out, app)
			}
		}
	}
	return out
}

func binaryFor(app string) (string, string) {
	name := "echobird-account-engine"
	if strings.Contains(strings.ToLower(os.Getenv("OS")), "windows") || filepath.Separator == '\\' {
		name += ".exe"
	}
	for _, rec := range installedRecords() {
		if !rec.Enabled {
			continue
		}
		matched := false
		for _, a := range applicationsOf(rec) {
			if a == app {
				matched = true
			}
		}
		if !matched {
			continue
		}
		path := filepath.Join(rec.Path, "bin", name)
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return path, filepath.Dir(path)
		}
	}
	return "", ""
}

func whitelistedEnv() []string {
	out := []string{}
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if envWhitelist[key] {
			out = append(out, item)
		}
	}
	return out
}

func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type worker struct {
	cmd    *exec.Cmd
	port   int
	secret string
}

func startWorker(app string) (*worker, error) {
	binary, dir := binaryFor(app)
	if binary == "" {
		return nil, fmt.Errorf("没有已安装的账号插件引擎: %s", app)
	}
	secret := newSecret()
	cmd := exec.Command(binary)
	cmd.Dir = dir
	cmd.Env = whitelistedEnv()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	tools := map[string]any{}
	for _, other := range allApplications() {
		tools[other] = map[string]any{"executable": nil, "launchUri": nil, "roamingDataDir": nil, "metadata": nil}
	}
	tools[app] = map[string]any{"executable": nil, "launchUri": nil, "roamingDataDir": nil, "metadata": nil}
	handshake := map[string]any{"provider": app, "secret": secret, "tools": tools}
	payload, _ := json.Marshal(handshake)
	payload = append(payload, '\n')

	type lineResult struct {
		line string
		err  error
	}
	ch := make(chan lineResult, 1)
	go func() {
		reader := bufio.NewReader(stdout)
		line, err := reader.ReadString('\n')
		ch <- lineResult{line: line, err: err}
	}()
	_, _ = stdin.Write(payload)

	select {
	case got := <-ch:
		if got.err != nil {
			_ = cmd.Process.Kill()
			return nil, got.err
		}
		var ready struct {
			Protocol int `json:"protocol"`
			Port     int `json:"port"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(got.line[:min(len(got.line), 4097)])), &ready) != nil || ready.Protocol != 1 || ready.Port <= 0 {
			_ = cmd.Process.Kill()
			return nil, fmt.Errorf("插件引擎握手失败")
		}
		return &worker{cmd: cmd, port: ready.Port, secret: secret}, nil
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("插件引擎握手超时")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (w *worker) rawCall(operation string, params map[string]any, timeout time.Duration) (int, string, []byte, error) {
	defer func() { _ = w.cmd.Process.Kill() }()
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:       nil,
			DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		},
	}
	body, _ := json.Marshal(map[string]any{"operation": operation, "params": params})
	req, err := http.NewRequest(http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/operation", w.port), strings.NewReader(string(body)))
	if err != nil {
		return 0, "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("authorization", w.secret)
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return 0, "", nil, err
	}
	return resp.StatusCode, resp.Header.Get("Content-Type"), raw, nil
}

func (w *worker) call(operation string, params map[string]any) (any, error) {
	defer func() { _ = w.cmd.Process.Kill() }()
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:       nil,
			DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		},
	}
	body, _ := json.Marshal(map[string]any{"operation": operation, "params": params})
	req, err := http.NewRequest(http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/operation", w.port), strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("authorization", w.secret)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("插件引擎 HTTP %d: %s", resp.StatusCode, string(raw[:min(len(raw), 150)]))
	}
	var data any
	if json.Unmarshal(raw, &data) != nil {
		return nil, fmt.Errorf("插件引擎返回非 JSON")
	}
	if obj, ok := data.(map[string]any); ok {
		if e, ok := obj["error"].(map[string]any); ok {
			return nil, fmt.Errorf("%v", e["message"])
		}
	}
	return data, nil
}

// SavedAccounts 调用一个 application 的 accounts.saved。
func SavedAccounts(app string) ([]map[string]any, error) {
	w, err := startWorker(app)
	if err != nil {
		return nil, err
	}
	data, err := w.call("accounts.saved", map[string]any{})
	if err != nil {
		return nil, err
	}
	rows, ok := data.([]any)
	if !ok {
		return []map[string]any{}, nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, raw := range rows {
		if m, ok := raw.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

var (
	cacheMu sync.Mutex
	cache   = map[string]cachedAccounts{}
)

type cachedAccounts struct {
	At       time.Time
	Accounts []map[string]any
}

// CachedSavedAccounts 带 60s TTL，避免页面每次刷新都启动引擎进程。
func CachedSavedAccounts(app string) ([]map[string]any, error) {
	cacheMu.Lock()
	if hit, ok := cache[app]; ok && time.Since(hit.At) < 60*time.Second {
		cacheMu.Unlock()
		return hit.Accounts, nil
	}
	cacheMu.Unlock()
	items, err := SavedAccounts(app)
	if err == nil {
		cacheMu.Lock()
		cache[app] = cachedAccounts{At: time.Now(), Accounts: items}
		cacheMu.Unlock()
	}
	return items, err
}
