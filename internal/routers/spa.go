// spa.go 对应 Python app/main.py 末段的生产前端托管：单进程同时服务 UI + API。
// 支持两种来源：内嵌前端（go:embed，单 exe 分发）与磁盘前端（开发/可更新）。
package routers

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

// RegisterSPA 注册 SPA 兜底路由。
//
// 规则与 Python 端一致：
//   - 未知的 api/v1/k 路径必须保持 JSON 404，绝不能回退到 SPA 壳；
//   - 命中静态文件直接返回；否则回退 index.html（前端路由接管）。
//
// embedded 非 nil 时优先用内嵌的 frontend/dist；否则用 distDir 磁盘目录。
func RegisterSPA(r *gin.Engine, distDir string, embedded embed.FS) {
	var sub fs.FS
	useEmbed := false
	if embedded != (embed.FS{}) {
		if root, err := fs.Sub(embedded, "frontend/dist"); err == nil {
			if _, err := fs.ReadFile(root, "index.html"); err == nil {
				sub = root
				useEmbed = true
			}
		}
	}
	hasDisk := false
	if !useEmbed {
		index := filepath.Join(distDir, "index.html")
		if _, err := os.Stat(index); err == nil {
			hasDisk = true
		}
	}

	// /assets 静态服务
	if useEmbed {
		r.GET("/assets/*filepath", func(c *gin.Context) {
			p := strings.TrimPrefix(c.Param("filepath"), "/")
			data, err := fs.ReadFile(sub, "assets/"+p)
			if err != nil {
				c.Status(http.StatusNotFound)
				return
			}
			c.Data(http.StatusOK, contentTypeOf(p), data)
		})
	} else if hasDisk {
		r.Static("/assets", filepath.Join(distDir, "assets"))
	}

	r.NoRoute(func(c *gin.Context) {
		rel := strings.TrimPrefix(c.Request.URL.Path, "/")
		if rel != "" {
			first := strings.ToLower(strings.SplitN(rel, "/", 2)[0])
			if first == "api" || first == "v1" || first == "k" {
				c.JSON(http.StatusNotFound, gin.H{"detail": "Not Found"})
				return
			}
		}
		if useEmbed {
			if rel != "" {
				if data, err := fs.ReadFile(sub, filepath.ToSlash(rel)); err == nil {
					c.Data(http.StatusOK, contentTypeOf(rel), data)
					return
				}
			}
			index, err := fs.ReadFile(sub, "index.html")
			if err == nil {
				c.Data(http.StatusOK, "text/html; charset=utf-8", index)
			}
			return
		}
		if !hasDisk {
			c.JSON(http.StatusNotFound, gin.H{"detail": "Not Found"})
			return
		}
		candidate := filepath.Join(distDir, filepath.FromSlash(rel))
		if rel != "" && isWithin(distDir, candidate) && fileExists(candidate) {
			c.File(candidate)
			return
		}
		c.File(filepath.Join(distDir, "index.html"))
	})
}

// contentTypeOf 按扩展名给出正确的 Content-Type。
func contentTypeOf(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".ttf":
		return "font/ttf"
	}
	return "application/octet-stream"
}

func isWithin(root, path string) bool {
	absRoot, err1 := filepath.Abs(root)
	absPath, err2 := filepath.Abs(path)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absPath)
	return err == nil && !strings.HasPrefix(rel, "..")
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}
