// settings_api.go 对应 Python app/routers/settings.py 的设置端点。
// 语义对齐：GET 附 runtime 字段（backend_port），PUT 按出现的键合并；
// auto-start / repository 端点在阶段 4 接入。
package routers

import (
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/settings"
)

var sensitiveSettings = []string{"jwt_secret", "admin_password_hash"}

// withRuntimeFields 附加 runtime-only 字段并剔除敏感键（对齐 _with_runtime_fields）。
func withRuntimeFields(data map[string]any) map[string]any {
	out := make(map[string]any, len(data)+1)
	for k, v := range data {
		skip := false
		for _, s := range sensitiveSettings {
			if k == s {
				skip = true
				break
			}
		}
		if !skip {
			out[k] = v
		}
	}
	out["backend_port"] = config.BACKEND_PORT
	return out
}

// RegisterSettings 注册 /api/settings 系列。
func RegisterSettings(r *gin.Engine) {
	g := r.Group("/api/settings")

	g.GET("", func(c *gin.Context) {
		c.JSON(http.StatusOK, withRuntimeFields(settings.Get()))
	})

	g.PUT("", func(c *gin.Context) {
		var in map[string]any
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		// output_protocol 枚举校验（pydantic pattern 等价）
		if v, ok := in["output_protocol"]; ok {
			s, _ := v.(string)
			switch s {
			case "openai", "responses", "claude", "gemini":
			default:
				apiError(c, http.StatusUnprocessableEntity, "output_protocol 必须是 openai/responses/claude/gemini 之一")
				return
			}
		}
		current := settings.Get()
		for k, v := range in {
			current[k] = v
		}
		if err := settings.SaveMap(current); err != nil {
			apiError(c, http.StatusInternalServerError, "保存设置失败: "+err.Error())
			return
		}
		c.JSON(http.StatusOK, withRuntimeFields(settings.Get()))
	})

	g.GET("/lan-ip", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ip": detectLANIP()})
	})

	g.GET("/repository", func(c *gin.Context) {
		status, err := repositoryStatus(c.Query("fetch") != "false")
		if err != nil {
			apiError(c, err.code, err.message)
			return
		}
		c.JSON(http.StatusOK, status)
	})

	g.POST("/repository/update", func(c *gin.Context) {
		status, err := repositoryStatus(true)
		if err != nil {
			apiError(c, err.code, err.message)
			return
		}
		if !status["working_tree_clean"].(bool) {
			apiError(c, http.StatusConflict, "工作区有本地改动，请先提交或 stash")
			return
		}
		if status["update_available"] != true {
			c.JSON(http.StatusOK, gin.H{"updated": false, "message": "Already up to date.", "status": status})
			return
		}
		root := repoRoot()
		cmd := exec.Command("git", "pull", "--ff-only", "origin", status["branch"].(string))
		cmd.Dir = root
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			apiError(c, http.StatusBadGateway, strings.TrimSpace(string(out)))
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"updated": true, "output": strings.TrimSpace(string(out)),
			"rebuild_required": true, "message": "源码已更新；Go 版需重新 go build 才能生效",
		})
	})
}

type repoError struct {
	code    int
	message string
}

func (e *repoError) Error() string { return e.message }

func repoRoot() string { return filepath.Dir(config.DATA_DIR) }

func runGit(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repoRoot()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), err
	}
	return strings.TrimSpace(string(out)), nil
}

func repositoryStatus(fetch bool) (map[string]any, *repoError) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, &repoError{http.StatusNotFound, "Git 未安装"}
	}
	if _, err := runGit("rev-parse", "--is-inside-work-tree"); err != nil {
		return nil, &repoError{http.StatusNotFound, "This installation is not a Git repository"}
	}
	branch, err := runGit("branch", "--show-current")
	if err != nil || branch == "" {
		return nil, &repoError{http.StatusInternalServerError, "无法读取当前分支"}
	}
	if fetch {
		if out, err := runGit("fetch", "origin", branch); err != nil {
			return nil, &repoError{http.StatusBadGateway, out}
		}
	}
	remote, _ := runGit("remote", "get-url", "origin")
	local, _ := runGit("rev-parse", "HEAD")
	behindText, err := runGit("rev-list", "--count", "HEAD..FETCH_HEAD")
	if err != nil {
		behindText = "0"
	}
	behind, _ := strconv.Atoi(behindText)
	changes, _ := runGit("status", "--porcelain")
	return map[string]any{
		"repository_url": remote, "branch": branch, "local_commit": local,
		"behind_count": behind, "update_available": behind > 0,
		"working_tree_clean": changes == "",
	}, nil
}

// detectLANIP 用 UDP 拨号探测本机出口 IP（不真正发包）。
func detectLANIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return "127.0.0.1"
}
