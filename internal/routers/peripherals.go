// peripherals.go 对应 Python 的 monitor / update / cloud / free_models /
// online_providers 周边端点。
package routers

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/monitorbus"
	"github.com/licorxj/localrouter/internal/peripherals"
	"github.com/licorxj/localrouter/internal/types"
)

// RegisterPeripherals 注册周边端点。
func RegisterPeripherals(r *gin.Engine, db *gorm.DB) {
	r.GET("/api/monitor/recent", func(c *gin.Context) {
		since := time.Now().Add(-5 * time.Hour).Format("2006-01-02 15:04:05")
		var rows []models.RequestLog
		db.Where("created_at >= ?", since).Order("id DESC").Limit(200).Find(&rows)
		logs := []gin.H{}
		for _, row := range rows {
			logs = append(logs, gin.H{
				"id": row.ID, "client_ip": row.ClientIP, "strategy_id": row.StrategyID,
				"provider_id": row.ProviderID, "model": row.ModelUsed,
				"status_code": row.StatusCode, "latency_ms": row.LatencyMs,
				"total_tokens": row.TotalTokens, "key_alias": "",
				"error_message": row.ErrorMessage, "created_at": types.PyStr(row.CreatedAt),
			})
		}
		type stats struct {
			Model    string
			Requests int64
			Tokens   int64
		}
		var aggregated []stats
		db.Model(&models.RequestLog{}).
			Select("model_used as model, count(*) as requests, coalesce(sum(total_tokens),0) as tokens").
			Where("created_at >= ? AND model_used <> ''", since).
			Group("model_used").Scan(&aggregated)
		modelStats := []gin.H{}
		for _, s := range aggregated {
			modelStats = append(modelStats, gin.H{"model": s.Model, "requests": s.Requests, "tokens": s.Tokens})
		}
		c.JSON(http.StatusOK, gin.H{"window_hours": 5, "logs": logs, "model_stats": modelStats})
	})

	r.GET("/api/monitor/stream", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		events, unsubscribe := monitorbus.Subscribe()
		defer unsubscribe()
		keepAlive := time.NewTicker(10 * time.Second)
		defer keepAlive.Stop()
		_, _ = io.WriteString(c.Writer, ": connected\n\n")
		c.Writer.Flush()
		c.Stream(func(w io.Writer) bool {
			select {
			case <-c.Request.Context().Done():
				return false
			case event, ok := <-events:
				if !ok {
					return false
				}
				b, _ := json.Marshal(event)
				c.SSEvent("", string(b))
				return true
			case <-keepAlive.C:
				_, _ = io.WriteString(w, ": ping\n\n")
				return true
			}
		})
	})

	r.GET("/api/update/check", func(c *gin.Context) {
		c.JSON(http.StatusOK, peripherals.UpdateCheck(c.Query("fetch") != "false"))
	})
	r.POST("/api/update/apply", func(c *gin.Context) {
		var in struct {
			Asset  string `json:"asset"`
			DryRun bool   `json:"dry_run"`
		}
		_ = c.ShouldBindJSON(&in)
		c.JSON(http.StatusOK, peripherals.UpdateApply(in.Asset, in.DryRun))
	})
	r.GET("/api/update/status", func(c *gin.Context) {
		c.JSON(http.StatusOK, peripherals.UpdateStatus())
	})

	r.GET("/api/cloud/meta", func(c *gin.Context) {
		c.JSON(http.StatusOK, peripherals.CloudMeta(c.Query("force") == "true"))
	})

	g := r.Group("/api/providers")
	g.GET("/online-providers", func(c *gin.Context) {
		c.JSON(http.StatusOK, peripherals.OnlineProviders())
	})
	g.POST("/online-providers/refresh", func(c *gin.Context) {
		info := peripherals.OnlineProviders()
		c.JSON(http.StatusOK, info)
	})
	g.GET("/free-models", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"channels": peripherals.FreeChannels(c.Query("force") == "true")})
	})
	g.POST("/free-models/join", func(c *gin.Context) {
		var in struct {
			ChannelID      string `json:"channel_id"`
			GatewayBaseURL string `json:"gateway_base_url"`
			GatewayKey     string `json:"gateway_key"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		channel, ok := peripherals.FindFreeChannel(in.ChannelID)
		if !ok {
			apiError(c, http.StatusNotFound, "Free channel '"+in.ChannelID+"' not found")
			return
		}
		if channel["ok"] != true {
			apiError(c, http.StatusBadGateway, "渠道清单拉取失败，请稍后重试")
			return
		}
		if err := peripherals.JoinFreeChannel(db, channel, in.GatewayBaseURL, in.GatewayKey); err != nil {
			apiError(c, http.StatusBadRequest, err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "channel": channel})
	})
}
