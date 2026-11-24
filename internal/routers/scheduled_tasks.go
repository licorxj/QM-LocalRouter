// scheduled_tasks.go 对应 Python app/routers/scheduled_tasks.py（任务 CRUD + 执行）。
package routers

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/plugins"
	"github.com/licorxj/localrouter/internal/scheduler"
	"github.com/licorxj/localrouter/internal/types"
)

func taskToOut(t *models.ScheduledTask) gin.H {
	var lastRun any
	if t.LastRunAt != nil {
		lastRun = types.PyStr(*t.LastRunAt)
	}
	var lastOK any
	if t.LastOK != nil {
		lastOK = *t.LastOK
	}
	return gin.H{
		"id": t.ID, "name": t.Name, "plugin_id": t.PluginID,
		"params": t.ParamsJSON, "account_ids": t.AccountIDsJSON,
		"all_accounts": t.AllAccounts, "schedule_type": t.ScheduleType,
		"cron_expr": t.CronExpr, "interval_minutes": t.IntervalMinutes,
		"run_at": t.RunAt, "enabled": t.Enabled, "last_run_at": lastRun,
		"next_run_at": t.NextRunAt, "last_ok": lastOK,
		"created_at": types.PyStr(t.CreatedAt), "updated_at": types.PyStr(t.UpdatedAt),
	}
}

type taskInput struct {
	Name            string   `json:"name"`
	PluginID        string   `json:"plugin_id"`
	Params          any      `json:"params"`
	AccountIDs      []string `json:"account_ids"`
	AllAccounts     bool     `json:"all_accounts"`
	ScheduleType    string   `json:"schedule_type"`
	CronExpr        string   `json:"cron_expr"`
	IntervalMinutes int      `json:"interval_minutes"`
	RunAt           string   `json:"run_at"`
	Enabled         *bool    `json:"enabled"`
}

func validateTask(in taskInput) string {
	if in.PluginID == "" {
		return "缺少插件 id"
	}
	if in.ScheduleType == "" {
		return "排程类型必须为 cron / interval / once"
	}
	switch in.ScheduleType {
	case "cron":
		if !scheduler.ValidateCron(in.CronExpr) {
			return "cron 表达式无效（需要 5 段：分 时 日 月 周）"
		}
	case "interval":
		if in.IntervalMinutes < 1 && in.IntervalMinutes != 0 {
			return "间隔分钟数必须 >= 1"
		}
	case "once":
		if _, err := time.Parse("2006-01-02 15:04", in.RunAt); err != nil {
			return "一次性任务时间格式应为 YYYY-MM-DD HH:MM"
		}
	default:
		return "排程类型必须为 cron / interval / once"
	}
	return ""
}

func applyTask(t *models.ScheduledTask, in taskInput) {
	t.Name = in.Name
	if t.Name == "" {
		t.Name = in.PluginID
	}
	t.PluginID = in.PluginID
	params, _ := json.Marshal(in.Params)
	if in.Params == nil {
		params = []byte("{}")
	}
	t.ParamsJSON = string(params)
	accs, _ := json.Marshal(in.AccountIDs)
	if in.AccountIDs == nil {
		accs = []byte("[]")
	}
	t.AccountIDsJSON = string(accs)
	t.AllAccounts = in.AllAccounts
	t.ScheduleType = in.ScheduleType
	t.CronExpr = in.CronExpr
	t.IntervalMinutes = in.IntervalMinutes
	if t.IntervalMinutes == 0 {
		t.IntervalMinutes = 60
	}
	t.RunAt = in.RunAt
	t.Enabled = true
	if in.Enabled != nil {
		t.Enabled = *in.Enabled
	}
	t.NextRunAt = computeNextRun(t)
}

// computeNextRun 对应 sched.compute_next_run。
func computeNextRun(t *models.ScheduledTask) string {
	switch t.ScheduleType {
	case "once":
		return t.RunAt
	case "interval":
		base := time.Now()
		if t.LastRunAt != nil {
			base = t.LastRunAt.Time
		}
		return base.Add(time.Duration(t.IntervalMinutes) * time.Minute).Format("2006-01-02 15:04")
	case "cron":
		f := scheduler.ParseCron(t.CronExpr)
		if f == nil {
			return ""
		}
		now := time.Now()
		for d := 0; d <= 366; d++ {
			day := now.AddDate(0, 0, d)
			for _, h := range scheduler.SortedValues(f.Hour) {
				for _, mi := range scheduler.SortedValues(f.Minute) {
					cand := time.Date(day.Year(), day.Month(), day.Day(), h, mi, 0, 0, now.Location())
					if cand.After(now) && f.Matches(cand) {
						return cand.Format("2006-01-02 15:04")
					}
				}
			}
		}
	}
	return ""
}

// RegisterScheduledTasks 注册 /api/scheduled-tasks。
func RegisterScheduledTasks(r *gin.Engine, db *gorm.DB) {
	g := r.Group("/api/scheduled-tasks")

	// 用 catch-all 兼容 /runs、/stats 与 /{taskID}/runs（Gin 不允许静态段与通配符同层）。
	g.GET("/*rest", func(c *gin.Context) {
		rest := strings.Trim(c.Param("rest"), "/")
		switch {
		case rest == "":
			var list []models.ScheduledTask
			db.Order("id DESC").Find(&list)
			out := []gin.H{}
			for i := range list {
				out = append(out, taskToOut(&list[i]))
			}
			c.JSON(http.StatusOK, gin.H{"ok": true, "tasks": out})
		case rest == "runs":
			writeTaskRuns(c, db, 0, 200)
		case rest == "stats":
			var total, ok, failed int64
			db.Model(&models.ScheduledTaskRun{}).Count(&total)
			db.Model(&models.ScheduledTaskRun{}).Where("ok = ?", true).Count(&ok)
			db.Model(&models.ScheduledTaskRun{}).Where("ok = ?", false).Count(&failed)
			c.JSON(http.StatusOK, gin.H{"ok": true, "total": total, "success": ok, "failed": failed})
		case strings.HasSuffix(rest, "/runs"):
			parts := strings.Split(rest, "/")
			if len(parts) == 2 {
				if taskID, err := strconv.Atoi(parts[0]); err == nil {
					writeTaskRuns(c, db, taskID, 100)
					return
				}
			}
			apiError(c, http.StatusNotFound, "not found")
		default:
			apiError(c, http.StatusNotFound, "not found")
		}
	})

	g.POST("", func(c *gin.Context) {
		var in taskInput
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if msg := validateTask(in); msg != "" {
			apiError(c, http.StatusBadRequest, msg)
			return
		}
		t := models.ScheduledTask{}
		applyTask(&t, in)
		if err := db.Create(&t).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusCreated, gin.H{"ok": true, "task": taskToOut(&t)})
	})

	g.PUT("/:taskID", func(c *gin.Context) {
		var t models.ScheduledTask
		if err := db.First(&t, c.Param("taskID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "任务不存在")
			return
		}
		var in taskInput
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if msg := validateTask(in); msg != "" {
			apiError(c, http.StatusBadRequest, msg)
			return
		}
		applyTask(&t, in)
		db.Save(&t)
		c.JSON(http.StatusOK, gin.H{"ok": true, "task": taskToOut(&t)})
	})

	g.DELETE("/:taskID", func(c *gin.Context) {
		id := c.Param("taskID")
		db.Where("task_id = ?", id).Delete(&models.ScheduledTaskRun{})
		db.Delete(&models.ScheduledTask{}, id)
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	g.POST("/:taskID/toggle", func(c *gin.Context) {
		var t models.ScheduledTask
		if err := db.First(&t, c.Param("taskID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "任务不存在")
			return
		}
		t.Enabled = !t.Enabled
		t.NextRunAt = computeNextRun(&t)
		db.Save(&t)
		c.JSON(http.StatusOK, gin.H{"ok": true, "task": taskToOut(&t)})
	})

	g.POST("/:taskID/run", func(c *gin.Context) {
		var t models.ScheduledTask
		if err := db.First(&t, c.Param("taskID")).Error; err != nil {
			apiError(c, http.StatusNotFound, "任务不存在")
			return
		}
		run := plugins.ExecuteTask(db, &t, "manual")
		c.JSON(http.StatusOK, gin.H{"ok": run.OK, "run": taskRunToOut(&run), "task": taskToOut(&t)})
	})
}

func taskRunToOut(rn *models.ScheduledTaskRun) gin.H {
	return gin.H{
		"id": rn.ID, "task_id": rn.TaskID, "task_name": rn.TaskName,
		"plugin_id": rn.PluginID, "trigger": rn.Trigger,
		"account_id": rn.AccountID, "account_name": rn.AccountName,
		"ok": rn.OK, "result": rn.Result, "error": rn.Error,
		"elapsed": rn.Elapsed, "fired_at": types.PyStr(rn.FiredAt),
	}
}

func writeTaskRuns(c *gin.Context, db *gorm.DB, taskID, limit int) {
	var runs []models.ScheduledTaskRun
	q := db.Order("id DESC")
	if taskID > 0 {
		q = q.Where("task_id = ?", taskID)
	}
	q.Limit(limit).Find(&runs)
	out := []gin.H{}
	for i := range runs {
		out = append(out, taskRunToOut(&runs[i]))
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "runs": out})
}
