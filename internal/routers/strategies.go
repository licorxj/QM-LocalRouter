// strategies.go 对应 Python app/routers/strategies.py（266 行）。
// 策略 CRUD + 规则嵌套写事务（对齐 Python rules 整体替换语义）。
package routers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/types"
)

// strategyOut 对应 Python _build_response：规则带 model_name。
func strategyOut(db *gorm.DB, s *models.Strategy, rules []models.StrategyRule) gin.H {
	modelNames := map[int]string{}
	if len(rules) > 0 {
		var ms []models.ModelRow
		db.Find(&ms)
		for _, m := range ms {
			modelNames[m.ID] = m.ModelID
		}
	}
	rulesOut := make([]gin.H, 0, len(rules))
	for _, r := range rules {
		name := modelNames[r.ModelID]
		if name == "" {
			name = itoa(r.ModelID)
		}
		rulesOut = append(rulesOut, gin.H{
			"id": r.ID, "strategy_id": r.StrategyID, "provider_id": r.ProviderID,
			"model_id": r.ModelID, "priority": r.Priority, "weight": r.Weight,
			"model_name": name, "is_active": r.IsActive,
		})
	}
	return gin.H{
		"id": s.ID, "name": s.Name, "description": s.Description,
		"lb_strategy": s.LBStrategy, "key_strategy": defaultStr(s.KeyStrategy, "round_robin"),
		"key_switch_mode": defaultStr(s.KeySwitchMode, "none"),
		"key_rpm_threshold": s.KeyRPMThreshold, "key_count_threshold": s.KeyCountThreshold,
		"rule_token_threshold": s.RuleTokenThreshold, "rule_token_period": defaultStr(s.RuleTokenPeriod, "per_day"),
		"is_active": s.IsActive, "timeout": s.Timeout, "retry_count": s.RetryCount,
		"created_at": types.PyStr(s.CreatedAt), "updated_at": types.PyStr(s.UpdatedAt),
		"rules": rulesOut,
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	buf := make([]byte, 0, 20)
	for n > 0 {
		buf = append(buf, byte('0'+n%10))
		n /= 10
	}
	if neg {
		buf = append(buf, '-')
	}
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf)
}

func rulesFor(db *gorm.DB, strategyID int) []models.StrategyRule {
	var rules []models.StrategyRule
	db.Where("strategy_id = ?", strategyID).Order("id ASC").Find(&rules)
	return rules
}

// RegisterStrategies 注册 /api/strategies。
func RegisterStrategies(r *gin.Engine, db *gorm.DB) {
	g := r.Group("/api/strategies")

	g.GET("", func(c *gin.Context) {
		var list []models.Strategy
		if err := db.Order("id ASC").Find(&list).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]gin.H, 0, len(list))
		for i := range list {
			out = append(out, strategyOut(db, &list[i], rulesFor(db, list[i].ID)))
		}
		c.JSON(http.StatusOK, out)
	})

	g.POST("", func(c *gin.Context) {
		var in struct {
			Name              string `json:"name"`
			Description       string `json:"description"`
			LBStrategy        string `json:"lb_strategy"`
			KeyStrategy       string `json:"key_strategy"`
			KeySwitchMode     string `json:"key_switch_mode"`
			KeyRPMThreshold   int    `json:"key_rpm_threshold"`
			KeyCountThreshold int    `json:"key_count_threshold"`
			IsActive          *bool  `json:"is_active"`
			Timeout           int    `json:"timeout"`
			RetryCount        int    `json:"retry_count"`
			Rules             []struct {
				ProviderID int  `json:"provider_id"`
				ModelID    int  `json:"model_id"`
				Priority   int  `json:"priority"`
				Weight     int  `json:"weight"`
				IsActive   bool `json:"is_active"`
			} `json:"rules"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		s := models.Strategy{
			Name: in.Name, Description: in.Description,
			LBStrategy: defaultStr(in.LBStrategy, "round_robin"),
			KeyStrategy: defaultStr(in.KeyStrategy, "round_robin"),
			KeySwitchMode: defaultStr(in.KeySwitchMode, "none"),
			KeyRPMThreshold: in.KeyRPMThreshold, KeyCountThreshold: in.KeyCountThreshold,
			IsActive: true, Timeout: in.Timeout, RetryCount: in.RetryCount,
		}
		if s.Timeout == 0 {
			s.Timeout = 120
		}
		if s.RetryCount == 0 {
			s.RetryCount = 2
		}
		if in.IsActive != nil {
			s.IsActive = *in.IsActive
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&s).Error; err != nil {
				return err
			}
			for _, r := range in.Rules {
				weight := r.Weight
				if weight == 0 {
					weight = 1
				}
				rr := models.StrategyRule{
					StrategyID: s.ID, ProviderID: r.ProviderID, ModelID: r.ModelID,
					Priority: r.Priority, Weight: weight, IsActive: r.IsActive,
				}
				if err := tx.Create(&rr).Error; err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			apiError(c, http.StatusBadRequest, "创建策略失败: "+err.Error())
			return
		}
		c.JSON(http.StatusCreated, strategyOut(db, &s, rulesFor(db, s.ID)))
	})

	g.GET("/:strategyID", func(c *gin.Context) {
		var s models.Strategy
		if err := db.First(&s, c.Param("strategyID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Strategy not found")
			return
		}
		c.JSON(http.StatusOK, strategyOut(db, &s, rulesFor(db, s.ID)))
	})

	g.PUT("/:strategyID", func(c *gin.Context) {
		var s models.Strategy
		if err := db.First(&s, c.Param("strategyID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Strategy not found")
			return
		}
		var raw map[string]any
		if err := c.ShouldBindJSON(&raw); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		applyStrategyUpdate(&s, raw)

		// rules 非 nil 时整体替换（对齐 Python sa_delete + 重建）
		var rules []models.StrategyRule
		if rulesRaw, ok := raw["rules"]; ok {
			arr, _ := rulesRaw.([]any)
			for _, rv := range arr {
				m, ok := rv.(map[string]any)
				if !ok {
					continue
				}
				r := models.StrategyRule{StrategyID: s.ID, IsActive: true, Weight: 1}
				if v, ok := m["provider_id"].(float64); ok {
					r.ProviderID = int(v)
				}
				if v, ok := m["model_id"].(float64); ok {
					r.ModelID = int(v)
				}
				if v, ok := m["priority"].(float64); ok {
					r.Priority = int(v)
				}
				if v, ok := m["weight"].(float64); ok && v != 0 {
					r.Weight = int(v)
				}
				if v, ok := m["is_active"].(bool); ok {
					r.IsActive = v
				}
				rules = append(rules, r)
			}
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			if _, hasRules := raw["rules"]; hasRules {
				if err := tx.Where("strategy_id = ?", s.ID).Delete(&models.StrategyRule{}).Error; err != nil {
					return err
				}
				for i := range rules {
					if err := tx.Create(&rules[i]).Error; err != nil {
						return err
					}
				}
			}
			return tx.Save(&s).Error
		})
		if err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, strategyOut(db, &s, rulesFor(db, s.ID)))
	})

	g.DELETE("/:strategyID", func(c *gin.Context) {
		id := c.Param("strategyID")
		err := db.Transaction(func(tx *gorm.DB) error {
			tx.Where("strategy_id = ?", id).Delete(&models.StrategyRule{})
			return tx.Delete(&models.Strategy{}, id).Error
		})
		if err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.Status(http.StatusNoContent)
	})

	// ---- 单条规则 CRUD ----
	g.POST("/:strategyID/rules", func(c *gin.Context) {
		var s models.Strategy
		if err := db.First(&s, c.Param("strategyID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Strategy not found")
			return
		}
		var r models.StrategyRule
		if err := c.ShouldBindJSON(&r); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		r.ID = 0
		r.StrategyID = s.ID
		if r.Weight == 0 {
			r.Weight = 1
		}
		db.Create(&r)
		c.JSON(http.StatusCreated, r)
	})

	g.PUT("/rules/:ruleID", func(c *gin.Context) {
		var r models.StrategyRule
		if err := db.First(&r, c.Param("ruleID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Rule not found")
			return
		}
		var in map[string]any
		c.ShouldBindJSON(&in)
		if v, ok := in["provider_id"].(float64); ok {
			r.ProviderID = int(v)
		}
		if v, ok := in["model_id"].(float64); ok {
			r.ModelID = int(v)
		}
		if v, ok := in["priority"].(float64); ok {
			r.Priority = int(v)
		}
		if v, ok := in["weight"].(float64); ok {
			r.Weight = int(v)
		}
		if v, ok := in["is_active"].(bool); ok {
			r.IsActive = v
		}
		db.Save(&r)
		c.JSON(http.StatusOK, r)
	})

	g.DELETE("/rules/:ruleID", func(c *gin.Context) {
		var r models.StrategyRule
		if err := db.First(&r, c.Param("ruleID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "Rule not found")
			return
		}
		db.Delete(&r)
		c.Status(http.StatusNoContent)
	})
}

func applyStrategyUpdate(s *models.Strategy, in map[string]any) {
	getStr := func(k string, dst *string) {
		if v, ok := in[k].(string); ok {
			*dst = v
		}
	}
	getInt := func(k string, dst *int) {
		if v, ok := in[k].(float64); ok {
			*dst = int(v)
		}
	}
	getBool := func(k string, dst *bool) {
		if v, ok := in[k].(bool); ok {
			*dst = v
		}
	}
	getStr("name", &s.Name)
	getStr("description", &s.Description)
	getStr("lb_strategy", &s.LBStrategy)
	getStr("key_strategy", &s.KeyStrategy)
	getStr("key_switch_mode", &s.KeySwitchMode)
	getStr("rule_token_period", &s.RuleTokenPeriod)
	getInt("key_rpm_threshold", &s.KeyRPMThreshold)
	getInt("key_count_threshold", &s.KeyCountThreshold)
	getInt("rule_token_threshold", &s.RuleTokenThreshold)
	getInt("timeout", &s.Timeout)
	getInt("retry_count", &s.RetryCount)
	getBool("is_active", &s.IsActive)
}
