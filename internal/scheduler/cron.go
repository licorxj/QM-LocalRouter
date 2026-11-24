// Package scheduler 对应 Python app/services/script_scheduler.py。
// 5 段 cron 解析器（无第三方依赖）+ 进程内定时扫描循环。
package scheduler

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// CronFields 是解析后的 5 段 cron 字段。
type CronFields struct {
	Minute, Hour, Dom, Mon, Dow map[int]bool
}

// cronField 解析单段（支持 * / , - 与 */step）。
func cronField(spec string, lo, hi int) map[int]bool {
	out := map[int]bool{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		step := 1
		hasStep := strings.Contains(part, "/")
		if hasStep {
			pieces := strings.SplitN(part, "/", 2)
			part = pieces[0]
			if n, err := strconv.Atoi(pieces[1]); err == nil {
				step = n
			}
			if step < 1 {
				step = 1
			}
		}
		var values []int
		switch {
		case part == "*":
			for i := lo; i <= hi; i++ {
				values = append(values, i)
			}
		case strings.Contains(part, "-"):
			pieces := strings.SplitN(part, "-", 2)
			a, e1 := strconv.Atoi(pieces[0])
			b, e2 := strconv.Atoi(pieces[1])
			if e1 != nil || e2 != nil {
				return nil
			}
			if a > b {
				a, b = b, a
			}
			for i := max(lo, a); i <= min(hi, b); i++ {
				values = append(values, i)
			}
		default:
			v, err := strconv.Atoi(part)
			if err != nil || v < lo || v > hi {
				return nil
			}
			if hasStep {
				for i := v; i <= hi; i++ {
					values = append(values, i)
				}
			} else {
				values = append(values, v)
			}
		}
		for _, x := range values {
			if (x-lo)%step == 0 {
				out[x] = true
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ParseCron 对应 _cron_fields。
func ParseCron(expr string) *CronFields {
	parts := strings.Fields(expr)
	if len(parts) != 5 {
		return nil
	}
	f := &CronFields{
		Minute: cronField(parts[0], 0, 59),
		Hour:   cronField(parts[1], 0, 23),
		Dom:    cronField(parts[2], 1, 31),
		Mon:    cronField(parts[3], 1, 12),
		Dow:    cronField(parts[4], 0, 6),
	}
	if f.Minute == nil || f.Hour == nil || f.Dom == nil || f.Mon == nil || f.Dow == nil {
		return nil
	}
	return f
}

// ValidateCron 对应 validate_cron。
func ValidateCron(expr string) bool { return ParseCron(expr) != nil }

// Matches 对应 _cron_matches：Python weekday 0=周一 → cron 0=周日。
func (f *CronFields) Matches(t time.Time) bool {
	if !f.Minute[t.Minute()] || !f.Hour[t.Hour()] || !f.Mon[int(t.Month())] || !f.Dom[t.Day()] {
		return false
	}
	cronDow := (int(t.Weekday()) + 1) % 7 // Go Sunday=0 → cron Sunday=0
	return f.Dow[cronDow]
}

// SortedValues 返回字段的有序值（测试/展示用）。
func SortedValues(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for v := range m {
		out = append(out, v)
	}
	sort.Ints(out)
	return out
}

func max(a, b int) int { if a > b { return a }; return b }
func min(a, b int) int { if a < b { return a }; return b }
