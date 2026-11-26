# LocalRouter (Go)

Python 版 LocalRouter（`Y:\ApiRouteManeger`）的 Go 重写。**单文件 32MB**（原 Python 安装包 150MB），前端已用 `go:embed` 编进二进制，双击即用。

## 成品状态

### ✅ 已完成（经真实数据 / 端到端验证）

| 模块 | 验证 |
|---|---|
| HTTP 服务 + SPA 托管（内嵌前端）+ 优雅停机 | 单 exe 无磁盘前端仍服务首页/JS ✅ |
| 配置 / SQLite（11表+WAL）/ 种子数据 | 用 Python 真实 app.db（25平台/43key/3053日志）双向读写 ✅ |
| Fernet 加密（与 Python 互操作） | 双向解密实测 ✅ |
| 管理面：平台/Key/模型/策略/日志/仪表盘/对话/虚拟Key/备份/图标/定时任务/设置 | CRUD 冒烟全通过 ✅ |
| **协议转换层**（OpenAI↔Claude↔Gemini↔Responses，26 函数） | **151/151 黄金样本逐字节对照** ✅ |
| 转发核心（3协议 + 流式 + 策略路由 + 输出格式转换） | mock 上游端到端：非流式/流式/3种输出协议 ✅ |
| 负载均衡（6种规则策略/5种key策略/冷却/阈值/轮询持久化） | 编译通过 |
| 鉴权（虚拟Key + JWT 与 Python 互认）/ 能力推断（88样本）/ cron（8样本） | 对照测试全绿 |
| **WorkBuddy/CodeBuddy provider**（482行，SSE聚合） | 已移植并接入转发链路 ✅ |
| 开机自启（Windows VBS）/ 服务管理 / 备份自动任务 | 已实现 |

### ✅ 后续补齐

- 逆向 provider：Qoder/QoderCN、ZCode、OpenCode、Cline 均已移植并接入
  forwarder / key 探测 / 模型目录；本地 CLI 凭据导入与 OAuth 流程也已接入。
  真实账号端到端需要用户提供凭据后验收。
- 周边端点：监控 SSE、更新检查、云端元数据、免费模型、在线/支持平台模板均已实现。
- 插件系统：HTTP 配置驱动插件可执行 + 定时任务真实执行；
  Python `run(ctx)` 插件、apiserver 二进制编排明确返回"未移植"，不伪装成功。

### 🚧 仍待处理

- 真实账号端到端回归（需用户凭据）；桌面原生窗口壳（可选，Wails/webview）。

## 快速开始

```bat
:: 一键安装/构建（Windows）
install.bat

:: 启动（双击 exe 亦可）—— 前端已内嵌，单端口
start.bat
:: → http://127.0.0.1:12003   （Python 版仍用 12002，互不冲突）

:: 停止
stop.bat

:: 指向 Python 版现有数据（无缝复用）
set LOCALROUTER_DATA_DIR=Y:\ApiRouteManeger\backend\data
.\localrouter.exe
```

Linux/macOS：`install.sh` / `start.sh` / `stop.sh`；
Docker：`docker build -t localrouter-go . && docker run -p 12003:12003 localrouter-go`。

**注意**：Go 版默认 12003，Python 版默认 12002；如用环境变量改端口，请保持两者不重复。

## 数据兼容性

- 同一个 `app.db`：表结构/列名/DATETIME 格式逐项对齐；只对缺失表建表，存量表只补列，绝不重建。
- 同一把 `.encryption_key` / 同一个 `app_settings.json`：Fernet 密文双向可解。
- 迁移期可随时切回 Python 版，数据无损。

### 把 Python 版数据迁入 Go 版

先停止两端进程，然后执行（Python 标准库即可，无需额外依赖）：

```bat
X:\ProgramData\Python312\python.exe -I scripts\migrate_python_data.py
```

脚本用 `sqlite3.Connection.backup()` 生成事务一致快照并复制到 `data/`；
可用环境变量 `LOCALROUTER_PY_DATA` / `LOCALROUTER_DATA_DIR` 覆盖源/目标目录。
迁移后启动 Go 版（默认 12003），`/api/providers`、`/api/providers/{id}/keys`
已验证与 Python 源库记录数、Fernet 解密结果一致。

## 与 Python 版的差异

| 项 | Python | Go |
|---|---|---|
| 版本信息 | 运行时 git describe | 编译期 ldflags |
| litellm | `/v1/multi/*` 并发扇出 | 移除；Go 串行逐目标，结果语义一致 |
| 前端 | 独立 dist 目录 + nginx | go:embed 编入二进制，单端口 12003（Python 版 12002） |
| 插件 | 进程内 Python `run(ctx)` | HTTP 配置驱动插件；Python 入口明确不支持 |
| 自更新落地 | git pull + npm build + execv | 仅 dry_run 计划；需手动替换二进制 |

## 测试

```bash
set GOTOOLCHAIN=local GOMODCACHE=G:\gocache\mod GOCACHE=G:\gocache\build
go test ./...          # 全部通过：adapter 151 样本 / crypto 互操作 / knownmodels 88 样本 / cron 8 样本
```
