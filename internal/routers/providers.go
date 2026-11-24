// providers.go 对应 Python app/routers/providers.py（平台 CRUD 示范实现）。
//
// 端点与 Python 完全同路径同语义；/supported、/hot-providers 是静态模板
// 目录，骨架版返回空列表，移植时对应 providers.py:91-155。
package routers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/peripherals"
)

// RegisterProviders 注册 /api/providers 系列。
func RegisterProviders(r *gin.Engine, db *gorm.DB) {
	g := r.Group("/api/providers")

	g.GET("", func(c *gin.Context) {
		var list []models.Provider
		if err := db.Order("id ASC").Find(&list).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, list)
	})

	g.POST("", func(c *gin.Context) {
		var in models.Provider
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if err := db.Create(&in).Error; err != nil {
			apiError(c, http.StatusBadRequest, "创建平台失败（名称可能重复）: "+err.Error())
			return
		}
		c.JSON(http.StatusCreated, in)
	})

	g.GET("/:id", func(c *gin.Context) {
		var p models.Provider
		if err := db.First(&p, c.Param("id")).Error; err != nil {
			apiError(c, http.StatusNotFound, "平台不存在")
			return
		}
		c.JSON(http.StatusOK, p)
	})

	g.PUT("/:id", func(c *gin.Context) {
		var in models.Provider
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		var p models.Provider
		if err := db.First(&p, c.Param("id")).Error; err != nil {
			apiError(c, http.StatusNotFound, "平台不存在")
			return
		}
		// 全字段覆盖更新（PUT 语义），id/name 冲突由唯一约束兜底
		in.ID = p.ID
		if err := db.Save(&in).Error; err != nil {
			apiError(c, http.StatusBadRequest, "更新平台失败: "+err.Error())
			return
		}
		c.JSON(http.StatusOK, in)
	})

	g.DELETE("/:id", func(c *gin.Context) {
		id := c.Param("id")
		err := db.Transaction(func(tx *gorm.DB) error {
			// 级联清理：平台下所有 key / 模型 / 策略规则
			if err := tx.Where("provider_id = ?", id).Delete(&models.ApiKey{}).Error; err != nil {
				return err
			}
			if err := tx.Where("provider_id = ?", id).Delete(&models.ModelRow{}).Error; err != nil {
				return err
			}
			if err := tx.Where("provider_id = ?", id).Delete(&models.StrategyRule{}).Error; err != nil {
				return err
			}
			return tx.Delete(&models.Provider{}, id).Error
		})
		if err != nil {
			apiError(c, http.StatusInternalServerError, "删除平台失败: "+err.Error())
			return
		}
		c.Status(http.StatusNoContent)
	})

	// ---- 静态目录类端点（骨架占位）----

	g.GET("/supported", func(c *gin.Context) {
		c.JSON(http.StatusOK, peripherals.Supported(c.Query("protocol"), c.Query("search")))
	})

	g.GET("/supported/:providerID", func(c *gin.Context) {
		item, ok := peripherals.SupportedDetail(c.Param("providerID"))
		if !ok {
			apiError(c, http.StatusNotFound, "平台模板不存在")
			return
		}
		c.JSON(http.StatusOK, item)
	})

	g.GET("/hot-providers", func(c *gin.Context) {
		c.JSON(http.StatusOK, peripherals.HotProviders())
	})
}
