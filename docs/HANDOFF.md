# LocalRouter Go 重写 — 项目交接文档

> 交接日期：2026-11-24  
> 项目位置：`Y:\localrouter-go`（独立 git 仓库，基线 commit `429451a`）  
> 原 Python 项目：`Y:\ApiRouteManeger`（**未做任何修改**）  
> 产出物：单个 `localrouter.exe`，32MB，前端已用 `go:embed` 编入二进制
>
> **2026-11-26 QA**：模型测试 / Key 测试 / 对话测试 / 日志监控 / 账号添加已逐项复现并修复，详见 `TODO.md` 顶部 QA 表。
> 关键变化：Key 路由补 `/api` 前缀、模型测试走真实转发链路、策略失败逐规则回退、SSE 立即 connected、账号登录补齐 oauth/plugin/Cline/ZCode。
> **2026-12-01 2api 插件基座**：`internal/bridge2api` + `/api/bridge2api/*` 把四个活跃维护的 Go 2api release（WorkBuddy/TRAE/Qoder、ZCode、OpenCode、Cline）作为独立进程插件接入，自动登记为 Provider/ApiKey/模型目录；详见 `docs/BRIDGE2API.md`。
> **2026-11-26 EchoBird 对齐**：`internal/pluginhost` 已按 EchoBird 协议补全握手 tools 元数据、20s 超时、per-app worker 复用、`login.complete`/`models` operation；`fetchCatalog` 与 `/api/accounts/sync-model-groups` 走引擎模型目录并物化插件账号模型组。详见 `TODO.md` 第六追加。

---

## 一、重构目标

### 1.1 动机

原后端是 FastAPI + PyInstaller 方案，痛点是"笨重"：

| 指标 | Python 版 | Go 版（当前） |
|---|---|---|
| 单文件体积 | 73MB exe | **32MB exe**（含前端） |
| 安装包 | ~150MB | 无需安装，单文件 |
| 运行时 | venv + 几十个依赖 | 零依赖单二进制 |
| 启动 | 数秒 | 毫秒级 |
| 杀软误报 | PyInstaller 常见 | 无 |

### 1.2 目标与原则

1. **REST 契约与数据格式 100% 兼容** —— 前端零改动（复用原 `frontend/dist`）
2. **数据双向无损** —— 同一个 `app.db` / `.encryption_key` / `app_settings.json`，迁移期可随时切回 Python 版
3. **核心逻辑逐字节验证** —— 协议转换层用黄金样本对照，不靠"看起来对"
4. **新项目独立** —— 不污染原项目，并行开发

### 1.3 技术选型

选 **Go** 而非 Rust：这是 I/O 密集的 HTTP 网关（JSON 搬运 + SSE 流式），Go 生态有 one-api/new-api 等同类项目先例；动态 JSON 改写用 `map[string]any` 比 serde 省事；Rust 的性能优势在这里用不上。

---

## 二、重构计划（6 阶段）

| 阶段 | 内容 | 状态 |
|---|---|---|
| 1a | 管理面 CRUD（平台/Key/日志/仪表盘/对话/虚拟Key） | ✅ 完成 |
| 1b | 模型能力推断 / 策略 / 备份 / 图标 | ✅ 完成 |
| 2a | 协议转换黄金样本录制（Python 导出 26 函数 151 case） | ✅ 完成 |
| 2b | 协议转换层 Go 移植 + 151/151 对照测试 | ✅ 完成 |
| 2c | 转发核心 + proxy 全端点（端到端验证） | ✅ 完成 |
| 2d | 负载均衡完整语义（规则/key 策略、冷却、阈值、轮询） | ✅ 完成 |
| 3 | 逆向 provider（WorkBuddy / Qoder / ZCode / OpenCode / Cline / 本地CLI） | 🟡 **部分完成**：五个逆向 provider + 本地 CLI 导入/账号页最小可用；待真实账号端到端 |
| 3b | OAuth 登录（平台授权 + 本机授权服务器） | ✅ **代码完成**：PKCE/device/CodeBuddy 流程、`/oauth/authorize` + `/oauth/token`、`oauth_probe_headers`；待真实平台端到端 |
| 4 | 调度器 / 服务管理 / 开机自启 / 周边端点 | 🟡 部分完成 |
| 5 | 插件系统重设计 | ❌ 未开始 |
| 6 | 桌面壳 / 最终打包 | 🟡 单 exe 完成，原生窗口壳未做 |

---

## 三、当前进度详解

### 3.1 已完成并验证（可放心依赖）

| 模块 | Go 位置 | 验证证据 |
|---|---|---|
| 配置 / 数据层 / 种子 | `internal/config`, `internal/database`, `internal/models` | 用 Python 真实 app.db（25平台/43key/3053日志）双向读写成功 |
| Fernet 加密 | `internal/crypto` | Go↔Python 密文双向解密实测通过 |
| 时间戳兼容 | `internal/types` | 落库 naive UTC 文本，与 SQLAlchemy 一致 |
| 动态 CORS / 鉴权 | `internal/middleware`, `internal/accessauth`, `internal/browserauth` | 虚拟 Key + 手写 HS256 JWT 与 Python 互认 |
| 管理面 CRUD | `internal/routers/*.go` | 冒烟测试全通过 |
| **协议转换层** | `internal/adapter`（4 文件 ~2300 行） | **151/151 黄金样本逐字节对照通过** |
| 转发核心 | `internal/forward/forwarder.go` | mock 上游端到端：非流式/流式/3 种输出协议全通过 |
| 负载均衡 | `internal/balancer` | 6 规则策略 + 5 key 策略 + cooldown 复活 + 5s 轮询刷盘 |
| key 健康度 | `internal/keyhealth` | 401/403 连续 3 次禁用、429 冷却、网络错误只记录 |
| 模型能力推断 | `internal/knownmodels` | 88 条黄金样本对照全绿 |
| cron 解析 | `internal/scheduler` | 8 条黄金样本对照全绿 |
| **WorkBuddy provider** | `internal/providers/workbuddy`（含 catalog.go） | 完整移植并接入；`/v3/config` 模型目录已补（cn/gl 前缀 + 可见模型过滤） |
| **Qoder/QoderCN provider** | `internal/providers/qoder`（codec/protocol/client ~1000 行） | 编解码黄金样本 51 例全绿；真实数据字段已核对；forwarder/probe/catalog 三处已接入；待真实账号端到端 |
| **ZCode provider** | `internal/providers/zcode`（identity/request/response/client + 7KB system） | 协议黄金样本 55 例全绿（含官方 system 逐字节）；真实数据字段已核对；三处接入完成；待真实 JWT 端到端 |
| **OpenCode provider** | `internal/providers/opencode`（protocol/client） | 44 例黄金样本全绿；SSE 嵌套解包/sync 去重/工具感知/降级轮询；三处接入完成；待真实 opencode serve 端到端 |
| **Cline provider** | `internal/providers/cline`（protocol/client） | 45 例黄金样本全绿；`Bearer workos:` + 指纹头 + 剥离 max_tokens + 免费通道强制 stream 聚合；三处接入完成；待真实 workos token 端到端 |
| **本地 CLI 导入** | `internal/localcli` + `internal/crypto/zcode_blob.go` | 10 平台目录/六种凭据文件扫描/Fernet 入库/刷新 + ZCode enc:v1 AES-GCM 跨语言验证；Cline 浏览器授权可用 |
| **账号接入中心** | `internal/accounts` + `internal/pluginhost` + `routers/accounts.go` | 25 平台目录、账号卡片（无 token）；原生 key + 插件引擎账号 + echo 账号聚合；`/api/accounts` 与 `/api/cli/*` 已注册 |
| **OAuth 登录** | `internal/oauth` + `routers/oauth.go` | 内置 9 个 profile；PKCE/device/CodeBuddy + 自身 `/oauth/authorize`/`token`；`oauth_probe_headers` 已接；平台实弹待用户 |
| **媒体代理** | `internal/forward/media.go` + `internal/routers/media.go` | embeddings/image/transcription/tts/video 全链；Gemini 转换复用 adapter；httptest 端到端通过 |
| **多模型聚合** | `internal/routers/multi.go` | `/v1/multi/*` 串行 fan-out，策略/直连目标 + 流式首成功；httptest 验证通过 |
| **插件与定时任务** | `internal/plugins` + `routers/plugin_endpoints.go` | HTTP 配置驱动插件可执行；定时任务真实执行 + 20s 调度循环；Python 入口脚本明确不支持 |
| **周边端点** | `internal/peripherals` + `routers/peripherals.go` | 监控 SSE、更新检查、云端元数据、免费模型、在线/支持平台模板、git 仓库状态 |
| 前端托管 | `internal/routers/spa.go` + `embed.go` | 移走磁盘前端后单 exe 仍能服务首页/JS |
| 开机自启 | `internal/system` | Windows VBS 脚本 |

**测试基线**（接手后先跑一遍确认绿）：

```bash
cd Y:\localrouter-go
set GOTOOLCHAIN=local
set GOMODCACHE=G:\gocache\mod
set GOCACHE=G:\gocache\build
go test ./...
go vet ./...
```

> ⚠️ 本机 C 盘几乎满，所有 go 命令必须带上面三个环境变量（缓存已指向 G 盘），否则会报磁盘空间不足。

### 3.2 关键设计决策（不要轻易改）

1. **存量表绝不 AutoMigrate**：`database.EnsureSchema` 只对不存在的表建表；存量表只按 Python 的 `_add_missing_columns` 清单补列。GORM 对存量表 AutoMigrate 会生成 `__temp` 表并破坏 NOT NULL 字段（已踩过坑）。
2. **时间格式**：`LocalTime` 落库用 `2006-01-02 15:04:05`（naive UTC），与 SQLAlchemy 的 `CURRENT_TIMESTAMP` 一致；API 输出用 ISO，部分端点（对话/策略）用 Python `str(datetime)` 的空格格式。
3. **Golden test 的确定性**：录制 Python 样本时冻结了 `time.time()=1700000000`、`uuid4` 从 int=1 递增；`internal/adapter/golden_test.go` 里 `testDeterministicSetup()` 做了同样的注入。**改 adapter 后必须重跑 151 个样本**。
4. **端口**：Go 版默认 12003，Python 版默认 12002，可同时运行。环境变量 `BACKEND_PORT` 可覆盖，测试另用独立端口（12099/12101）。
5. **协议转换优先于 litellm**：Go 版不引入 litellm，完全靠 `internal/adapter`。

---

## 四、文件结构

```
Y:\localrouter-go\
├── main.go                      服务入口：装配路由、DB、优雅停机
├── embed.go                     go:embed 内嵌 frontend/dist
├── go.mod / go.sum              依赖（gin / gorm / glebarez-sqlite / fernet-go 等）
├── README.md                    使用说明
├── docs\
│   └── MAPPING.md               Python→Go 模块映射 + 阶段计划（历史文档，部分状态已过时，以本文件为准）
├── scripts\
│   ├── build.bat / build.sh     构建脚本（含 G 盘缓存设置）
│   ├── mock_upstream.py         端到端测试用的 mock OpenAI 上游
│   └── record_protocol_golden.py  从 Python 重新导出协议黄金样本
├── frontend\dist\               前端产物（5.3MB，必须入库，go:embed 依赖）
├── testdata\protocol\           26 个 JSON，151 个协议黄金样本（必须入库）
├── testdata\qoder\              9 个 JSON，51 个 Qoder 编解码黄金样本（必须入库）
├── testdata\zcode\              17 个 JSON，55 个 ZCode 协议黄金样本（含 7KB 官方 system，必须入库）
├── testdata\opencode\           12 个 JSON，44 个 OpenCode 协议黄金样本（必须入库）
├── testdata\cline\              11 个 JSON，45 个 Cline 协议黄金样本（必须入库）
├── scripts\record_cline_golden.py 从 Python 重新导出 Cline 黄金样本
├── internal\
│   ├── config\                  配置（.env + LOCALROUTER_DATA_DIR）
│   ├── types\                   LocalTime（Python DATETIME 兼容）
│   ├── crypto\                   Fernet（与 Python 互操作）+ 互操作测试
│   ├── settings\                 app_settings.json + mtime 缓存
│   ├── database\                 SQLite 连接/建表/补列/种子
│   ├── models\                   11 张表的 GORM 模型
│   ├── knownmodels\              84 条模型元数据 + 能力推断（88 样本测试）
│   ├── keyhealth\                key 失败分类/计数/复活策略
│   ├── balancer\                 规则选择 + key 选择 + 轮询/tracker
│   ├── adapter\                  ★ 协议转换层（26 函数，151 样本测试）
│   │   ├── helpers.go            基础 helper / pyDumps / 工具映射
│   │   ├── requests.go           openai↔claude/gemini 请求互转
│   │   ├── responses.go          响应转换 + 流式 chunk
│   │   ├── more.go               图片/语音/视频/responses API/流式多块
│   │   └── golden_test.go        151 样本对照驱动
│   ├── forward\                  转发核心（3 协议 + 流式 + 策略路由）
│   ├── providers\workbuddy\      WorkBuddy 原生账号客户端
│   ├── providers\qoder\          ★ Qoder/QoderCN 原生账号（codec/protocol/client + golden_test）
│   ├── providers\zcode\          ★ ZCode 原生账号（identity/request/response/client + system_blocks.go + golden_test）
│   ├── providers\opencode\       ★ OpenCode CLI 账号（protocol/client + golden_test）
│   ├── providers\cline\          ★ Cline / ClinePass 账号（protocol/client + golden_test）
│   ├── localcli\                 ★ 本机 CLI 凭据扫描/导入/刷新 + Cline 浏览器会话
│   ├── accounts\                 账号中心平台目录与卡片 DTO
│   ├── oauth\                    ★ 平台 OAuth 流程 + 内置 oauth_profiles.json
│   ├── plugins\                  ★ 插件存储/HTTP 执行/定时任务调度
│   ├── peripherals\              ★ 监控总线/平台模板/免费模型/更新检查
│   ├── monitorbus\               ★ 日志事件总线（SSE）
│   ├── accessauth\               入站鉴权 + 端点分组
│   ├── browserauth\              PBKDF2 + 手写 HS256 JWT
│   ├── middleware\               动态 CORS
│   ├── scheduler\                cron 解析 + 任务排程（8 样本测试）
│   ├── system\                   Windows 开机自启
│   ├── routers\                  ★ HTTP 路由层（见下）
│   └── version\                  版本信息（ldflags 注入）
└── localrouter.exe               当前构建产物（32MB，v3.1.0）
```

### 路由层文件对照（`internal/routers/`）

| Go 文件 | Python 对应 | 状态 |
|---|---|---|
| `system.go` | `main.py` 探活 + `service.py` + settings auto-start | ✅ |
| `providers.go` | `routers/providers.py` | ✅ CRUD；`/supported`、`/hot-providers` 占位 |
| `api_keys.go` | `routers/api_keys.py` | ✅ CRUD + 批量测试；Qoder/ZCode/OpenCode/Cline 专用探测已接 |
| `models_api.go` | `routers/models.py` | ✅ CRUD + fetch/sync + test；Qoder/ZCode/OpenCode/Cline 专用目录已接 |
| `accounts.go` / `cli_import.go` | `routers/accounts.py` + `cli_import.py` | ✅ 账号页 + CLI 检测/导入/Cline 浏览器回调；插件账号已通过 EchoBird 引擎桥接，额度抓取/签到未移植 |
| `oauth.go` | `routers/oauth_flow.py` + `oauth_login.py` | ✅ 平台 OAuth + 自身授权服务器；PKCE/device/CodeBuddy 全链路单测通过 |
| `media.go` | `routers/proxy.py` 媒体段 | ✅ 五类媒体端点（含 Gemini 转换与 multipart），501 桩已移除 |
| `multi.go` | `routers/proxy.py` multi 段 | ✅ 多目标聚合 + 流式首成功，501 桩已移除 |
| `plugins.go` / `plugin_endpoints.go` | `routers/plugins.py` + `script_plugins.py` | ✅ 插件 CRUD/运行/审计 + 定时执行；Python 运行时插件标记不支持 |
| `strategies.go` | `routers/strategies.py` | ✅ CRUD + 规则嵌套事务 |
| `logs.go` / `dashboard.go` | 同名 | ✅ |
| `conversations.go` / `client_keys.go` | 同名 | ✅ |
| `backup.go` / `icons.go` | 同名 | ✅ |
| `settings_api.go` | `routers/settings.py` | ✅ GET/PUT；repository 更新未做 |
| `scheduled_tasks.go` | `routers/scheduled_tasks.py` | ✅ 管理；执行引擎留桩（阶段 5） |
| `proxy.go` | `routers/proxy.py` | ✅ chat 类全通；媒体/多模型聚合 501 |

---

## 五、TODO 清单（接手工作）

### P0 — 影响用户主力使用（优先做）

#### 1. 剩余 4 个逆向 provider 移植

原 agent 因 API 频率限制未完成。每个都是独立模块，可并行。

| Provider | Python 源文件 | 行数 | 目标 Go 包 | 关键点 |
|---|---|---|---|---|
| ~~Qoder / QoderCN~~ ✅ | `services/qoder_proxy.py` + `qoder_quota.py` | 589 + 302 | `internal/providers/qoder/` | **已完成**：自定义 Base64 + AES-CBC + RSA 封装 + 签名，51 例黄金样本全绿；三处接入已完成。待真实账号端到端 |
| ~~ZCode~~ ✅ | `services/zcode.py` | 789 | `internal/providers/zcode/` | **已完成**：指纹头 + 官方 system 三段块 + SSE 翻译 + 错误分类，55 例黄金样本全绿，三处接入完成。待真实 JWT 端到端 |
| ~~OpenCode~~ ✅ | `services/opencode.py` | 863 | `internal/providers/opencode/` | **已完成**：Basic + session/prompt/SSE + 44 例黄金样本全绿，三处接入完成。待真实账号端到端 |
| ~~Cline~~ ✅ | `services/cline.py` | 294 | `internal/providers/cline/` | **已完成**：`Bearer workos:` + 指纹头 + 剥离 max_tokens + 免费通道强制 stream 聚合，45 例黄金样本全绿，三处接入完成。待真实 token 端到端 |

接入方式参考 `internal/forward/forwarder.go` 里 WorkBuddy 的分派（`isWorkBuddy` / `wbCredential`），以及 `forwarder.py` 的 `_forward_*` 系列。`probeKey` 的 Qoder/ZCode/OpenCode/Cline 专用探测桩均已实现。

**验收标准**：用真实账号跑一次非流式 + 流式请求，与 Python 版结果比对。

#### 2. 本地 CLI 凭据导入 + 账号接入页

| 项 | Python 源文件 | 行数 |
|---|---|---|
| CLI 凭据导入 | `services/local_cli.py` | 919 |
| 账号聚合 | `services/account_hub.py`, `account_quota.py`, `account_routing.py` | 327 + 938 + 268 |
| 账号路由 | `routers/accounts.py` | 791 |
| CLI 导入路由 | `routers/cli_import.py` | 372 |
| 原生账号存储 | `services/native_accounts.py` | 1213（AES-256-GCM） |

目前 `/api/accounts`、`/api/cli/*` 均已注册；插件账号通过 `internal/pluginhost` 复用已安装的 EchoBird 账号引擎读取（60s 缓存），无需 Python 后端。

### P1 — 功能完整性

#### 3. OAuth 登录流程

`routers/oauth_flow.py`(148) + `routers/oauth_login.py`(218) + `services/oauth_providers.py`(667) + `services/browser_auth.py`（Go 侧已有）。Go 已有 JWT 与虚拟 Key 鉴权，但缺浏览器 OAuth 授权端点与 provider profile 驱动流程。`data/oauth_profiles.json` 可直接复用。

#### 4. 媒体端点

`/v1/embeddings`、`/v1/images/generations`、`/v1/audio/transcriptions`、`/v1/audio/speech`、`/v1/videos` 目前返回 501。Python 对应 `forwarder.forward_embeddings/image/transcription/tts/video`（约 250 行）+ `protocol_adapter` 里已有图片/语音/视频转换函数（Go adapter 已移植）。主要是补 `internal/forward` 的转发函数 + `proxy.go` 的注册。

#### 5. 多模型聚合（`/v1/multi/*`）

Python 端用 litellm 扇出到多个策略（proxy.py 约 280 行）。Go 版计划原生实现（并发 fan-out + 聚合），不引入 litellm。

#### 6. 插件系统重设计（阶段 5）

现状：Python 插件是进程内 `importlib` 执行，且直接 import 后端内部模块。Go 无法原样跑。三个方案：

- **sidecar**：Python 子进程跑存量插件，stdin/JSON-RPC 通信（存量零改动，但要带 Python）
- **HTTP 契约**：插件=任意语言的 HTTP 服务（推荐新插件走这条）
- **Lua/WASM 嵌入**（gopher-lua / wazero）

Python 源文件：`script_plugin_manager.py`(547) + `script_plugin_context.py`(210) + `script_plugin_permissions.py`(60) + `script_task_runner.py`(158) + `script_scheduler.py`(224，Go 已有解析部分) + `routers/script_plugins.py`(448) + `routers/plugins.py`(200)。

当前 `scheduled_tasks.go` 的手动触发只写一条"待移植"日志，接上执行引擎后替换。

#### 7. 周边端点

`/api/monitor`（SSE 实时推流）、`/api/update`（git 拉取+自重启）、`/api/cloud`、`/api/providers/free-models`、`/api/providers/online`、`/api/providers/supported`、`/api/providers/hot-providers`。

`providers.go` 的 `/supported` 和 `/hot-providers` 已由 `internal/peripherals/static.go` 内嵌模板填充，前端"热门平台弹窗"不再为空（原项目 git 历史 `3b040c3` 的 bug 已规避）。

#### 8. 原生桌面窗口壳（阶段性）

当前是单 exe + 浏览器访问 `http://127.0.0.1:12003`。若要隐藏命令行窗口、做成原生窗口，可用 Wails v2 或 webview_go 包一层 WebView2。

### P2 — 打磨

- ✅ balancer 已统一：`balancer.go` 仅包注释，`full.go` 为唯一实现（T-13）
- ✅ `docs/MAPPING.md` 已按实际实现更新（T-17）
- ✅ Docker 构建文件已移植：单二进制 + 内嵌前端，单端口 12003（T-18）
- ✅ `start/stop/install.bat|sh` 已移植（T-18）
- 真实账号端到端回归（T-19）待用户执行；自动化回归已全绿

---

## 六、给接手同事的操作指南

### 6.1 环境

- Go 1.25（本机 `GOTOOLCHAIN=local`）；C 盘满，缓存必须指向 G 盘
- Python 3.12 + venv（仅用于跑黄金样本导出脚本 / 对照验证）
- node v24（如需重新构建前端）

### 6.2 常用命令

```bash
cd Y:\localrouter-go
set GOTOOLCHAIN=local
set GOMODCACHE=G:\gocache\mod
set GOCACHE=G:\gocache\build

go test ./...                          # 全量测试（应全绿）
go vet ./...                           # 静态检查（应干净）
scripts\build.bat v3.1.0               # 构建单 exe
.\localrouter.exe                      # 运行 → http://127.0.0.1:12003
```

### 6.3 数据兼容验证套路

1. 从 `Y:\ApiRouteManeger\backend\data\` 复制 `app.db` / `.encryption_key` / `app_settings.json` 到临时目录
2. `set LOCALROUTER_DATA_DIR=<临时目录>` 启动 Go 版（用独立端口避免撞 Python 版）
3. 对比 `/api/providers`、`/api/logs`、`/api/dashboard/stats` 的数量与 Python 版一致性
4. 用 Python 的 `cryptography.Fernet` 解密 Go 写入的 key，验证密文互通

### 6.4 协议层改动流程（务必遵守）

1. 改 `internal/adapter/*.go`
2. `go test ./internal/adapter/ -run TestProtocolGolden -v` 必须 151/151 通过
3. 如需新增样本：改 `scripts/record_protocol_golden.py`，用 Python venv 重跑导出，再对照

### 6.5 转发链路端到端验证

```bash
python -I scripts\mock_upstream.py     # 启动 mock 上游（127.0.0.1:12999）
# 用管理 API 创建 provider(base_url=http://127.0.0.1:12999/v1) + key + model
curl -X POST http://127.0.0.1:12003/v1/chat/completions -H "Content-Type: application/json" \
  -d '{"model":"mock-model","messages":[{"role":"user","content":"hi"}]}'
```

### 6.6 注意事项

- Python 版默认 12002、Go 版默认 12003，可同时运行；若改端口需避免重复
- 改 `database.EnsureSchema` 前先看 3.2 节的"存量表绝不 AutoMigrate"
- 所有 Python 源文件只读，不要在原项目里改
- 提交前跑 `go vet ./...`（曾因非常量格式串被拦下）
