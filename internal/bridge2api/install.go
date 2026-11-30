package bridge2api

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/licorxj/localrouter/internal/config"
)

// Installed 是落盘的插件安装记录。
type Installed struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Repo        string   `json:"repo"`
	Tag         string   `json:"tag"`
	Asset       string   `json:"asset"`
	Exe         string   `json:"exe"`
	Dir         string   `json:"dir"`
	Port        int      `json:"port"`
	APIKey      string   `json:"api_key"`
	Platforms   []string `json:"platforms"`
	NeedKey     bool     `json:"need_key"`
	Enabled     bool     `json:"enabled"`
	InstalledAt int64    `json:"installed_at"`
}

func dataDir() string { return config.DATA_DIR }

func installedPath() string {
	return filepath.Join(dataDir(), "bridge2api", "installed.json")
}

func readInstalled() map[string]Installed {
	out := map[string]Installed{}
	raw, err := os.ReadFile(installedPath())
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return out
	}
	return out
}

func writeInstalled(items map[string]Installed) error {
	path := installedPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(items, "", "  ")
	return os.WriteFile(path, raw, 0o600)
}

// ensurePluginConfig (re)writes the generated config for a spec. Existing
// installations are refreshed too, so startup fixes in newer bridge specs
// take effect without deleting the downloaded release.
func ensurePluginConfig(spec Spec, dir, apiKey string) error {
	if spec.ConfigFile == "" || spec.ConfigJSONF == nil {
		return nil
	}
	return os.WriteFile(filepath.Join(dir, spec.ConfigFile), []byte(spec.ConfigJSONF(spec.Port, apiKey)), 0o600)
}

// List 返回所有已安装插件。
func List() []Installed {
	items := readInstalled()
	out := make([]Installed, 0, len(items))
	for _, item := range items {
		out = append(out, item)
	}
	return out
}

// GetInstalled 返回指定插件的安装记录。
func GetInstalled(id string) (Installed, bool) {
	item, ok := readInstalled()[id]
	return item, ok
}

// Install 下载指定插件的最新 release，解压并生成配置。重复调用返回已有记录。
func Install(id string) (Installed, error) {
	spec, ok := Get(id)
	if !ok {
		return Installed{}, fmt.Errorf("未知 2api 插件: %s", id)
	}
	items := readInstalled()
	if existing, found := items[id]; found {
		if _, err := os.Stat(existing.Exe); err == nil {
			if err := ensurePluginConfig(spec, existing.Dir, existing.APIKey); err != nil {
				return Installed{}, err
			}
			return existing, nil
		}
	}

	key := currentAssetKey()
	asset, ok := spec.Assets[key]
	if !ok {
		return Installed{}, fmt.Errorf("插件 %s 不支持当前平台 %s", id, key)
	}
	dir, err := pluginDir(spec.ID, spec.Tag)
	if err != nil {
		return Installed{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Installed{}, err
	}

	client := &http.Client{Timeout: 15 * time.Minute}
	assetURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", spec.Repo, spec.Tag, asset)
	payload, err := download(client, assetURL)
	if err != nil {
		return Installed{}, fmt.Errorf("下载 %s 失败: %w", asset, err)
	}
	if spec.Checksum != "" {
		sumURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", spec.Repo, spec.Tag, spec.Checksum)
		if sums, e := download(client, sumURL); e == nil {
			if e := verifyChecksum(sums, asset, payload); e != nil {
				return Installed{}, e
			}
		}
	}

	exeName := spec.Exe
	if exeName == "" {
		exeName = "plugin"
		if runtime.GOOS == "windows" {
			exeName += ".exe"
		}
	}
	if strings.HasSuffix(strings.ToLower(asset), ".zip") || strings.HasSuffix(strings.ToLower(asset), ".tar.gz") {
		if err := extract(payload, dir); err != nil {
			return Installed{}, err
		}
	} else {
		if err := os.WriteFile(filepath.Join(dir, exeName), payload, 0o755); err != nil {
			return Installed{}, err
		}
	}
	exePath, err := findExecutable(dir, exeName)
	if err != nil {
		return Installed{}, err
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(exePath, 0o755)
	}

	apiKey := newAPIKey()
	if err := ensurePluginConfig(spec, dir, apiKey); err != nil {
		return Installed{}, err
	}
	_ = downloadLicense(client, spec.Repo, spec.Tag, dir)

	item := Installed{
		ID: spec.ID, Name: spec.Name, Repo: spec.Repo, Tag: spec.Tag, Asset: asset,
		Exe: exePath, Dir: dir, Port: spec.Port, APIKey: apiKey,
		Platforms: PlatformsOf(spec), NeedKey: spec.NeedKey, Enabled: true,
		InstalledAt: time.Now().Unix(),
	}
	items[spec.ID] = item
	if err := writeInstalled(items); err != nil {
		return Installed{}, err
	}
	return item, nil
}

func download(client *http.Client, url string) ([]byte, error) {
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if token := os.Getenv("GH_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 512<<20))
}

func verifyChecksum(sums []byte, asset string, payload []byte) error {
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.TrimPrefix(filepath.Base(fields[len(fields)-1]), "*") == asset {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if want == "" {
		return nil
	}
	got := sha256.Sum256(payload)
	if hex.EncodeToString(got[:]) != want {
		return fmt.Errorf("%s SHA256 校验失败", asset)
	}
	return nil
}

func downloadLicense(client *http.Client, repo, tag, dir string) error {
	url := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/LICENSE", repo, tag)
	raw, err := download(client, url)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "LICENSE"), raw, 0o644)
}

func extract(payload []byte, dir string) error {
	if zipReader, err := zip.NewReader(strings.NewReader(string(payload)), int64(len(payload))); err == nil {
		return extractZip(zipReader, dir)
	}
	gz, err := gzip.NewReader(strings.NewReader(string(payload)))
	if err != nil {
		return fmt.Errorf("不支持的 release 包格式: %w", err)
	}
	defer gz.Close()
	return extractTar(gz, dir)
}

func extractZip(r *zip.Reader, dir string) error {
	for _, f := range r.File {
		target := filepath.Join(dir, filepath.Clean(f.Name))
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(os.PathSeparator)) {
			continue
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		_ = os.MkdirAll(filepath.Dir(target), 0o755)
		src, err := f.Open()
		if err != nil {
			return err
		}
		dst, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode())
		if err != nil {
			src.Close()
			return err
		}
		_, err = io.Copy(dst, src)
		src.Close()
		dst.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractTar(r io.Reader, dir string) error {
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dir, filepath.Clean(hdr.Name))
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(os.PathSeparator)) {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			_ = os.MkdirAll(target, 0o755)
		case tar.TypeReg:
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			dst, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode))
			if err != nil {
				return err
			}
			_, err = io.Copy(dst, tr)
			dst.Close()
			if err != nil {
				return err
			}
		}
	}
}

func findExecutable(dir, name string) (string, error) {
	direct := filepath.Join(dir, name)
	if st, err := os.Stat(direct); err == nil && !st.IsDir() {
		return direct, nil
	}
	found := ""
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if info.Name() == name {
			found = path
			return io.EOF
		}
		return nil
	})
	if found == "" {
		return "", fmt.Errorf("release 中找不到可执行文件 %s", name)
	}
	return found, nil
}
