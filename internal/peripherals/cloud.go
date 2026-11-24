package peripherals

import (
	"net/url"
	"os"
	"sync"
	"time"
)

var (
	cloudMu    sync.Mutex
	cloudCache map[string]any
	cloudAt    time.Time
)

func cloudBase() string {
	if v := os.Getenv("CLOUD_AUTH_BASE_URL"); v != "" {
		return trimSlash(v)
	}
	return "https://www.licorxj.online"
}

func cloudSoftwareID() string {
	if v := os.Getenv("CLOUD_AUTH_SOFTWARE_ID"); v != "" {
		return v
	}
	return "qmrouter"
}

func trimSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

// CloudMeta 返回云端公告与赞助席位（5 分钟缓存）。
func CloudMeta(force bool) map[string]any {
	cloudMu.Lock()
	defer cloudMu.Unlock()
	if !force && cloudCache != nil && time.Since(cloudAt) < 5*time.Minute {
		return cloudCache
	}
	result := map[string]any{"announcements": []any{}, "sponsors": []any{}, "error": nil}
	annURL := cloudBase() + "/api/announcement/latest?software_id=" + url.QueryEscape(cloudSoftwareID())
	data, err := fetchJSON(annURL)
	if err != nil {
		result["error"] = err.Error()
	} else {
		if root := asM(data); root != nil {
			if list, ok := root["announcements"].([]any); ok {
				result["announcements"] = list
			} else if list, ok := root["data"].([]any); ok {
				result["announcements"] = list
			} else if list, ok := data.([]any); ok {
				result["announcements"] = list
			}
		} else if list, ok := data.([]any); ok {
			result["announcements"] = list
		}
	}
	secureURL := cloudBase() + "/api/software/public/" + url.PathEscape(cloudSoftwareID()) + "/secure-data"
	secure, err := fetchJSON(secureURL)
	if err != nil {
		if result["error"] == nil {
			result["error"] = err.Error()
		}
	} else if root := asM(secure); root != nil {
		if root["code"] != nil {
			if code, ok := root["code"].(float64); ok && code == 0 {
				root = asM(root["data"])
			}
		}
		if root != nil {
			if list, ok := root["sponsors"].([]any); ok {
				result["sponsors"] = list
			}
		}
	}
	cloudCache, cloudAt = result, time.Now()
	return result
}
