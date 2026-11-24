// conversations.go 对应 Python app/routers/conversations.py。
// 注意：Python 端时间用 str(datetime) 序列化（空格分隔），前端按该格式展示。
package routers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/types"
)

func convToOut(c *models.Conversation) gin.H {
	return gin.H{
		"id": c.ID, "title": c.Title, "strategy_name": c.StrategyName,
		"chat_mode": c.ChatMode, "stream_mode": c.StreamMode,
		"model_used": c.ModelUsed, "provider_used": c.ProviderUsed,
		"messages": c.Messages,
		"created_at": types.PyStr(c.CreatedAt), "updated_at": types.PyStr(c.UpdatedAt),
	}
}

// RegisterConversations 注册 /api/conversations。
func RegisterConversations(r *gin.Engine, db *gorm.DB) {
	r.GET("/api/conversations", func(c *gin.Context) {
		var list []models.Conversation
		if err := db.Order("updated_at DESC").Find(&list).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]gin.H, 0, len(list))
		for i := range list {
			out = append(out, convToOut(&list[i]))
		}
		c.JSON(http.StatusOK, out)
	})

	r.POST("/api/conversations", func(c *gin.Context) {
		var in struct {
			Title        string `json:"title"`
			StrategyName string `json:"strategy_name"`
			ChatMode     string `json:"chat_mode"`
			StreamMode   *bool  `json:"stream_mode"`
			ModelUsed    string `json:"model_used"`
			ProviderUsed string `json:"provider_used"`
			Messages     string `json:"messages"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		conv := models.Conversation{
			Title: defaultStr(in.Title, "New Chat"), StrategyName: in.StrategyName,
			ChatMode: defaultStr(in.ChatMode, "strategy"), StreamMode: true,
			ModelUsed: in.ModelUsed, ProviderUsed: in.ProviderUsed,
			Messages: defaultStr(in.Messages, "[]"),
		}
		if in.StreamMode != nil {
			conv.StreamMode = *in.StreamMode
		}
		if err := db.Create(&conv).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, convToOut(&conv))
	})

	r.PUT("/api/conversations/:convID", func(c *gin.Context) {
		var conv models.Conversation
		if err := db.First(&conv, c.Param("convID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Conversation not found")
			return
		}
		var in map[string]any
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if v, ok := in["title"].(string); ok {
			conv.Title = v
		}
		if v, ok := in["strategy_name"].(string); ok {
			conv.StrategyName = v
		}
		if v, ok := in["chat_mode"].(string); ok {
			conv.ChatMode = v
		}
		if v, ok := in["stream_mode"].(bool); ok {
			conv.StreamMode = v
		}
		if v, ok := in["model_used"].(string); ok {
			conv.ModelUsed = v
		}
		if v, ok := in["provider_used"].(string); ok {
			conv.ProviderUsed = v
		}
		if v, ok := in["messages"].(string); ok {
			conv.Messages = v
		}
		if err := db.Save(&conv).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, convToOut(&conv))
	})

	r.DELETE("/api/conversations/:convID", func(c *gin.Context) {
		var conv models.Conversation
		if err := db.First(&conv, c.Param("convID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Conversation not found")
			return
		}
		db.Delete(&conv)
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
}
