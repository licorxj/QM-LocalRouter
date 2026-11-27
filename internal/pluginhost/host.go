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
	app    string
	cmd    *exec.Cmd
	port   int
	secret string
}

var (
	workerMu sync.Mutex
	workers  = map[string]*worker{}
)

// workerFor 按 EchoBird 语义为每个 application 复用一个引擎进程。
// 进程退出/鉴权失败时 invalidateWorker 清理，下次调用自动重建。
func workerFor(app string) (*worker, error) {
	workerMu.Lock()
	hit, ok := workers[app]
	workerMu.Unlock()
	if ok {
		return hit, nil
	}
	w, err := startWorker(app)
	if err != nil {
		return nil, err
	}
	workerMu.Lock()
	if existing, found := workers[app]; found {
		workerMu.Unlock()
		_ = w.cmd.Process.Kill()
		return existing, nil
	}
	workers[app] = w
	workerMu.Unlock()
	return w, nil
}

func invalidateWorker(app string, w *worker) {
	workerMu.Lock()
	if w != nil && workers[app] == w {
		delete(workers, app)
	}
	workerMu.Unlock()
	if w != nil && w.cmd != nil && w.cmd.Process != nil {
		_ = w.cmd.Process.Kill()
	}
}

var toolExeHints = map[string][]string{
	"claudecode":    {"claude"},
	"claudedesktop": {},
	"workbuddy":     {"codebuddy", "workbuddy"},
	"workbuddyai":   {"workbuddy"},
	"trae":          {"trae"},
	"traecn":        {"trae"},
	"doubaowork":    {},
	"dola":          {},
}

// clientExePatterns 对齐 EchoBird tools/<id>/paths.json 的 win32 executablePaths。
var clientExePatterns = map[string][]string{
	"claudedesktop": {"%LOCALAPPDATA%/AnthropicClaude/Claude.exe", "%LOCALAPPDATA%/Programs/Claude/Claude.exe"},
	"doubaowork":    {"%LOCALAPPDATA%/DoubaoWork/Application/DoubaoWork.exe", "%LOCALAPPDATA%/DoubaoWork/Application/app/DoubaoWork.exe"},
	"dola":          {"%LOCALAPPDATA%/Cici/Application/Cici.exe", "%LOCALAPPDATA%/Cici/Application/app/Cici.exe"},
	"trae":          {"%LOCALAPPDATA%/Programs/Trae/Trae.exe"},
	"traecn":        {"%LOCALAPPDATA%/Programs/Trae CN/Trae CN.exe", "%LOCALAPPDATA%/Programs/Trae-CN/Trae CN.exe"},
}

func expandToolPath(pattern string) string {
	out := strings.ReplaceAll(pattern, "%LOCALAPPDATA%", os.Getenv("LOCALAPPDATA"))
	out = strings.ReplaceAll(out, "%APPDATA%", os.Getenv("APPDATA"))
	out = strings.ReplaceAll(out, "%USERPROFILE%", os.Getenv("USERPROFILE"))
	return os.ExpandEnv(out)
}

func toolExecutable(app string) string {
	for _, hint := range toolExeHints[app] {
		if path, err := exec.LookPath(hint); err == nil && path != "" {
			return path
		}
	}
	for _, pattern := range clientExePatterns[app] {
		expanded := expandToolPath(pattern)
		matches, _ := filepath.Glob(expanded)
		for _, path := range matches {
			if st, err := os.Stat(path); err == nil && !st.IsDir() {
				return path
			}
		}
		if st, err := os.Stat(expanded); err == nil && !st.IsDir() {
			return expanded
		}
	}
	return ""
}

func toolDescriptor(app string) map[string]any {
	var executable any
	if path := toolExecutable(app); path != "" {
		executable = path
	}
	return map[string]any{
		"executable": executable, "launchUri": nil, "roamingDataDir": nil, "metadata": nil,
	}
}

// toolsPayload 对应 Python plugin_host._tools_payload：先覆盖已启用插件的
// applications，再确保当前 application 存在；executable 为本机客户端路径。
func toolsPayload(app string) map[string]any {
	tools := map[string]any{}
	for _, other := range allApplications() {
		tools[other] = toolDescriptor(other)
	}
	if _, ok := tools[app]; !ok {
		tools[app] = toolDescriptor(app)
	}
	return tools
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
	handshake := map[string]any{"provider": app, "secret": secret, "tools": toolsPayload(app)}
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
		return &worker{app: app, cmd: cmd, port: ready.Port, secret: secret}, nil
	case <-time.After(20 * time.Second):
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
		invalidateWorker(w.app, w)
		return 0, "", nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		invalidateWorker(w.app, w)
		return 0, "", nil, err
	}
	if resp.StatusCode == 401 {
		invalidateWorker(w.app, w)
	}
	return resp.StatusCode, resp.Header.Get("Content-Type"), raw, nil
}

func (w *worker) call(operation string, params map[string]any) (any, error) {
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
		invalidateWorker(w.app, w)
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		invalidateWorker(w.app, w)
		return nil, err
	}
	if resp.StatusCode >= 400 {
		invalidateWorker(w.app, w)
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
	w, err := workerFor(app)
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

// AccountApplication 返回插件账号 JSON 的 application 归属（edition 字段优先）。
// 对应 Python plugin_accounts.account_application。
func AccountApplication(account map[string]any) string {
	if edition := strings.TrimSpace(str(account["edition"])); edition != "" {
		return edition
	}
	return ""
}

var surfacedApps = map[string]bool{
	"claudedesktop": true, "doubaowork": true, "dola": true,
	"trae": true, "traecn": true,
	"workbuddy": true, "workbuddyai": true, "claudecode": true,
}

// SurfacedApplications 对应 Python account_hub.PLUGIN_SURFACED_APPS。
func SurfacedApplications() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, app := range allApplications() {
		if surfacedApps[app] && !seen[app] {
			seen[app] = true
			out = append(out, app)
		}
	}
	return out
}
