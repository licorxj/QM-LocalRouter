package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// InstallScript 从 URL 拉取 manifest（JSON）安装配置驱动插件。
func InstallScript(pluginID, downloadURL, expectedSHA256 string) error {
	manifest, err := fetchManifest(downloadURL, expectedSHA256)
	if err != nil {
		return err
	}
	var plugin ScriptPlugin
	if err := json.Unmarshal(manifest, &plugin); err != nil {
		return fmt.Errorf("manifest 不是合法 JSON: %v", err)
	}
	if plugin.ID == "" {
		plugin.ID = normalizeID(pluginID)
	}
	if plugin.ID == "" {
		return fmt.Errorf("manifest 缺少 id")
	}
	if plugin.Name == "" {
		plugin.Name = plugin.ID
	}
	plugin.Enabled = true
	plugin.DownloadURL = downloadURL
	plugin.SHA256 = expectedSHA256
	return SaveScript(plugin)
}

// InstallNative 安装原生账号插件记录（仅登记元信息，不下载二进制）。
func InstallNative(pluginID, downloadURL string) error {
	manifest, err := fetchManifest(downloadURL, "")
	if err != nil {
		return err
	}
	var plugin NativePlugin
	if err := json.Unmarshal(manifest, &plugin); err != nil {
		return fmt.Errorf("manifest 不是合法 JSON: %v", err)
	}
	if plugin.ID == "" {
		plugin.ID = normalizeID(pluginID)
	}
	if plugin.ID == "" {
		return fmt.Errorf("manifest 缺少 id")
	}
	plugin.Enabled = true
	return SaveNative(plugin)
}

func fetchManifest(rawURL, expectedSHA256 string) ([]byte, error) {
	rawURL = strings.TrimSpace(rawURL)
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return nil, fmt.Errorf("download_url 必须为 http(s) 地址")
	}
	resp, err := http.Get(rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("manifest HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if expectedSHA256 != "" {
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != strings.ToLower(strings.TrimSpace(expectedSHA256)) {
			return nil, fmt.Errorf("SHA256 校验失败")
		}
	}
	return raw, nil
}
