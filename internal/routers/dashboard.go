// dashboard.go 对应 Python app/routers/dashboard.py。
package routers

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
)

// utcToday 返回 UTC 今日零点（对齐 Python datetime.utcnow().replace(...)）。
func utcToday() string {
	return time.Now().UTC().Format("2006-01-02 00:00:00.000000")
}

// RegisterDashboard 注册 /api/dashboard。
func RegisterDashboard(r *gin.Engine, db *gorm.DB) {
	r.GET("/api/dashboard/stats", func(c *gin.Context) {
		today := utcToday()

		// 单条 SQL 聚合全部今日指标（对齐 Python 合并往返的优化）
		var row struct {
			Total    int64   `gorm:"column:total"`
			Success  int64   `gorm:"column:success"`
			AvgLat   float64 `gorm:"column:avg_lat"`
			Prompt   int64   `gorm:"column:prompt_sum"`
			Complete int64   `gorm:"column:completion_sum"`
			TotalTok int64   `gorm:"column:total_tok"`
		}
		err := db.Raw(`
			SELECT
				COUNT(*) AS total,
				COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 299 THEN 1 ELSE 0 END), 0) AS success,
				COALESCE(AVG(latency_ms), 0) AS avg_lat,
				COALESCE(SUM(prompt_tokens), 0) AS prompt_sum,
				COALESCE(SUM(completion_tokens), 0) AS completion_sum,
				COALESCE(SUM(total_tokens), 0) AS total_tok
			FROM request_logs WHERE created_at >= ?`, today).Scan(&row).Error
		if err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		var activeStrats, activeProvs, activeKeys int64
		db.Model(&models.Strategy{}).Where("is_active = 1").Count(&activeStrats)
		db.Model(&models.Provider{}).Where("is_active = 1").Count(&activeProvs)
		db.Model(&models.ApiKey{}).Where("status = 'active'").Count(&activeKeys)

		total := row.Total
		success := row.Success
		successRate := 0.0
		if total > 0 {
			successRate = float64(int(float64(success)/float64(total)*1000+0.5)) / 10 // round(x, 1)
		}
		avgLat := float64(int(row.AvgLat*10+0.5)) / 10

		c.JSON(http.StatusOK, gin.H{
			"total_requests":          total,
			"success_count":           success,
			"error_count":             total - success,
			"success_rate":            successRate,
			"avg_latency_ms":          avgLat,
			"total_prompt_tokens":     row.Prompt,
			"total_completion_tokens": row.Complete,
			"total_tokens":            row.TotalTok,
			"active_strategies":       activeStrats,
			"active_providers":        activeProvs,
			"active_keys":             activeKeys,
		})
	})

	r.POST("/api/dashboard/clear-today", func(c *gin.Context) {
		res := db.Where("created_at >= ?", utcToday()).Delete(&models.RequestLog{})
		c.JSON(http.StatusOK, gin.H{"deleted": res.RowsAffected, "message": "Today's stats cleared"})
	})
}
