// Package version 对应 Python 端 app/version.py。
//
// 版本号与 git 元数据由构建脚本通过 ldflags 注入；源码直接 go run 时
// 一律回退到 "dev"。Python 版启动时会 spawn git describe 预热缓存，
// Go 版改为编译期注入，运行期零开销。
package version

import "runtime"

var (
	Version   = "dev" // ldflags: -X ...version.Version=v3.1.0
	GitTag    = ""    // 例如 v3.0.0
	GitCommit = ""    // 12 位短哈希
	GitDirty  = false
)

// Info 是 /api/health 与 /api/version 的响应体。
func Info() map[string]any {
	tag := GitTag
	if tag == "" && Version != "dev" {
		tag = Version
	}
	return map[string]any{
		"version":    Version,
		"git_tag":    tag,
		"git_commit": GitCommit,
		"git_dirty":  GitDirty,
		"build_type": "go",
		"go_version": runtime.Version(),
		"goos":       runtime.GOOS,
		"goarch":     runtime.GOARCH,
	}
}
