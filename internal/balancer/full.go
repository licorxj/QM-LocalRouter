// 完整 balancer（对应 Python app/services/balancer.py，369 行）。
// 本文件提供规则选择、key 选择、轮询计数、RPM/count 阈值、token 阈值。
package balancer

import (
	"errors"
	"math/rand"
	"sort"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/keyhealth"
	"github.com/licorxj/localrouter/internal/models"
)

// ErrNoKey 表示该 Provider 当前没有可用 key（全部失效/冷却中/未配置）。
var ErrNoKey = errors.New("该平台没有可用的 API Key")

// ---- KeyUsageTracker：每 key 的 RPM / 总次数（进程内，对齐 Python） ----

type keyUsage struct {
	rpmTimes []time.Time
	total    int
}

type KeyUsageTracker struct {
	mu    sync.Mutex
	usage map[int]*keyUsage
}

var KeyTracker = &KeyUsageTracker{usage: map[int]*keyUsage{}}

func (t *KeyUsageTracker) RecordUsage(keyID int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	u := t.usage[keyID]
	if u == nil {
		u = &keyUsage{}
		t.usage[keyID] = u
	}
	now := time.Now()
	u.rpmTimes = append(u.rpmTimes, now)
	u.total++
	cutoff := now.Add(-60 * time.Second)
	fresh := u.rpmTimes[:0]
	for _, ts := range u.rpmTimes {
		if ts.After(cutoff) {
			fresh = append(fresh, ts)
		}
	}
	u.rpmTimes = fresh
}

func (t *KeyUsageTracker) getRpm(keyID int) int {
	cutoff := time.Now().Add(-60 * time.Second)
	n := 0
	if u := t.usage[keyID]; u != nil {
		for _, ts := range u.rpmTimes {
			if ts.After(cutoff) {
				n++
			}
		}
	}
	return n
}

func (t *KeyUsageTracker) getTotal(keyID int) int {
	if u := t.usage[keyID]; u != nil {
		return u.total
	}
	return 0
}

// ---- RuleTokenTracker：每规则的 token 用量（时间窗口） ----

type ruleUsage struct {
	amount      int
	windowStart time.Time
}

type RuleTokenTracker struct {
	mu    sync.Mutex
	usage map[[2]int]*ruleUsage
}

var RuleTokens = &RuleTokenTracker{usage: map[[2]int]*ruleUsage{}}

var periodSeconds = map[string]int64{
	"per_minute": 60, "per_5min": 300, "per_day": 86400, "per_month": 2592000,
}

func windowOf(period string) time.Duration {
	sec := periodSeconds[period]
	if sec == 0 {
		sec = 86400
	}
	return time.Duration(sec) * time.Second
}

func (t *RuleTokenTracker) IsOverThreshold(strategyID, ruleID, threshold int, period string) bool {
	if threshold <= 0 {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.usage[[2]int{strategyID, ruleID}]
	if e == nil || time.Since(e.windowStart) >= windowOf(period) {
		return false
	}
	return e.amount >= threshold
}

func (t *RuleTokenTracker) RecordUsage(strategyID, ruleID, tokens int, period string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	key := [2]int{strategyID, ruleID}
	now := time.Now()
	e := t.usage[key]
	if e == nil || now.Sub(e.windowStart) >= windowOf(period) {
		t.usage[key] = &ruleUsage{amount: tokens, windowStart: now}
	} else {
		e.amount += tokens
	}
}

// ---- RotationIndex：跨请求轮询计数，5s 节流刷盘到 rotation_states ----

type rotationIndex struct {
	mu      sync.Mutex
	cache   map[string]int
	loaded  map[string]bool
	dirty   map[string]bool
	flusher bool
}

var rotations = &rotationIndex{
	cache: map[string]int{}, loaded: map[string]bool{}, dirty: map[string]bool{},
}

// Next 返回轮询下标（count % length），计数持久化到 DB。
func (ri *rotationIndex) Next(db *gorm.DB, scope string, length int) int {
	if length <= 0 {
		return 0
	}
	ri.mu.Lock()
	if !ri.loaded[scope] {
		var state models.RotationState
		if err := db.Where("scope = ?", scope).First(&state).Error; err == nil {
			ri.cache[scope] = state.RRIndex
		}
		ri.loaded[scope] = true
	}
	counter := ri.cache[scope]
	ri.cache[scope] = counter + 1
	ri.dirty[scope] = true
	ri.mu.Unlock()

	ri.scheduleFlush(db)
	return counter % length
}

func (ri *rotationIndex) scheduleFlush(db *gorm.DB) {
	ri.mu.Lock()
	if ri.flusher {
		ri.mu.Unlock()
		return
	}
	ri.flusher = true
	ri.mu.Unlock()

	// 对齐 Python 的 5s debounce：等待期间的新脏数据一并刷盘。
	go func() {
		time.Sleep(5 * time.Second)
		ri.mu.Lock()
		dirty := make([]string, 0, len(ri.dirty))
		for k := range ri.dirty {
			dirty = append(dirty, k)
		}
		ri.dirty = map[string]bool{}
		ri.flusher = false
		values := map[string]int{}
		for _, k := range dirty {
			values[k] = ri.cache[k]
		}
		ri.mu.Unlock()

		for scope, value := range values {
			var state models.RotationState
			err := db.Where("scope = ?", scope).First(&state).Error
			if err == nil {
				state.RRIndex = value
				db.Save(&state)
			} else {
				db.Create(&models.RotationState{Scope: scope, RRIndex: value})
			}
		}
		// 若刷盘期间又产生新的 dirty，重新调度
		ri.mu.Lock()
		more := len(ri.dirty) > 0
		ri.mu.Unlock()
		if more {
			ri.scheduleFlush(db)
		}
	}()
}

// ---- SelectRule：从策略的规则里按 lb_strategy 选一条 ----

// SelectRule 对应 Balancer.select_rule。excludeIDs 是本请求中已尝试的规则。
func SelectRule(db *gorm.DB, strategy *models.Strategy, excludeIDs map[int]bool) *models.StrategyRule {
	var rules []models.StrategyRule
	db.Where("strategy_id = ? AND is_active = 1", strategy.ID).Order("priority ASC, id ASC").Find(&rules)
	filtered := make([]models.StrategyRule, 0, len(rules))
	for _, r := range rules {
		if excludeIDs == nil || !excludeIDs[r.ID] {
			filtered = append(filtered, r)
		}
	}
	if len(filtered) == 0 {
		return nil
	}

	switch strategy.LBStrategy {
	case "round_robin":
		idx := rotations.Next(db, "rule_"+itoa(strategy.ID), len(filtered))
		return &filtered[idx]
	case "weighted":
		total := 0
		for _, r := range filtered {
			total += r.Weight
		}
		if total == 0 {
			return &filtered[0]
		}
		pick := rand.Float64() * float64(total)
		current := 0.0
		for i := range filtered {
			current += float64(filtered[i].Weight)
			if pick <= current {
				return &filtered[i]
			}
		}
		return &filtered[len(filtered)-1]
	case "random":
		return &filtered[rand.Intn(len(filtered))]
	case "failover", "priority":
		return &filtered[0]
	case "token_threshold":
		eligible := make([]models.StrategyRule, 0, len(filtered))
		for _, r := range filtered {
			if !RuleTokens.IsOverThreshold(strategy.ID, r.ID, strategy.RuleTokenThreshold, strategy.RuleTokenPeriod) {
				eligible = append(eligible, r)
			}
		}
		if len(eligible) == 0 {
			eligible = filtered
		}
		return &eligible[0]
	}
	return &filtered[0]
}

// ---- SelectKey：按平台 key 策略选一个可用 key ----

// SelectKeyForProvider 对应 Balancer.select_key（keyPolicy 传 provider 的 key_* 配置，
// strategy 为 nil 时退化为 weighted random）。
func SelectKeyForProvider(db *gorm.DB, providerID int, strategy *models.Strategy, keyPolicyKeyStrategy, keyPolicySwitchMode string, rpmThreshold, countThreshold int) (*models.ApiKey, error) {
	var allKeys []models.ApiKey
	now := time.Now().Unix()
	if err := db.Where(
		"provider_id = ? AND status IN ?", providerID,
		[]string{"active", "untested", "rate_limited"},
	).Order("id ASC").Find(&allKeys).Error; err != nil {
		return nil, err
	}

	var keys, cooling []models.ApiKey
	revived := false
	for _, k := range allKeys {
		if k.Status == "rate_limited" {
			if k.CooldownUntil > now {
				cooling = append(cooling, k)
				continue
			}
			if keyhealth.ReviveExpiredCooldown(&k) {
				revived = true
			}
		}
		keys = append(keys, k)
	}
	if revived {
		// 回写复活状态
		for i := range keys {
			if keys[i].Status == "active" {
				db.Save(&keys[i])
			}
		}
	}
	if len(keys) == 0 && len(cooling) == 0 {
		return nil, ErrNoKey
	}

	method, switchMode := keyPolicyKeyStrategy, keyPolicySwitchMode
	if method == "" {
		method = "round_robin"
	}
	// 阈值过滤
	var eligible []models.ApiKey
	if switchMode == "rpm_threshold" || switchMode == "both" {
		for _, k := range keys {
			if KeyTracker.getRpm(k.ID) < rpmThreshold || rpmThreshold <= 0 {
				eligible = append(eligible, k)
			}
		}
	} else if switchMode == "count_threshold" {
		for _, k := range keys {
			if KeyTracker.getTotal(k.ID) < countThreshold || countThreshold <= 0 {
				eligible = append(eligible, k)
			}
		}
	} else {
		eligible = append(eligible, keys...)
	}
	if len(eligible) == 0 {
		eligible = keys
	}

	var selected *models.ApiKey
	switch method {
	case "round_robin":
		if len(eligible) > 0 {
			idx := rotations.Next(db, "key_"+itoa(providerID), len(eligible))
			selected = &eligible[idx]
		}
	case "random":
		if len(eligible) > 0 {
			selected = &eligible[rand.Intn(len(eligible))]
		}
	case "failover":
		pool := append(append([]models.ApiKey{}, eligible...), cooling...)
		sort.SliceStable(pool, func(i, j int) bool {
			ci, cj := coolingRank(&pool[i], now), coolingRank(&pool[j], now)
			if ci != cj {
				return ci < cj
			}
			return pool[i].ID < pool[j].ID
		})
		if len(pool) > 0 {
			selected = &pool[0]
		}
	default:
		total := 0
		for _, k := range eligible {
			total += k.Weight
		}
		if total == 0 && len(eligible) > 0 {
			selected = &eligible[0]
		} else if total > 0 {
			pick := rand.Float64() * float64(total)
			current := 0.0
			for i := range eligible {
				current += float64(eligible[i].Weight)
				if pick <= current {
					selected = &eligible[i]
					break
				}
			}
		}
	}
	if selected != nil {
		KeyTracker.RecordUsage(selected.ID)
	}
	return selected, nil
}

func coolingRank(k *models.ApiKey, now int64) int {
	if k.Status == "rate_limited" && k.CooldownUntil > now {
		return 1
	}
	return 0
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := []byte{}
	neg := n < 0
	if neg {
		n = -n
	}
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
