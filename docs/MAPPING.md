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
| `routers/providers.py`（CRUD 部分） | `internal/routers/providers.go` + `internal/peripherals/static.go` | ✅ `/supported`、`/supported/:id`、`/hot-providers` 内嵌模板 |
| `routers/proxy.py`（/v1/chat/completions, /v1/models） | `internal/routers/proxy.go` + `internal/forward/forwarder.go` | ✅ openai 直通 + SSE；四客户端格式端点见下 |
| `balancer.py`（轮询部分） | `internal/balancer/full.go` | 已统一：`rotationIndex.Next` 内存计数 + 5s 节流刷盘 |
| `launcher.py` / `launcher_desktop.py` | 暂无 | 桌面壳阶段用 Wails 重做 |
| `services/plugin_host.py` | `internal/pluginhost/host.go` + `proxy.go` + `login.go` + `models.go` | EchoBird 引擎协议：握手 tools/20s、per-app worker 复用、`proxy`/`login.*`/`models`/`account.*` |
| `services/plugin_accounts.py` | `internal/pluginhost/cards.go` + `login.go` | 账号卡片字段、`edition` 归属、登录 DTO 对齐 |
| `services/account_routing.py` | `internal/routers/account_sync.go` | 插件账号物化为 Provider + `plugin-managed` ApiKey + 模型组 |
| （新增能力，无 Python 对应） | `internal/bridge2api/` + `internal/routers/bridge2api.go` | GitHub Go 2api release 作为独立进程插件，登记为 OpenAI 兼容 Provider/ApiKey/模型 |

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
| `utils/protocol_adapter.py`（2025 行） | `internal/adapter/` | ✅ openai↔claude↔gemini↔responses；流式 chunk 转换；tools/多模态（黄金样本） |
| `routers/proxy.py` 其余端点 | `internal/routers/proxy.go` + `media.go` + `multi.go` | ✅ messages/responses/v1beta/embeddings/images/audio/videos/multi |
| `services/stream_handler.py` | `internal/forward/sse.go` | ✅ 同格式直通 + 跨协议流式转换 |
| `balancer.py` 完整语义 | `internal/balancer/full.go` | ✅ failover 排序、RPM/count 阈值切换、401/403 计数、429 冷却复活 |

## 阶段 3：provider 客户端（中高风险，~5.5k 行逆向知识）

| Python | Go 目标 | 要点 |
|---|---|---|
| `services/zcode.py`（789） | `internal/providers/zcode/` | ✅ 55 例黄金样本 + JWT 设备身份 + 指纹头 |
| `services/qoder_proxy.py`（589） | `internal/providers/qoder/` | ✅ 51 例黄金样本 + 自定义 Base64/AES/RSA |
| `services/workbuddy.py`（651）/ `cline.py`（294）/ `opencode.py`（863） | `internal/providers/{workbuddy,cline,opencode}/` | ✅ 四 provider 全部接入 forwarder/api_keys/models_api |
| `services/native_accounts.py`（1213） | `internal/accounts/` + `internal/pluginhost/` | ⚠️ 账号卡片与插件引擎 `accounts.saved` 桥接已移植；EchoBird 原生登录/worker 执行链未移植 |
| `services/local_cli.py`（919） | `internal/localcli/` + `routers/cli_import.go` | ✅ 10 平台 detect/import/refresh |
| `services/account_quota.py`（938） | `internal/accounts/` | ⚠️ 平台目录与脱敏已移植；各平台额度抓取/签到未移植 |
| OAuth 流 | `internal/oauth/` + `routers/oauth.go` | ✅ PKCE/device/loopback + oauth_profiles.json |

## 阶段 4：周边服务（~3k 行）

| Python | Go 目标 | 要点 |
|---|---|---|
| `script_scheduler.py`（自写 cron） | `internal/scheduler/` + `internal/plugins/tasks.go` | ✅ 5 段 cron + once/interval + 20s ticker + 真执行 |
| `apiserver_manager.py` | 无 | ❌ 二进制编排未移植（端点返回明确错误） |
| `services/plugin_host.py` / `plugin_manager.py` | `internal/plugins/` | ⚠️ Go 原生 HTTP 配置驱动插件可执行；Python `run(ctx)` 插件不支持 |
| `routers/monitor.py`（SSE 推流） | `internal/monitorbus/` + `routers/peripherals.go` | ✅ 近 5 小时日志 + SSE 心跳 |
| `routers/app_update.py` / `cloud_meta.py` / `free_models.py` / `online_providers.py` / `accounts.py` / `cli_import.py` | `internal/peripherals/` + 同名路由 | ✅ 更新检查/云端元数据/免费模型/在线目录/账号/CLI 导入；自更新落地未移植 |
| `services/autostart.py` | `internal/system/` | ✅ Windows 自启管理 |

## 阶段 5：插件系统（已完成 Go 原生子集）

Python 版在进程内 `importlib` 执行用户 Python；Go 版不内嵌 CPython：

1. ✅ **HTTP 契约插件**：manifest 带 `http` 段，由 Go 原生 HTTP 执行（`{{param}}` 模板），支持安装/启停/设置/审计/定时执行
2. ❌ **Python `run(ctx)` 插件**：明确返回"运行时未移植"，不伪装成功；需 Python sidecar 才能兼容存量插件
3. ❌ **apiserver 型插件**：二进制编排未移植

## 阶段 6：桌面壳（Wails）

`launcher_desktop.py` 的 pywebview 仅是"本地 UI 的原生窗口"（零 JS bridge），
Wails v2 单语言覆盖；exe 图标/版本资源用 `goversioninfo`。

## 已知行为差异（有意为之）

| 项 | Python | Go |
|---|---|---|
| 版本信息 | 运行时 spawn `git describe` | 编译期 ldflags 注入 |
| litellm 依赖 | `/v1/multi/*` 并发扇出 | 移除；Go 串行逐目标扇出（结果语义一致，延迟略高） |
| 时间戳 | CURRENT_TIMESTAMP/onupdate | BeforeCreate/BeforeUpdate 钩子（同一落库格式） |
| alembic | 迁移脚本 | 无；建表+补列清单（`alembic_version` 表原样保留不读） |
