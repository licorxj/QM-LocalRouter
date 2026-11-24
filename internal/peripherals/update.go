package peripherals

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/licorxj/localrouter/internal/version"
)

var (
	releaseMu    sync.Mutex
	releaseCache map[string]any
	releaseAt    time.Time
)

func updateRepo() string {
	if v := os.Getenv("LOCALROUTER_UPDATE_REPO"); v != "" {
		return v
	}
	return "licorxj/QM-LocalRouter"
}

func parseVersion(s string) []int {
	s = strings.TrimLeft(strings.TrimSpace(s), "vV")
	parts := strings.Split(s, ".")
	out := []int{}
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	for len(out) < 3 {
		out = append(out, 0)
	}
	return out
}

func newer(candidate, current string) bool {
	a, b := parseVersion(candidate), parseVersion(current)
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] > b[i] {
			return true
		}
		if a[i] < b[i] {
			return false
		}
	}
	return false
}

func fetchRelease(force bool) (map[string]any, error) {
	releaseMu.Lock()
	defer releaseMu.Unlock()
	if !force && releaseCache != nil && time.Since(releaseAt) < 5*time.Minute {
		return releaseCache, nil
	}
	raw, err := fetchJSON("https://api.github.com/repos/" + updateRepo() + "/releases")
	if err != nil {
		return nil, err
	}
	root, _ := raw.([]any)
	var chosen map[string]any
	for _, item := range root {
		release := asM(item)
		if release == nil || release["draft"] == true {
			continue
		}
		if release["prerelease"] != true {
			chosen = release
			break
		}
		if chosen == nil {
			chosen = release
		}
	}
	if chosen == nil {
		return nil, fmt.Errorf("No releases published on %s", updateRepo())
	}
	tag := str(chosen["tag_name"])
	data := map[string]any{
		"tag": tag, "version": strings.TrimLeft(tag, "vV"),
		"url": str(chosen["html_url"]), "notes": str(chosen["body"]),
		"published_at": str(chosen["published_at"]),
		"prerelease":   chosen["prerelease"] == true,
	}
	assets := []map[string]any{}
	if rows, ok := chosen["assets"].([]any); ok {
		for _, row := range rows {
			if asset := asM(row); asset != nil {
				assets = append(assets, asset)
			}
		}
	}
	data["assets"] = assets
	releaseCache, releaseAt = data, time.Now()
	return data, nil
}

// UpdateCheck 对应 GET /api/update/check。
func UpdateCheck(fetch bool) map[string]any {
	info := version.Info()
	current := str(info["version"])
	result := map[string]any{
		"mode": "release", "current_version": current,
		"build_type": info["build_type"], "git_tag": info["git_tag"],
		"check_failed": false, "error": nil, "update_available": false,
	}
	release, err := fetchRelease(fetch)
	if err != nil {
		result["release_error"] = err.Error()
		result["check_failed"] = true
		result["error"] = err.Error()
		return result
	}
	for _, k := range []string{"version", "url", "notes", "published_at", "prerelease", "tag", "assets"} {
		result["latest_"+k] = release[k]
	}
	result["latest_version"] = release["version"]
	result["release_url"] = release["url"]
	result["release_notes"] = release["notes"]
	result["published_at"] = release["published_at"]
	result["prerelease"] = release["prerelease"]
	result["asset"] = pickAsset(release)
	result["update_available"] = newer(str(release["version"]), current)
	return result
}

func pickAsset(release map[string]any) map[string]any {
	assets, _ := release["assets"].([]map[string]any)
	suffix := "-windows-amd64.zip"
	for _, asset := range assets {
		if strings.HasSuffix(str(asset["name"]), suffix) {
			return asset
		}
	}
	if len(assets) > 0 {
		return assets[0]
	}
	return nil
}

// UpdateStatus 对应 GET /api/update/status。
func UpdateStatus() map[string]any {
	return map[string]any{"phase": "idle", "progress": 0, "message": "", "error": ""}
}

// UpdateApply 对应 POST /api/update/apply；Go 版仅支持 dry_run 计划。
func UpdateApply(asset string, dryRun bool) map[string]any {
	check := UpdateCheck(true)
	if dryRun {
		return map[string]any{
			"mode": "release", "dry_run": true,
			"plan":  []string{"download release asset", "replace binary/data (preserve data/)", "restart LocalRouter"},
			"asset": asset, "update_available": check["update_available"],
		}
	}
	return map[string]any{
		"mode": "release", "dry_run": false, "ok": false,
		"error": "Go 版的自更新落地未移植；请手动下载 Release 覆盖二进制（data/ 目录保留）",
	}
}
