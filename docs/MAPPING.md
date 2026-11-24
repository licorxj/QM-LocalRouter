# Python → Go 移植映射与路线图

> 原则：REST 契约与数据格式 100% 兼容（前端零改动）；每移植一个模块即用
> Python 版做黄金样本对比（同请求 → 同响应）。

## 已移植（骨架 v0）

| Python 源文件 | Go 位置 | 备注 |
|---|---|---|
| `main.py`（应用装配/CORS/SPA） | `main.go` + `internal/middleware/cors.go` + `internal/routers/spa.go` | |
| `config.py` | `internal/config/config.go` | |
| `database.py` | `internal/database/db.go` | pragmas/连接池/补列清单一致 |
| `models/*.py`（11 模型） | `internal/models/models.go` | 列名/默认值/可空性逐列对齐 |
| `seed.py` | `internal/database/seed.go` | DeepSeek + 11 策略 |
| `utils/crypto.py` | `internal/crypto/fernet.go` | **互操作已实测**（interop_test.go） |
| `version.py` | `internal/version/version.go` | git 元数据改为 ldflags 注入 |
| `routers/settings.py`（存储层+端点） | `internal/settings/` + `internal/routers/settings_api.go` | |
| `routers/providers.py`（CRUD 部分） | `internal/routers/providers.go` | `/supported`、`/hot-providers` 占位 |
| `routers/proxy.py`（/v1/chat/completions, /v1/models） | `internal/routers/proxy.go` + `internal/forward/forwarder.go` | openai 直通 + SSE |
| `balancer.py`（轮询部分） | `internal/balancer/balancer.go` | failover/限流阈值语义待对齐 |
| `launcher.py` / `launcher_desktop.py` | 暂无 | 桌面壳阶段用 Wails 重做 |

## 阶段 1：管理面 CRUD（低风险，~4k 行）

| Python | Go 目标 | 要点 |
|---|---|---|
| `routers/api_keys.py` | `internal/routers/api_keys.go` | key 明文只在 reveal 接口出现；Fernet 已通 |
| `routers/models.py` | `internal/routers/models_api.go` | 能力推断 `utils/known_models.py` 一并移植 |
| `routers/strategies.py` | `internal/routers/strategies.go` | rules 嵌套写事务 |
| `routers/logs.py` / `dashboard.py` | 同名文件 | 聚合 SQL 直接改写 |
| `routers/backup.py` | `internal/routers/backup.go` | zip 导入导出 + `check_auto_backup` 启动钩子 |
| `routers/conversations.py` / `client_keys.py` | 同名文件 | |
| `routers/icons.py` | 同名文件 | 图标下载缓存 |

## 阶段 2：协议转换层（高风险，~5.7k 行，黄金样本先行）

| Python | Go 目标 | 要点 |
|---|---|---|
| `utils/protocol_adapter.py`（2025 行） | `internal/adapter/` | openai↔claude↔gemini↔responses；流式 chunk 转换；tools/多模态。**先录黄金样本再动手** |
| `routers/proxy.py` 其余端点 | `internal/routers/proxy.go` | messages/responses/v1beta/embeddings/images/audio/videos |
| `services/stream_handler.py` | `internal/forward/sse.go` | |
| `balancer.py` 完整语义 | `internal/balancer/` | failover 排序、RPM/count 阈值切换、401/403 计数、429 冷却复活 |

## 阶段 3：provider 客户端（中高风险，~5.5k 行逆向知识）

| Python | Go 目标 | 要点 |
|---|---|---|
| `services/zcode.py`（789） | `internal/providers/zcode/` | 客户端指纹头；AESGCM |
| `services/qoder_proxy.py`（589） | `internal/providers/qoder/` | 自定义 Base64 + AES-128-CBC + RSA 封包（crypto 标准库可覆盖） |
| `services/workbuddy.py`（651）/ `cline.py`（294）/ `opencode.py`（863） | `internal/providers/…` | 会话协议模拟 |
| `services/native_accounts.py`（1213） | `internal/providers/echobird/` | AES-256-GCM 本地存储兼容 |
| `services/local_cli.py`（919） | `internal/providers/localcli/` | 几十个平台凭据导入，逐平台移植 |
| `services/account_quota.py`（938） | `internal/services/quota/` | 各平台额度探测 |
| OAuth 流 | `internal/services/oauth/` | `oauth_providers.py` 数据驱动 + `data/oauth_profiles.json` 原样复用 |

## 阶段 4：周边服务（~3k 行）

| Python | Go 目标 | 要点 |
|---|---|---|
| `script_scheduler.py`（自写 cron） | `internal/scheduler/` | robfig/cron/v3（5 段格式）+ once/interval |
| `apiserver_manager.py` | `internal/services/apiserver/` | 进程管理 + 端口释放（gopsutil 替代 psutil） |
| `services/plugin_host.py` / `plugin_manager.py` | `internal/services/pluginhost/` | stdin/JSON 握手 + 本地 HTTP |
| `routers/monitor.py`（SSE 推流） | `internal/routers/monitor.go` | |
| `routers/app_update.py` / `cloud_meta.py` / `service.py` / `free_models.py` / `online_providers.py` / `accounts.py` / `cli_import.py` | 同名文件 | |
| `services/autostart.py` | `internal/services/autostart/` | Windows 注册表（golang.org/x/sys/registry） |

## 阶段 5：插件系统重设计（Python 绑定，需新契约）

现状：进程内 `importlib` 执行用户 Python，插件直接 import 后端内部模块。
Go 版方案（建议）：

1. **Python sidecar**：`pluginhost` 子进程 + stdin/stdout JSON-RPC，存量插件零改动可用（需打包一份精简 Python）
2. **HTTP 契约插件**：插件=任意语言的可执行/HTTP 服务，新插件走此路线
3. `script_plugin_manager/context/permissions/settings/task_runner.py` 全部按新契约重写

## 阶段 6：桌面壳（Wails）

`launcher_desktop.py` 的 pywebview 仅是"本地 UI 的原生窗口"（零 JS bridge），
Wails v2 单语言覆盖；exe 图标/版本资源用 `goversioninfo`。

## 已知行为差异（有意为之）

| 项 | Python | Go |
|---|---|---|
| 版本信息 | 运行时 spawn `git describe` | 编译期 ldflags 注入 |
| litellm 依赖 | `/v1/multi/*` 使用 | 移除，阶段 2 原生实现扇出 |
| 时间戳 | CURRENT_TIMESTAMP/onupdate | BeforeCreate/BeforeUpdate 钩子（同一落库格式） |
| alembic | 迁移脚本 | 无；建表+补列清单（`alembic_version` 表原样保留不读） |
