package bridge2api

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Runtime 是插件进程的实时状态。
type Runtime struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Port    int    `json:"port"`
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	PID     int    `json:"pid"`
	Error   string `json:"error,omitempty"`
	Tag     string `json:"tag"`
}

type running struct {
	item Installed
	cmd  *exec.Cmd
	log  *os.File
	done chan struct{}
}

// exited 只在 Wait 回收完成（done 关闭）后才报告退出，避免读取未定义的 ProcessState。
func (p *running) exited() bool {
	if p == nil || p.done == nil {
		return false
	}
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *running) exitDetail() string {
	if !p.exited() {
		return "running"
	}
	if p.cmd.ProcessState != nil {
		return fmt.Sprintf("exit=%d", p.cmd.ProcessState.ExitCode())
	}
	return "exited"
}

var (
	runMu sync.Mutex
	run   = map[string]*running{}
)

// Start 启动已安装插件并等待其 /v1 端点可用。
func Start(id string) (Runtime, error) {
	item, ok := GetInstalled(id)
	if !ok {
		return Runtime{}, fmt.Errorf("插件未安装: %s", id)
	}
	return startItem(item)
}

func startItem(item Installed) (Runtime, error) {
	runMu.Lock()
	if p, ok := run[item.ID]; ok && !p.exited() {
		runMu.Unlock()
		return runtimeOf(p.item, p.cmd.Process.Pid, ""), nil
	}
	runMu.Unlock()

	// 后端重启后插件子进程可能仍在运行：直接接管，避免重复占用端口。
	if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", item.Port), 500*time.Millisecond); err == nil {
		_ = conn.Close()
		return runtimeOf(item, 0, ""), nil
	}

	spec, _ := Get(item.ID)
	logPath := filepath.Join(item.Dir, "plugin.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return Runtime{}, err
	}
	args := renderArgs(spec.Args, item.Port)
	cmd := exec.Command(item.Exe, args...)
	cmd.Dir = item.Dir
	env := append([]string{}, os.Environ()...)
	for k, v := range spec.Env {
		env = append(env, k+"="+renderTemplate(v, item.Port))
	}
	cmd.Env = env
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return Runtime{}, err
	}

	p := &running{item: item, cmd: cmd, log: logFile, done: make(chan struct{})}
	// 必须回收子进程：否则插件异常退出后 ProcessState 永远为 nil，Status 会误报 running。
	go func() {
		_ = cmd.Wait()
		_ = logFile.Close()
		close(p.done)
	}()
	runMu.Lock()
	run[item.ID] = p
	runMu.Unlock()

	if err := waitReady(item, 40*time.Second); err != nil {
		exit := p.exitDetail()
		_ = stopProcess(p)
		return Runtime{}, fmt.Errorf("插件 %s 启动后未就绪 (%s): %w (日志: %s)", item.ID, exit, err, logPath)
	}
	return runtimeOf(item, cmd.Process.Pid, ""), nil
}

func runtimeOf(item Installed, pid int, errMsg string) Runtime {
	return Runtime{
		ID: item.ID, Name: item.Name, Status: "running", Port: item.Port,
		BaseURL: fmt.Sprintf("http://127.0.0.1:%d/v1", item.Port),
		APIKey:  item.APIKey, PID: pid, Error: errMsg, Tag: item.Tag,
	}
}

// Stop 停止插件进程。
func Stop(id string) error {
	runMu.Lock()
	p, ok := run[id]
	delete(run, id)
	runMu.Unlock()
	if !ok {
		return nil
	}
	return stopProcess(p)
}

func stopProcess(p *running) error {
	if p == nil {
		return nil
	}
	if p.cmd != nil && p.cmd.Process != nil && !p.exited() {
		_ = p.cmd.Process.Kill()
	}
	if p.done != nil {
		<-p.done
	} else if p.cmd != nil && p.cmd.Process != nil && p.cmd.ProcessState == nil {
		_ = p.cmd.Wait()
	}
	if p.log != nil {
		_ = p.log.Close()
	}
	return nil
}

// Status 返回单个插件状态；未运行时状态为 stopped。
func Status(id string) Runtime {
	item, ok := GetInstalled(id)
	if !ok {
		return Runtime{ID: id, Status: "not_installed"}
	}
	runMu.Lock()
	p, found := run[id]
	runMu.Unlock()
	if found && !p.exited() {
		return runtimeOf(item, p.cmd.Process.Pid, "")
	}
	return Runtime{
		ID: item.ID, Name: item.Name, Status: "stopped", Port: item.Port,
		BaseURL: fmt.Sprintf("http://127.0.0.1:%d/v1", item.Port),
		APIKey:  item.APIKey, Tag: item.Tag,
	}
}

// StatusAll 返回所有已安装插件状态。
func StatusAll() []Runtime {
	out := []Runtime{}
	for _, item := range List() {
		out = append(out, Status(item.ID))
	}
	return out
}

// StartInstalled 启动所有已启用插件（服务启动时调用）。
func StartInstalled() {
	for _, item := range List() {
		if !item.Enabled {
			continue
		}
		if _, err := startItem(item); err != nil {
			runMu.Lock()
			if p, ok := run[item.ID]; ok {
				delete(run, item.ID)
				_ = stopProcess(p)
			}
			runMu.Unlock()
		}
	}
}

func waitReady(item Installed, timeout time.Duration) error {
	spec, _ := Get(item.ID)
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			Proxy:       nil,
			DialContext: (&net.Dialer{Timeout: time.Second}).DialContext,
		},
	}
	deadline := time.Now().Add(timeout)
	lastErr := error(nil)
	for time.Now().Before(deadline) {
		path := spec.HealthPath
		if path == "" {
			path = spec.ModelsPath
		}
		req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(item.Port)+path, nil)
		if item.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+item.APIKey)
		}
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			// 插件在尚未导入账号时可能返回 503（例如 wb2api-panel 的
			// /healthz），这仍表示进程已正常监听，应视为启动就绪。
			return nil
		} else {
			lastErr = err
		}
		time.Sleep(700 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("超时")
	}
	return lastErr
}

// FetchModels 从插件 /v1/models 拉取模型 ID 列表。
func FetchModels(item Installed) ([]string, error) {
	spec, _ := Get(item.ID)
	path := spec.ModelsPath
	if path == "" {
		path = "/v1/models"
	}
	client := &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			Proxy:       nil,
			DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		},
	}
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(item.Port)+path, nil)
	if item.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+item.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := []string{}
	seen := map[string]bool{}
	for _, row := range payload.Data {
		id, _ := row["id"].(string)
		if id == "" {
			id, _ = row["model_id"].(string)
		}
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}
