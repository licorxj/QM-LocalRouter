// Package keyhealth 对应 Python 端 app/utils/key_health.py。
//
// 核心原则：网络抖动不等于 key 失效。网络类错误与上游 5xx 只写 last_error；
// 只有 401/403 连续达到阈值才置 inactive；429 进入冷却窗口由 Balancer 自动复活。
package keyhealth

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/types"
)

// 连续鉴权失败多少次才把 key 标记为 inactive
const AuthFailThreshold = 3

// 429 后的冷却秒数
const RateLimitCooldownSeconds = 60

const (
	KindAuth      = "auth"
	KindRateLimit = "rate_limit"
	KindNetwork   = "network"
	KindServer    = "server"
	KindOther     = "other"
)

// ClassifyStatusCode 把 HTTP 状态码映射为失败类型。
func ClassifyStatusCode(code int) string {
	switch {
	case code == 401 || code == 403:
		return KindAuth
	case code == 429:
		return KindRateLimit
	case code >= 500:
		return KindServer
	}
	return KindOther
}

// ClassifyError 把 Go 的上游请求错误映射为失败类型（对齐 classify_exception）。
// Go http.Client 的网络错误文本同样包含 connect/timeout/dns 等标记。
func ClassifyError(err error) string {
	text := strings.ToLower(err.Error())
	networkMarkers := []string{
		"connect", "timeout", "timed out", "network", "dns", "unreachable",
		"connection", "ssl", "tls", "eof", "broken pipe", "reset by peer",
	}
	for _, m := range networkMarkers {
		if strings.Contains(text, m) {
			return KindNetwork
		}
	}
	if strings.Contains(text, "401") || strings.Contains(text, "403") ||
		strings.Contains(text, "unauthorized") || strings.Contains(text, "forbidden") {
		return KindAuth
	}
	return KindOther
}

// IsDisablingKind 是否属于可能最终禁用 key 的类型。
func IsDisablingKind(kind string) bool { return kind == KindAuth }

// RecordSuccess 对应 record_key_success：复活 key 并清空全部失败状态。
func RecordSuccess(key *models.ApiKey, db *gorm.DB) {
	now := types.Now()
	key.Status = "active"
	key.FailCount = 0
	key.LastFailureKind = ""
	key.LastError = nil
	key.CooldownUntil = 0
	key.LastCheckAt = &now
	_ = db.Save(key).Error
}

// RecordFailure 对应 record_key_failure；返回最终 status。
func RecordFailure(key *models.ApiKey, db *gorm.DB, kind, message string, statusCode int) string {
	now := types.Now()
	key.LastCheckAt = &now
	key.LastFailureKind = kind
	errMsg := message
	if errMsg == "" && statusCode != 0 {
		errMsg = fmt.Sprintf("HTTP %d", statusCode)
	}
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}
	key.LastError = &errMsg

	status := key.Status
	if status == "" {
		status = "active"
	}
	switch kind {
	case KindAuth:
		key.FailCount++
		if key.FailCount >= AuthFailThreshold {
			status = "inactive"
		}
	case KindRateLimit:
		status = "rate_limited"
		key.CooldownUntil = time.Now().Unix() + RateLimitCooldownSeconds
	}
	key.Status = status
	_ = db.Save(key).Error
	return status
}

// ReviveExpiredCooldown 冷却到期的 rate_limited key 自动复活。
func ReviveExpiredCooldown(key *models.ApiKey) bool {
	if key.Status != "rate_limited" {
		return false
	}
	if key.CooldownUntil > time.Now().Unix() {
		return false
	}
	key.Status = "active"
	key.CooldownUntil = 0
	key.LastFailureKind = ""
	key.LastError = nil
	return true
}
