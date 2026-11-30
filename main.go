// LocalRouter (Go) —— LLM API 网关，Python 版的 Go 重写。
//
// 启动流程对应 Python app/main.py 的 lifespan：
//
//	init_db → seed → 定时调度循环（apiserver 二进制编排未移植） → HTTP 服务 → 优雅停机
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/licorxj/localrouter/internal/bridge2api"
	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/database"
	"github.com/licorxj/localrouter/internal/middleware"
	"github.com/licorxj/localrouter/internal/plugins"
	"github.com/licorxj/localrouter/internal/routers"
	"github.com/licorxj/localrouter/internal/settings"
	"github.com/licorxj/localrouter/internal/version"
)

func main() {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())
	r.Use(middleware.DynamicCORS(config.CORS_ORIGINS))

	// ---- 设置存储 ----
	settings.Init(settings.DataPath(config.DATA_DIR))

	// ---- 数据库（对应 init_db）----
	db, err := database.Open(config.DB_PATH)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer database.Close(db)
	if err := database.EnsureSchema(db); err != nil {
		log.Fatalf("初始化表结构失败: %v", err)
	}
	database.NewInstall(db, settings.DataPath(config.DATA_DIR))

	// ---- 路由 ----
	routers.RegisterSystem(r)
	routers.RegisterProviders(r, db)
	routers.RegisterApiKeys(r, db)
	routers.RegisterLogs(r, db)
	routers.RegisterDashboard(r, db)
	routers.RegisterConversations(r, db)
	routers.RegisterClientKeys(r, db)
	routers.RegisterModels(r, db)
	routers.RegisterStrategies(r, db)
	routers.RegisterBackup(r)
	routers.RegisterIcons(r)
	routers.RegisterSettings(r)
	routers.RegisterSystemExtras(r)
	routers.RegisterScheduledTasks(r, db)
	routers.RegisterProxy(r, db)
	routers.RegisterAccounts(r, db)
	routers.RegisterBridge2API(r, db)
	routers.RegisterCLIImport(r, db)
	routers.RegisterOAuth(r, db)
	routers.RegisterPlugins(r)
	routers.RegisterScriptPlugins(r, db)
	routers.RegisterPeripherals(r, db)
	plugins.StartScheduler(db)
	// 已安装的 bridge2api 插件作为独立子进程随基座恢复；等待就绪不阻塞 HTTP 服务启动。
	go bridge2api.StartInstalled()
	// T-05/T-07/T-10/T-11 已完成：accounts / cli_import / oauth / plugins / 周边端点见上方注册。

	// ---- 生产前端托管 ----
	distDir := resolveFrontendDist()
	routers.RegisterSPA(r, distDir, frontendFS)

	srv := &http.Server{
		Addr:    fmt.Sprintf("%s:%d", config.HOST, config.BACKEND_PORT),
		Handler: r,
	}

	go func() {
		log.Printf("[LocalRouter-Go] %s %s 监听 http://%s:%d", config.APP_NAME, version.Version, config.HOST, config.BACKEND_PORT)
		log.Printf("[LocalRouter-Go] 数据目录: %s", config.DATA_DIR)
		frontendMode := "内嵌 (go:embed)"
		if distDir != "" {
			frontendMode += "，磁盘覆盖: " + distDir
		}
		log.Printf("[LocalRouter-Go] 前端: %s", frontendMode)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("HTTP 服务异常退出: %v", err)
		}
	}()

	// ---- 优雅停机（对应 lifespan 的 yield 之后段落）----
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("[LocalRouter-Go] 正在停机…")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("[LocalRouter-Go] 停机超时，强制退出: %v", err)
	}
	log.Println("[LocalRouter-Go] 已停止")
}

// resolveFrontendDist 探测前端产物目录（对应 main.py 的 _FRONTEND_CANDIDATES）。
func resolveFrontendDist() string {
	candidates := []string{
		filepath.Join(config.BASE_DIR, "frontend", "dist"), // exe 旁（生产）
		"frontend/dist", // 仓库根（开发）
	}
	for _, c := range candidates {
		if fi, err := os.Stat(filepath.Join(c, "index.html")); err == nil && !fi.IsDir() {
			return c
		}
	}
	return ""
}
