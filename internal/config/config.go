// Package config 对应 Python 端 app/config.py。
//
// 路径策略：Python 版在 PyInstaller 冻结包里把用户数据放到 exe 旁（data/），
// Go 版只有一个二进制，天然等价于「冻结」模式——数据目录固定解析为 exe
// 所在目录下的 data/，可用 LOCALROUTER_DATA_DIR 覆盖（便于开发调试）。
package config

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

var (
	APP_NAME    = "LLM API Router"
	APP_VERSION = "3.0.0"

	// 运行期配置（init 后只读）。
	HOST              string
	BACKEND_PORT      int
	FRONTEND_PORT     int
	BASE_DIR          string // exe 所在目录（或 LOCALROUTER_DATA_DIR 的上级）
	DATA_DIR          string
	DB_PATH           string
	ENCRYPTION_KEY    string
	LOG_RETENTION_DAYS int
	DEFAULT_TIMEOUT    int
	DEFAULT_RETRY_COUNT int
	CORS_ORIGINS      []string
)

var defaultCORSOrigins = []string{
	"http://localhost:12001", "http://127.0.0.1:12001",
	"http://localhost:5173", "http://127.0.0.1:5173",
	// VideoLingoLc 前端端口（prod 11001 / dev 11003），用于直连路由器
	"http://localhost:11001", "http://127.0.0.1:11001",
	"http://localhost:11002", "http://127.0.0.1:11002",
	"http://localhost:11003", "http://127.0.0.1:11003",
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func init() {
	// .env 与 Python 端同一套语义：存在则加载，未知键一律忽略。
	_ = godotenv.Load()

	HOST = envOr("HOST", "127.0.0.1")
	BACKEND_PORT = envInt("BACKEND_PORT", 12002)
	FRONTEND_PORT = envInt("FRONTEND_PORT", 12001)
	LOG_RETENTION_DAYS = envInt("LOG_RETENTION_DAYS", 30)
	DEFAULT_TIMEOUT = envInt("DEFAULT_TIMEOUT", 120)
	DEFAULT_RETRY_COUNT = envInt("DEFAULT_RETRY_COUNT", 2)
	ENCRYPTION_KEY = os.Getenv("ENCRYPTION_KEY")

	if custom := os.Getenv("LOCALROUTER_DATA_DIR"); custom != "" {
		DATA_DIR = custom
		BASE_DIR = filepath.Dir(custom)
	} else {
		exe, err := os.Executable()
		if err != nil {
			log.Fatalf("[config] 无法定位可执行文件: %v", err)
		}
		BASE_DIR = filepath.Dir(exe)
		DATA_DIR = filepath.Join(BASE_DIR, "data")
	}
	if err := os.MkdirAll(DATA_DIR, 0o755); err != nil {
		log.Fatalf("[config] 无法创建数据目录 %s: %v", DATA_DIR, err)
	}
	DB_PATH = filepath.Join(DATA_DIR, "app.db")

	if raw := os.Getenv("CORS_ORIGINS"); raw != "" {
		CORS_ORIGINS = strings.Split(raw, ",")
	} else {
		CORS_ORIGINS = defaultCORSOrigins
	}
}
