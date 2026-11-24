package plugins

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// RunResult 对应 Python run_plugin 的返回体。
type RunResult struct {
	OK       bool     `json:"ok"`
	PluginID string   `json:"plugin_id"`
	Result   any      `json:"result"`
	Logs     []string `json:"logs"`
	Elapsed  float64  `json:"elapsed"`
	Error    string   `json:"error"`
}

var runnerHTTP = &http.Client{
	Timeout: 120 * time.Second,
	Transport: &http.Transport{
		Proxy:           nil,
		DialContext:     (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	},
}

// RunPlugin 执行已启用的插件。
func RunPlugin(id string, params map[string]any) RunResult {
	start := time.Now()
	plugin, ok := GetScript(id)
	result := RunResult{PluginID: id, Logs: []string{}, Result: nil}
	if !ok {
		result.Error = "Plugin not installed: " + id
	} else if !plugin.Enabled {
		result.Error = "Plugin is disabled: " + id
	} else if plugin.HTTP != nil {
		var err error
		result.Result, err = runHTTP(plugin.HTTP, params)
		if err != nil {
			result.Error = err.Error()
		}
	} else if strings.HasSuffix(strings.ToLower(plugin.Entry), ".py") {
		result.Error = "Python 脚本插件运行时未移植到 Go 版（manifest.entry 为 .py）；请改用带 http 段的配置驱动插件"
	} else {
		result.Error = "插件缺少可执行的 http 配置或 Python 入口"
	}
	result.OK = result.Error == ""
	result.Elapsed = time.Since(start).Seconds()
	appendAudit(plugin, result)
	return result
}

func runHTTP(spec *HTTPSpec, params map[string]any) (any, error) {
	method := strings.ToUpper(spec.Method)
	if method == "" {
		method = http.MethodGet
	}
	rawURL := render(spec.URL, params)
	if rawURL == "" {
		return nil, fmt.Errorf("http 插件缺少 url")
	}
	var body io.Reader
	if spec.Body != nil && method != http.MethodGet {
		payload, _ := json.Marshal(renderValue(spec.Body, params))
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, rawURL, body)
	if err != nil {
		return nil, err
	}
	for k, v := range spec.Headers {
		req.Header.Set(k, render(v, params))
	}
	req.Header.Set("Accept", "application/json")
	resp, err := runnerHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		text := string(raw)
		if len(text) > 300 {
			text = text[:300]
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, text)
	}
	var data any
	if json.Unmarshal(raw, &data) == nil {
		return data, nil
	}
	return string(raw), nil
}

func render(s string, params map[string]any) string {
	out := s
	for k, v := range params {
		out = strings.ReplaceAll(out, "{{"+k+"}}", fmt.Sprint(v))
	}
	return out
}

func renderValue(v any, params map[string]any) any {
	switch x := v.(type) {
	case string:
		return render(x, params)
	case map[string]any:
		out := map[string]any{}
		for k, item := range x {
			out[k] = renderValue(item, params)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = renderValue(item, params)
		}
		return out
	}
	return v
}

func auditPath() string {
	return filepath.Join(pluginDir(), "audit.jsonl")
}

func appendAudit(plugin ScriptPlugin, result RunResult) {
	if err := os.MkdirAll(pluginDir(), 0o755); err != nil {
		return
	}
	record := map[string]any{
		"ts":        time.Now().Format("2006-01-02 15:04:05"),
		"plugin_id": result.PluginID, "plugin_name": plugin.Name,
		"ok": result.OK, "elapsed": result.Elapsed,
		"result": truncateAny(result.Result, 400), "error": result.Error,
	}
	b, _ := json.Marshal(record)
	f, err := os.OpenFile(auditPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func truncateAny(v any, n int) any {
	if s, ok := v.(string); ok && len(s) > n {
		return s[:n]
	}
	return v
}

// ListAudit 返回最近的审计记录（最新在前）。
func ListAudit(limit int) []map[string]any {
	raw, err := os.ReadFile(auditPath())
	if err != nil {
		return []map[string]any{}
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	out := []map[string]any{}
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		var item map[string]any
		if json.Unmarshal([]byte(lines[i]), &item) == nil {
			out = append(out, item)
		}
	}
	return out
}

// InstallResult 用于异步安装任务状态。
type InstallResult struct {
	ID      string `json:"id"`
	Phase   string `json:"phase"`
	Action  string `json:"action"`
	Message string `json:"message"`
	Error   string `json:"error"`
	Updated string `json:"updated_at"`
}

var (
	installTasks = map[string]*InstallResult{}
	installMu    sync.Mutex
)

func RecordInstallTask(id, action string) {
	installMu.Lock()
	defer installMu.Unlock()
	installTasks[id] = &InstallResult{ID: id, Phase: "running", Action: action, Updated: time.Now().Format("2006-01-02 15:04:05")}
}

func FinishInstallTask(id, errMsg string) {
	installMu.Lock()
	defer installMu.Unlock()
	if task, ok := installTasks[id]; ok {
		task.Updated = time.Now().Format("2006-01-02 15:04:05")
		if errMsg != "" {
			task.Phase = "failed"
			task.Error = errMsg
		} else {
			task.Phase = "done"
			task.Message = "installed"
		}
	}
}

func GetInstallTask(id string) (InstallResult, bool) {
	installMu.Lock()
	defer installMu.Unlock()
	task, ok := installTasks[id]
	if !ok {
		return InstallResult{}, false
	}
	return *task, true
}

// LatestInstallTask 返回最近一次安装任务（供无 task_id 的状态查询使用）。
func LatestInstallTask() (InstallResult, bool) {
	installMu.Lock()
	defer installMu.Unlock()
	var latest *InstallResult
	for _, task := range installTasks {
		if latest == nil || task.Updated > latest.Updated {
			latest = task
		}
	}
	if latest == nil {
		return InstallResult{}, false
	}
	return *latest, true
}
