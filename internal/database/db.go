// Package database 对应 Python 端 app/database.py。
//
// SQLite 打开参数与 Python 端逐项一致：WAL + synchronous=NORMAL +
// busy_timeout=5000，连接池复用（避免每次新建连接的 PRAGMA 开销）。
package database

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/licorxj/localrouter/internal/models"
)

// Open 打开（或创建）SQLite 数据库。
func Open(dbPath string) (*gorm.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}
	// glebarez/sqlite 的 _pragma DSN 参数对池内每条连接生效（synchronous/
	// busy_timeout 是连接级 PRAGMA）；journal_mode=WAL 写入库文件头，持久生效。
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)", dbPath)
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(10)
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetConnMaxLifetime(0) // SQLite 文件连接可长驻
	return db, nil
}

// EnsureSchema 建表 + 存量库补列。
//
// 与 Python 端 init_db 的行为对齐：
//  1. 缺失的表 → GORM AutoMigrate（仅新表）；
//  2. 已存在的表 → **绝不调用 AutoMigrate**（GORM 会对存量表做列级
//     重建，生成 __temp 表并因列定义差异丢失 NOT NULL 字段，实测会
//     破坏 Python 建的表），只按 Python _add_missing_columns 同款清单
//     逐列 ALTER 补缺，保证旧库/新库列集合一致。
func EnsureSchema(db *gorm.DB) error {
	for _, m := range models.AllModels() {
		table := ""
		if t, ok := m.(interface{ TableName() string }); ok {
			table = t.TableName()
		}
		if table == "" {
			return fmt.Errorf("模型 %T 未实现 TableName", m)
		}
		if db.Migrator().HasTable(table) {
			continue // 存量表：跳过 AutoMigrate，仅靠下方补列清单
		}
		if err := db.AutoMigrate(m); err != nil {
			return fmt.Errorf("建表 %s 失败: %w", table, err)
		}
	}
	addMissingColumns(db)
	return nil
}

// missingColumns 与 Python 端 database._add_missing_columns 清单完全一致。
// 每条都是 (表, 列, 定义)；列已存在时报错忽略即可。
var missingColumns = [][3]string{
	{"models", "is_multimodal", "BOOLEAN DEFAULT 0"},
	{"models", "model_type", "VARCHAR(20) DEFAULT 'text'"},
	{"models", "model_types", "VARCHAR(120) DEFAULT ''"},
	{"models", "supports_vision", "BOOLEAN DEFAULT 0"},
	{"models", "supports_search", "BOOLEAN DEFAULT 0"},
	{"models", "supports_tools", "BOOLEAN DEFAULT 0"},
	{"models", "cap_version", "INTEGER DEFAULT 0"},
	{"models", "context_window", "INTEGER"},
	{"models", "temperature", "FLOAT"},
	{"models", "price_input", "FLOAT"},
	{"models", "price_output", "FLOAT"},
	{"providers", "icon", "VARCHAR(500) DEFAULT ''"},
	{"strategies", "key_strategy", "VARCHAR(20) DEFAULT 'round_robin'"},
	{"strategies", "key_switch_mode", "VARCHAR(20) DEFAULT 'none'"},
	{"strategies", "key_rpm_threshold", "INTEGER DEFAULT 0"},
	{"strategies", "key_count_threshold", "INTEGER DEFAULT 0"},
	{"strategies", "rule_token_threshold", "INTEGER DEFAULT 0"},
	{"strategies", "rule_token_period", "VARCHAR(20) DEFAULT 'per_day'"},
	{"request_logs", "prompt_tokens", "INTEGER DEFAULT 0"},
	{"request_logs", "completion_tokens", "INTEGER DEFAULT 0"},
	{"request_logs", "total_tokens", "INTEGER DEFAULT 0"},
	{"conversations", "chat_mode", "VARCHAR(20) DEFAULT 'strategy'"},
	{"conversations", "stream_mode", "BOOLEAN DEFAULT 1"},
	{"conversations", "model_used", "VARCHAR(200) DEFAULT ''"},
	{"conversations", "provider_used", "VARCHAR(200) DEFAULT ''"},
	{"models", "status", "VARCHAR(20) DEFAULT 'untested'"},
	{"models", "last_error", "VARCHAR(500) DEFAULT ''"},
	{"providers", "homepage", "VARCHAR(500) DEFAULT ''"},
	{"providers", "auth_type", "VARCHAR(20) DEFAULT 'api_key'"},
	{"providers", "key_strategy", "VARCHAR(20) DEFAULT 'round_robin'"},
	{"providers", "key_switch_mode", "VARCHAR(20) DEFAULT 'none'"},
	{"providers", "key_rpm_threshold", "INTEGER DEFAULT 0"},
	{"providers", "key_count_threshold", "INTEGER DEFAULT 0"},
	{"api_keys", "oauth_profile", "VARCHAR(50) DEFAULT ''"},
	{"api_keys", "oauth_refresh", "TEXT DEFAULT ''"},
	{"api_keys", "oauth_expires_at", "INTEGER DEFAULT 0"},
	{"api_keys", "quota_cache", "TEXT DEFAULT ''"},
	{"api_keys", "quota_fetched_at", "INTEGER DEFAULT 0"},
	{"request_logs", "client_ip", "VARCHAR(64) DEFAULT ''"},
	{"api_keys", "fail_count", "INTEGER DEFAULT 0"},
	{"api_keys", "last_failure_kind", "VARCHAR(20) DEFAULT ''"},
	{"api_keys", "cooldown_until", "INTEGER DEFAULT 0"},
	{"api_keys", "last_check_at", "DATETIME"},
}

func addMissingColumns(db *gorm.DB) {
	for _, c := range missingColumns {
		if db.Migrator().HasColumn(c[0], c[1]) {
			continue
		}
		_ = db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", c[0], c[1], c[2])).Error
	}
}

// Close 关闭底层连接池。
func Close(db *gorm.DB) {
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

// 记录一次启动时间戳，便于日志排查（对齐 Python 启动打印习惯）。
var startedAt = time.Now()
