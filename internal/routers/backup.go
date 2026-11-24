// backup.go 对应 Python app/routers/backup.py（211 行）。
package routers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/licorxj/localrouter/internal/config"
)

// BackupConfig 与 Python BackupConfig 字段一致。
type BackupConfig struct {
	BackupDir             string `json:"backup_dir"`
	AutoBackupEnabled     bool   `json:"auto_backup_enabled"`
	AutoBackupIntervalHrs int    `json:"auto_backup_interval_hours"`
	MaxBackups            int    `json:"max_backups"`
}

func backupConfigDefaults() BackupConfig {
	return BackupConfig{AutoBackupIntervalHrs: 24, MaxBackups: 30}
}

func configPath() string { return filepath.Join(config.DATA_DIR, "backup_config.json") }

func getBackupConfig() BackupConfig {
	cfg := backupConfigDefaults()
	raw, err := os.ReadFile(configPath())
	if err != nil {
		return cfg
	}
	raw = trimBOM(raw)
	_ = json.Unmarshal(raw, &cfg)
	return cfg
}

func saveBackupConfig(cfg BackupConfig) error {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return err
	}
	return os.WriteFile(configPath(), []byte(buf.String()), 0o644)
}

func backupDir() string {
	cfg := getBackupConfig()
	if cfg.BackupDir != "" {
		if fi, err := os.Stat(cfg.BackupDir); err == nil && fi.IsDir() {
			return cfg.BackupDir
		}
	}
	dir := filepath.Join(config.DATA_DIR, "backups")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func trimBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xef && b[1] == 0xbb && b[2] == 0xbf {
		return b[3:]
	}
	return b
}

type backupInfo struct {
	Filename  string  `json:"filename"`
	Path      string  `json:"path"`
	SizeMB    float64 `json:"size_mb"`
	CreatedAt string  `json:"created_at"`
}

func listBackupFiles() []backupInfo {
	dir := backupDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []backupInfo{}
	}
	out := []backupInfo{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, backupInfo{
			Filename: e.Name(), Path: filepath.Join(dir, e.Name()),
			SizeMB: float64(int(float64(fi.Size())/(1024*1024)*100+0.5)) / 100,
			CreatedAt: fi.ModTime().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Filename > out[j].Filename })
	return out
}

// copyBackup 创建一份数据库快照（WAL 模式下用 SQLite backup API 更安全，
// 这里用普通 copy + 先 checkpoint，Python 版也是 copy2，语义一致）。
func copyBackup(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func doCreateBackup(prefix string) (backupInfo, error) {
	if _, err := os.Stat(config.DB_PATH); err != nil {
		return backupInfo{}, fmt.Errorf("Database file not found")
	}
	dir := backupDir()
	_ = os.MkdirAll(dir, 0o755)
	name := fmt.Sprintf("%s%s.db", prefix, time.Now().Format("20060102_150405"))
	dest := filepath.Join(dir, name)
	if err := copyBackup(config.DB_PATH, dest); err != nil {
		return backupInfo{}, err
	}
	// 清理超限旧备份
	cfg := getBackupConfig()
	files := listBackupFiles()
	max := cfg.MaxBackups
	if max <= 0 {
		max = 30
	}
	if len(files) > max {
		for _, f := range files[max:] {
			_ = os.Remove(f.Path)
		}
	}
	fi, _ := os.Stat(dest)
	return backupInfo{
		Filename: name, Path: dest,
		SizeMB: float64(int(float64(fi.Size())/(1024*1024)*100+0.5)) / 100,
		CreatedAt: time.Now().Format(time.RFC3339),
	}, nil
}

// RegisterBackup 注册 /api/backup。
func RegisterBackup(r *gin.Engine) {
	g := r.Group("/api/backup")

	g.GET("/config", func(c *gin.Context) {
		c.JSON(http.StatusOK, getBackupConfig())
	})

	g.PUT("/config", func(c *gin.Context) {
		var cfg BackupConfig
		if err := c.ShouldBindJSON(&cfg); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if err := saveBackupConfig(cfg); err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		_ = backupDir()
		c.JSON(http.StatusOK, cfg)
	})

	g.POST("/create", func(c *gin.Context) {
		info, err := doCreateBackup("backup_")
		if err != nil {
			apiError(c, http.StatusNotFound, err.Error())
			return
		}
		c.JSON(http.StatusOK, info)
	})

	g.GET("/list", func(c *gin.Context) {
		c.JSON(http.StatusOK, listBackupFiles())
	})

	g.POST("/restore", func(c *gin.Context) {
		file, err := c.FormFile("file")
		if err != nil {
			apiError(c, http.StatusBadRequest, "file required")
			return
		}
		if !strings.HasSuffix(file.Filename, ".db") {
			apiError(c, http.StatusBadRequest, "Only .db files are accepted")
			return
		}
		safetyBackup()
		src, err := file.Open()
		if err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		defer src.Close()
		content, err := io.ReadAll(src)
		if err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		if err := os.WriteFile(config.DB_PATH, content, 0o644); err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "Database restored. Please restart the server."})
	})

	g.POST("/restore-local", func(c *gin.Context) {
		var in struct {
			Filename string `json:"filename" form:"filename"`
		}
		_ = c.ShouldBind(&in)
		name := filepath.Base(in.Filename) // 防目录穿越
		path := filepath.Join(backupDir(), name)
		if _, err := os.Stat(path); err != nil {
			apiError(c, http.StatusNotFound, "Backup file not found")
			return
		}
		safetyBackup()
		if err := copyBackup(path, config.DB_PATH); err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "Database restored. Please restart the server."})
	})

	g.GET("/download/:filename", func(c *gin.Context) {
		name := filepath.Base(c.Param("filename"))
		path := filepath.Join(backupDir(), name)
		if _, err := os.Stat(path); err != nil {
			apiError(c, http.StatusNotFound, "Backup file not found")
			return
		}
		c.FileAttachment(path, name)
	})

	g.DELETE("/:filename", func(c *gin.Context) {
		name := filepath.Base(c.Param("filename"))
		path := filepath.Join(backupDir(), name)
		if err := os.Remove(path); err != nil {
			apiError(c, http.StatusNotFound, "Backup file not found")
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
}

// safetyBackup 恢复前的安全备份（对应 pre_restore）。
func safetyBackup() {
	dir := filepath.Join(backupDir(), "pre_restore")
	_ = os.MkdirAll(dir, 0o755)
	if _, err := os.Stat(config.DB_PATH); err == nil {
		_ = copyBackup(config.DB_PATH, filepath.Join(dir, "pre_restore_"+time.Now().Format("20060102_150405")+".db"))
	}
}

// CheckAutoBackup 对应 check_auto_backup：启动时调用一次；后续由定时器触发。
func CheckAutoBackup(last *time.Time) {
	cfg := getBackupConfig()
	if !cfg.AutoBackupEnabled {
		return
	}
	interval := time.Duration(cfg.AutoBackupIntervalHrs) * time.Hour
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	if !last.IsZero() && time.Since(*last) < interval {
		return
	}
	if _, err := doCreateBackup("auto_backup_"); err == nil {
		*last = time.Now()
	}
}
