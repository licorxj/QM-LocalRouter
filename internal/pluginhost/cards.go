package pluginhost

import (
	"strconv"
	"time"
)

var claimable = map[string]bool{
	"workbuddy": true, "workbuddyai": true,
	"trae": true, "traecn": true,
	"doubaowork": true, "dola": true,
}

var workbuddyApps = map[string]bool{"workbuddy": true, "workbuddyai": true}
var traeApps = map[string]bool{"trae": true, "traecn": true}
var doubaoApps = map[string]bool{"doubaowork": true, "dola": true}
var claudeApps = map[string]bool{"claudecode": true, "claudedesktop": true}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func num(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return 0
}

func first(v ...any) any {
	for _, item := range v {
		if item != nil {
			return item
		}
	}
	return nil
}

func metric(key string, remaining, total, resetAt any, percent any) map[string]any {
	var pct any = percent
	if pct == nil && remaining != nil && total != nil {
		if t := num(total); t > 0 {
			v := num(remaining) / t * 100
			if v < 0 {
				v = 0
			}
			if v > 100 {
				v = 100
			}
			pct = v
		}
	}
	return map[string]any{
		"key": key, "value": fmtNum(remaining), "remaining": remaining,
		"total": total, "percent": pct, "reset_at": resetAt,
	}
}

func fmtNum(v any) string {
	if v == nil {
		return ""
	}
	f := num(v)
	if f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', 2, 64)
}

func accountMetrics(app string, account map[string]any) []map[string]any {
	metrics := []map[string]any{}
	if claudeApps[app] {
		for _, pair := range [][2]string{{"claude_5h", "fiveHour"}, {"claude_7d", "sevenDay"}} {
			if node, ok := account[pair[1]].(map[string]any); ok {
				metrics = append(metrics, metric(pair[0], nil, nil, node["resetAt"], node["remainingPercent"]))
			}
		}
		return metrics
	}
	if workbuddyApps[app] || traeApps[app] {
		if account["baseRemaining"] != nil || account["baseTotal"] != nil {
			metrics = append(metrics, metric("base", account["baseRemaining"], account["baseTotal"],
				first(account["baseResetAt"], account["base_reset_at"]), nil))
		}
		if account["rewardRemaining"] != nil || account["rewardTotal"] != nil {
			metrics = append(metrics, metric("reward", account["rewardRemaining"], account["rewardTotal"],
				account["rewardNextExpiryAt"], nil))
		}
		if account["addonRemaining"] != nil {
			metrics = append(metrics, metric("addon", account["addonRemaining"], account["addonTotal"], nil, nil))
		}
	}
	if traeApps[app] || doubaoApps[app] || workbuddyApps[app] {
		if len(metrics) == 0 && (account["remaining"] != nil || account["quota"] != nil) {
			metrics = append(metrics, metric("quota", first(account["remaining"], account["quota"]),
				account["total"], first(account["expiresAt"], account["subscriptionEndAt"]), nil))
		}
	}
	return metrics
}

// Card 把插件账号 JSON 映射成账号接入页卡片（不含 token）。
func Card(app, label string, account map[string]any) map[string]any {
	id := str(account["id"])
	identity := str(account["email"])
	if identity == "" {
		identity = str(account["name"])
	}
	if identity == "" {
		identity = str(account["nickname"])
	}
	if identity == "" {
		identity = id
	}
	claimed := int(num(first(account["dailyClaimedAt"], account["dailyReward"], 0)))
	var active any
	if v, ok := account["active"]; ok {
		active = v == true
	}
	now := time.Now().Unix()
	return map[string]any{
		"id":       "plugin:" + app + ":" + id,
		"platform": app, "platform_label": label,
		"provider_id": 0, "provider_name": "plugin",
		"identity": identity, "alias": "",
		"plan": account["plan"], "status": "active",
		"token_expires_at": int(num(first(account["expiresAt"], account["subscriptionEndAt"], 0))),
		"quota":            map[string]any{"metrics": accountMetrics(app, account), "checkin": nil, "fetched_at": now},
		"quota_fetched_at": now, "supports_quota": true,
		"supports_claim": claimable[app], "via_plugin": true,
		"application": app, "account_id": id,
		"is_active_account": active, "daily_claimed_at": claimed,
		"last_error": "",
	}
}

// AllCards 聚合所有已装账号插件的已保存账号。
// labels: application -> 平台显示名（由 accounts.Label 提供）。
func AllCards(labels map[string]string) []map[string]any {
	out := []map[string]any{}
	for _, app := range allApplications() {
		items, err := CachedSavedAccounts(app)
		if err != nil {
			continue
		}
		label := labels[app]
		if label == "" {
			label = app
		}
		for _, account := range items {
			application := app
			if edition := str(account["edition"]); edition != "" {
				application = edition
			}
			if labels[application] != "" {
				label = labels[application]
			}
			out = append(out, Card(application, label, account))
		}
	}
	return out
}
