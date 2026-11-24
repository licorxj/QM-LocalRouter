// logs.go 对应 Python app/routers/logs.py。
package routers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
)

var isoParseLayouts = []string{
	"2006-01-02T15:04:05.999999",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02",
	"2006-01-02 15:04:05.999999",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
}

// parseISODate 解析前端传入的 ISO 日期（datetime.fromisoformat 等价），
// 统一格式化为与库内 DATETIME 文本可比较的形态。
func parseISODate(s string) (string, bool) {
	for _, layout := range isoParseLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format("2006-01-02 15:04:05.000000"), true
		}
	}
	return "", false
}

// RegisterLogs 注册 /api/logs。
func RegisterLogs(r *gin.Engine, db *gorm.DB) {
	r.GET("/api/logs", func(c *gin.Context) {
		page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
		pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
		if page < 1 {
			page = 1
		}
		if pageSize < 1 || pageSize > 100 {
			pageSize = 20
		}

		q := db.Table("request_logs").
			Select("request_logs.*, api_keys.alias AS key_alias").
			Joins("LEFT JOIN api_keys ON api_keys.id = request_logs.api_key_id")
		cq := db.Model(&models.RequestLog{})

		if v := c.Query("strategy_id"); v != "" {
			q = q.Where("request_logs.strategy_id = ?", v)
			cq = cq.Where("strategy_id = ?", v)
		}
		if v := c.Query("provider_id"); v != "" {
			q = q.Where("request_logs.provider_id = ?", v)
			cq = cq.Where("provider_id = ?", v)
		}
		if v := c.Query("status_code"); v != "" {
			q = q.Where("request_logs.status_code = ?", v)
			cq = cq.Where("status_code = ?", v)
		}
		if v := c.Query("start_date"); v != "" {
			if dt, ok := parseISODate(v); ok {
				q = q.Where("request_logs.created_at >= ?", dt)
				cq = cq.Where("created_at >= ?", dt)
			}
		}
		if v := c.Query("end_date"); v != "" {
			if dt, ok := parseISODate(v); ok {
				q = q.Where("request_logs.created_at <= ?", dt)
				cq = cq.Where("created_at <= ?", dt)
			}
		}

		var total int64
		cq.Count(&total)

		type logRow struct {
			models.RequestLog
			KeyAlias string `gorm:"column:key_alias" json:"key_alias"`
		}
		var rows []logRow
		if err := q.Order("request_logs.id DESC").
			Offset((page - 1) * pageSize).Limit(pageSize).Scan(&rows).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}

		items := make([]gin.H, 0, len(rows))
		for _, row := range rows {
			l := row.RequestLog
			items = append(items, gin.H{
				"id": l.ID, "client_ip": l.ClientIP,
				"strategy_id": l.StrategyID, "provider_id": l.ProviderID, "api_key_id": l.ApiKeyID,
				"key_alias": row.KeyAlias, "model_used": l.ModelUsed,
				"status_code": l.StatusCode, "latency_ms": l.LatencyMs, "is_stream": l.IsStream,
				"prompt_tokens": l.PromptTokens, "completion_tokens": l.CompletionTokens,
				"total_tokens": l.TotalTokens, "error_message": l.ErrorMessage,
				"created_at": l.CreatedAt,
			})
		}
		c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "page": page, "page_size": pageSize})
	})
}
