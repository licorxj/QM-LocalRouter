package plugins

import (
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/scheduler"
	"github.com/licorxj/localrouter/internal/types"
)

// ExecuteTask 执行一次定时任务并写运行记录（对应 script_task_runner.execute_task）。
func ExecuteTask(db *gorm.DB, task *models.ScheduledTask, trigger string) models.ScheduledTaskRun {
	params := map[string]any{}
	if task.ParamsJSON != "" {
		_ = json.Unmarshal([]byte(task.ParamsJSON), &params)
	}
	result := RunPlugin(task.PluginID, params)
	run := models.ScheduledTaskRun{
		TaskID: task.ID, TaskName: task.Name, PluginID: task.PluginID,
		Trigger: trigger, OK: result.OK, Error: truncateRunError(result.Error),
		Result: resultString(result.Result), Elapsed: result.Elapsed,
		FiredAt: types.Now(),
	}
	_ = db.Create(&run).Error
	now := types.Now()
	task.LastRunAt = &now
	ok := result.OK
	task.LastOK = &ok
	task.NextRunAt = nextRun(task, now.Time)
	_ = db.Save(task).Error
	return run
}

func truncateRunError(s string) string {
	if len(s) > 500 {
		return s[:500]
	}
	return s
}

func resultString(v any) string {
	if v == nil {
		return ""
	}
	b, _ := json.Marshal(v)
	s := string(b)
	if len(s) > 4000 {
		return s[:4000]
	}
	return s
}

func nextRun(task *models.ScheduledTask, base time.Time) string {
	switch task.ScheduleType {
	case "once":
		return task.RunAt
	case "interval":
		minutes := task.IntervalMinutes
		if minutes < 1 {
			minutes = 60
		}
		return base.Add(time.Duration(minutes) * time.Minute).Format("2006-01-02 15:04")
	case "cron":
		f := scheduler.ParseCron(task.CronExpr)
		if f == nil {
			return ""
		}
		for d := 0; d <= 366; d++ {
			day := base.AddDate(0, 0, d)
			for _, h := range scheduler.SortedValues(f.Hour) {
				for _, mi := range scheduler.SortedValues(f.Minute) {
					cand := time.Date(day.Year(), day.Month(), day.Day(), h, mi, 0, 0, base.Location())
					if cand.After(base) && f.Matches(cand) {
						return cand.Format("2006-01-02 15:04")
					}
				}
			}
		}
	}
	return ""
}

var (
	loopOnce   sync.Once
	slotMu     sync.Mutex
	firedSlots = map[string]bool{}
)

// StartScheduler 启动进程内定时扫描循环（对应 script_scheduler.start）。
func StartScheduler(db *gorm.DB) {
	if db == nil {
		return
	}
	loopOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(20 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				tick(db)
			}
		}()
	})
}

func tick(db *gorm.DB) {
	var tasks []models.ScheduledTask
	if err := db.Where("enabled = ?", true).Find(&tasks).Error; err != nil {
		return
	}
	now := time.Now()
	for i := range tasks {
		task := &tasks[i]
		if !isDue(task, now) {
			continue
		}
		slot := task.ScheduleType + ":" + strconv.Itoa(task.ID) + ":" + now.Format("2006-01-02 15:04")
		slotMu.Lock()
		seen := firedSlots[slot]
		if !seen {
			firedSlots[slot] = true
		}
		slotMu.Unlock()
		if seen {
			continue
		}
		ExecuteTask(db, task, "cron")
	}
}

func isDue(task *models.ScheduledTask, now time.Time) bool {
	switch task.ScheduleType {
	case "cron":
		f := scheduler.ParseCron(task.CronExpr)
		return f != nil && f.Matches(now)
	case "interval":
		if task.LastRunAt == nil {
			return true
		}
		minutes := task.IntervalMinutes
		if minutes < 1 {
			minutes = 60
		}
		return !now.Before(task.LastRunAt.Time.Add(time.Duration(minutes) * time.Minute))
	case "once":
		if task.LastRunAt != nil {
			return false
		}
		at, err := time.ParseInLocation("2006-01-02 15:04", task.RunAt, now.Location())
		return err == nil && !now.Before(at)
	}
	return false
}
