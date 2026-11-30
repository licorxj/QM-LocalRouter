package bridge2api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
)

func jsonConfig(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

func listenAddr(port int) string {
	return fmt.Sprintf("127.0.0.1:%d", port)
}

func assetKey(goos, goarch string) string {
	return goos + "-" + goarch
}

func currentAssetKey() string {
	return assetKey(runtime.GOOS, runtime.GOARCH)
}

func newAPIKey() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "sk-b2a-" + hex.EncodeToString(b)
}

func renderTemplate(s string, port int) string {
	s = strings.ReplaceAll(s, "{{port}}", fmt.Sprint(port))
	s = strings.ReplaceAll(s, "{{webport}}", fmt.Sprint(port+1))
	return s
}

func renderArgs(args []string, port int) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		out = append(out, renderTemplate(a, port))
	}
	return out
}

func pluginDir(id, tag string) (string, error) {
	dir := dataDir()
	if dir == "" {
		return "", fmt.Errorf("数据目录未初始化")
	}
	return dir + "/bridge2api/" + id + "/" + tag, nil
}
