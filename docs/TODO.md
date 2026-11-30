# LocalRouter Go 重写 — TODO 任务清单

> 配套 [HANDOFF.md](HANDOFF.md)。状态：2026-11-24  
> 图例：⬜ 未开始 / 🟡 进行中 / ✅ 完成  
> 基线 commit：`429451a`

---

## 2026-11-26　五项功能 QA 修复（已完成）

用户反馈"模型测试 / Key 测试 / 对话测试 / 日志监控 / 账号添加全部失败"，逐项复现后修复：

| 功能 | 根因 | 修复 |
|---|---|---|
| Key 测试 | `api_keys.go` 部分路由漏 `/api` 前缀，前端调用 404 | 双注册 `/api/...` 与旧路径，key test/test-all/CRUD 全部 200 |
| 模型测试 | 裸 HTTP 探测绕开逆向 provider 协议 | `probeModel` 改为复用 `forward.ForwardOnce` 真实链路 |
| 对话测试 | 策略只试首条规则（WorkBuddy 凭据失效）即 502 | 非流式按策略全部规则逐条回退；`ds-flash` 已实测 200 |
| 日志监控 | SSE 无初始报文，30s 才有心跳 | 立即下发 `: connected`，心跳缩到 10s |
| 账号添加 | 无 login 端点；插件账号引擎未接登录 | 补齐 oauth / plugin / Cline / ZCode 登录分派；WorkBuddy/WorkBuddy AI 走插件引擎授权；echo 平台返回明确未移植说明 |

新增回归测试：`internal/routers/qa_regression_test.go`（Key 前缀别名 + OAuth 登录端点）；`go test ./...` 与 `go vet ./...` 全绿。

**2026-11-26 追加**：下游调用 `codefree` 报 `empty_model_response`。复现发现首条 Kilo 免费规则在 `max_tokens=32` 时只返回 reasoning、`content=null`，Go 把 200 判为成功。已修：空正文（无 content/tool_calls）视为失败并继续回退策略后续规则；`reasoning` 同时归一为 `reasoning_content`。复验 `codefree` 200 且有正文（提交 `766c73f`）。

**2026-11-26 再追加**：组合路由页「测试 / 测试全部」原先 404 —— 前端调用 `/api/strategies/{id}/test`、`/test-rules`、`/rules/{ruleID}/test`，Go 只实现了 CRUD。已补齐三条端点：复用 `ForwardOnce` 真实转发链路并发探测（上限 5）、回写模型状态、单条测试失败回退。`huoshan-rixie` 复验 200：7 条中 4 条通过，3 条失败均为规则引用了已删除的模型 ID（2363/2357/2358），属数据陈旧而非接口故障。

**2026-11-26 第三追加**：WorkBuddy 插件账号（`alias=plugin:...`）请求路径不通，Go 把 `plugin-managed` 当 access_token 直连 `/v2/chat/completions`，上游返回 404 Route Not Found。已按 Python `_forward_plugin_proxy` 补齐 `internal/pluginhost/proxy.go`：以插件引擎 `proxy` 操作中继 OpenAI 请求（凭据留在引擎内），非流式与原样 SSE 流式均已接通。复验：key test / model test / `42/deepseek-v4.1-flash` 非流式均 200，流式 28 帧 + DONE。

**2026-11-26 第四追加**：WorkBuddy 插件账号「获取模型列表」返回空数组——插件账号凭据在引擎内，`/v3/config` 匿名访问只给 `models:null`。已加 `catalogFromDB` 回退：`fetchCatalog` 在 WorkBuddy 插件账号拉取失败/空结果时，用该平台已登记的模型行生成目录（带 `already_added`）。复验 `POST /api/models/fetch/42` 返回 20 条模型。

**2026-11-26 第五追加**：下游用 `huoshan-rixie` 报 404 `模型不存在`。根因不是策略缺失，而是 `resolveModel` 只试了 `Balancer.SelectRule` 选中的首条规则；该规则引用已删除模型 ID 2363，于是直接判定策略不存在。已改为从策略的全部有效规则中解析候选，陈旧规则在 `HandleCompletion` 回退循环里跳过。复验 `huoshan-rixie` 非流式 200 且有正文；新增 `TestResolveModelSkipsStaleStrategyRule` 回归。

**2026-12-01 2api Release 插件基座**：按“Go 为主、仍维护、有 Release”筛选并接入四个社区网关：`xu20060420fan-cell/workbuddy2api-trae-qoder-minimax-panel`（WorkBuddy/TRAE/Qoder，MIT，v1.15.14-panel）、`7sen1ot/zcode2api`（Apache-2.0，v1.7.5）、`jasonxu114514/opencode2api`（GPL-3.0，v1.5.2，仅独立进程）、`luawei1/cline2api`（MIT，v1.6.7）。新增 `internal/bridge2api`：下载 release + SHA256 校验 + 生成配置 + 子进程管理 + `/v1/models` 目录拉取，并幂等登记 Provider/ApiKey/ModelRow；新增 `/api/bridge2api/*` 管理端点。详见 `docs/BRIDGE2API.md`。

**2026-11-26 第六追加（EchoBird 对齐）**：账号接入链路原先取自 `https://github.com/edison7009/EchoBird`，Go 侧按 Python 移植稿逐项校准：①握手 `tools` 从全 `null` 改为携带本机客户端 `executable`（CLI hints + `paths.json` 桌面 exe 模式），握手超时 8s→20s；②引擎进程按 application 单例复用，失败才销毁重建（对齐 `_workers`/`invalidateWorker`），登录 `start→poll→cancel` 不再因进程被杀丢状态；③新增 `login.complete`（claudecode）与 `models` operation；④`fetchCatalog` 对 `plugin:` key 先走引擎 `models`，失败再回退 DB；⑤`/api/accounts/sync-model-groups` 从占位 stub 改为真实物化插件账号模型组（Provider + 加密 `plugin-managed` ApiKey + 模型）。公共 EchoBird 仓 `AGENTS.md` 明确桌面源码在私有 `EchoBird-secret-`，协议细节以已安装引擎 + Python 旧实现为准。验证：`go test ./...`/`go vet` 全绿；实弹 `/api/accounts` 13 账号（10 插件）、sync 10 组、`42/auto` 非流式+流式 200。

---

## P0 — 主流程可用性（最高优先级）

### T-01　Qoder / QoderCN provider ✅（代码完成，待真实账号端到端）

- **影响**：用户平台"Qoder CN"（近 30 天 44 请求）
- **源**：`Y:\ApiRouteManeger\backend\app\services\qoder_proxy.py`(589) + `qoder_quota.py`(302)
- **目标**：`internal/providers/qoder/` ← **已实现**
- **完成内容**：
  - `codec.go`：自定义 Base64（64 字符表 + `$` 填充 + 三段交换）、PKCS7、AES-128-CBC（key 兼作 IV）、RSA-PKCS1v15、紧凑保序 JSON + Python 风格转义、md5 签名
  - `protocol.go`：`QoderError`、凭据映射（EchoBird）、错误分类/排队识别、`PrepareRequest`、`UnpackEnvelope`（含 Python 风格带空格 JSON 重排）
  - `client.go`：`ListModels`、`CallModel`（账号冷却、体积预检、会话亲和/主机切换、瞬时重试 418/5xx、排队有限等待重试）
  - 黄金样本：`testdata/qoder/*.json` 共 51 例，录制脚本 `scripts/record_qoder_golden.py`；`golden_test.go` 全部通过
  - 接入：`forwarder.go`（`isQoder`/`qoderPlatform`/`qoderCredential` + 非流式/流式两处分派）、`api_keys.go`（探测桩）、`models_api.go`（专用目录）
- **关键事实**（已用真实 app.db 验证）：
  - provider `auth_type=qodercn-g`、key `oauth_profile=qodercn`，`platform` 直接取 `oauth_profile`（与 Python `_forward_qoder_echo` 一致）
  - `key_value` 解密后为空串；真实凭据全在 `oauth_refresh`（EchoBird JSON：edition/access_token/device_token/user_id/machine_id/name/email）
  - 代码有 `plainKey != ""` 保护，空 key_value 不会覆盖 oauth_refresh 里的真实 token
- **黄金样本对照策略**：RSA-PKCS1v15 与 md5 签名含随机因子，无法逐字节对照；测试改为验证静态字段逐字节一致 + authorization 的 payload 段（AES info）一致 + 签名用实际字段重算自洽
- **剩余验收**：真实账号跑一次非流式 + 流式，与 Python 版比对（需用户提供可用账号）

### T-02　ZCode provider ✅（代码完成，待真实账号端到端）

- **影响**：用户平台"ZCode (z.ai · GLM)"（10 请求）
- **源**：`services/zcode.py`(789)
- **目标**：`internal/providers/zcode/` ← **已实现**
- **完成内容**：
  - `identity.go`：JWT 解析（sub/exp）、设备身份（uuid5 DNS）、session_id、完整 3.16.3 darwin 指纹头、模型别名映射
  - `request.go`：OpenAI→Anthropic 转换、官方 3 段 system 拼接（system_blocks.go 由脚本从 Python 生成，7KB 逐字节一致）、cache_control、metadata.user_id、thinking 重映射
  - `response.go`：业务码错误映射（3012 WAF / 3007 验证码 / 1005、1113、1308~1321 配额）、Anthropic SSE→OpenAI chunk、非流式 message→completion
  - `client.go`：ChatCompletion（SSE 聚合）、StreamChunks、静态模型目录、上游错误处理
  - 黄金样本：`testdata/zcode/*.json` 共 55 例，录制脚本 `scripts/record_zcode_golden.py` + `scripts/gen_zcode_system_go.py`；`golden_test.go` 全绿
  - 接入：forwarder 非流式/流式分派（含 ZcodeError→error JSON）、api_keys 探测桩（本地 JWT 结构+过期校验）、models_api 静态目录
- **关键事实**（真实 app.db 验证）：`auth_type=zcode`、`oauth_profile=zcode`，key_value 解密后=JWT（对话凭据），oauth_refresh=refresh token（不用）；ZCode 无目录 API，静态 2 模型；temperature 默认 0.7、流式 timeout=max(strategy,600)
- **剩余验收**：真实 JWT 跑通非流式 + 流式，确认指纹头不被 WAF 拦截

### T-03　OpenCode provider ✅（代码完成，待真实账号端到端）

- **影响**：用户平台"OpenCode Zen 免费车道"（8 请求）
- **源**：`services/opencode.py`(863)
- **目标**：`internal/providers/opencode/` ← **已实现**
- **完成内容**：
  - `protocol.go`：错误提取、Basic 认证、effort 映射、文本规范化、图片提取、模型解析、工具注册表/系统注入/`<tool_call>` 解析（含流式 filter）、parts 构造、poll snapshot
  - `client.go`：request/health/listModels、createSession/prompt/deleteSession、SSE 订阅（嵌套 payload 解包 + sync 去重 + partID→type 映射 + 工具感知 + 中间 stop 忽略）、三段超时、降级轮询、ChatCompletion/StreamChunks
  - 黄金样本：`testdata/opencode/*.json` 共 44 例，录制脚本 `scripts/record_opencode_golden.py`；`golden_test.go` 全绿
  - 接入：forwarder 非流式/流式分派（`oauth_profile=opencode` 识别）、api_keys health 探测、models_api 动态目录
- **关键事实**：识别靠 `oauth_profile=opencode`（CLI 导入账号，Basic 密码=key_value，直连 opencode serve 4096）；用户现有的 `base_url=127.0.0.1:12005`/`auth_type=api_key` 是 apiserver 插件网关，走通用 openai 路径，**不受影响**
- **剩余验收**：真实 opencode serve + CLI 账号跑通（需用户环境）

### T-04　Cline provider ✅（代码完成，待真实账号端到端）

- **影响**：用户平台"Cline / ClinePass"（13 请求）
- **源**：`services/cline.py`(294)
- **目标**：`internal/providers/cline/` ← **已实现**
- **完成内容**：
  - `protocol.go`：完整指纹头（`Bearer workos:<token>` / `X-CLIENT-TYPE: cline-sdk` / `X-CORE-VERSION: 0.0.66` 等）、`_build_body` 剥离 max_tokens、免费通道强制 stream 判定、`{data:{...}}` unwrap、SSE 聚合（reasoning 改名 / tool_calls 分片拼接 / 仅 reasoning 兜底）、模型目录过滤（`:free` + 官方白名单，`recommended-models` 去重）
  - `client.go`：`Health` / `ListModels`（trust_env=false）、`ChatCompletion`（非免费 JSON 与免费通道强制流式聚合）、`StreamChunks`；超时/连接错误映射为 `ClineError`
  - 黄金样本：`testdata/cline/*.json` 共 45 例，录制脚本 `scripts/record_cline_golden.py`（stub httpx + 冻结 uuid/time）；`golden_test.go` 全绿
  - 接入：forwarder 非流式/流式分派（`auth_type=cline` / `oauth_profile=cline`）、api_keys 可达性探测（GET /models）、models_api 动态免费模型目录
- **关键事实**（真实 app.db 验证）：provider `id=55`、`auth_type=cline`、`base_url=https://api.cline.bot/api/v1`、`protocol=openai`；key `oauth_profile=cline`，`key_value` 解密后为 workos JWT（直接用于 `Bearer workos:`），`oauth_refresh` 为 `{"refresh_token": ...}`；当前无可用 key，需用户在 App 内完成 Cline 浏览器授权
- **剩余验收**：真实 workos token 跑通非流式 + 流式，确认免费模型不被 403/500

### T-05　本地 CLI 凭据导入 + 账号接入页 ✅（最小可用，部分授权流待 T-07）

- **源**：`services/local_cli.py`(919)、`native_accounts.py`(1213, AES-256-GCM)、`account_hub.py`(327)、`account_quota.py`(938)、`account_routing.py`(268)
- **路由**：`routers/accounts.py`(791)、`routers/cli_import.py`(372)
- **完成内容**：
  - `internal/localcli`：`CLI_PLATFORMS` 10 平台目录（detect/paste/browser、路径模板、刷新端点）、`detect_credentials` 六种文件类型扫描、`extract_credentials`（含 camelCase 归一与 ZCode enc:v1 解密）、`ensure_provider` / `store_cli_key`（Fernet 兼容、单账号替换 / ZCode 多账号共存）、`refresh_cli_token`（json/form/AWS SSO）、Cline 浏览器授权会话
  - `internal/crypto/zcode_blob.go`：ZCode `enc:v1` AES-256-GCM 解密（Python AESGCM 互通样本已验证）
  - `internal/accounts`：25 个账号平台目录 + 账号卡片 DTO（无 token 泄露）
  - `internal/routers/cli_import.go`：`/api/cli/{platforms,detect,import,browser-start,callback,status,workbuddy/models,zcode/models}`；`internal/routers/accounts.go`：`/api/accounts`、`/platforms`、`/{key_id}/refresh`（catch-all 路由规避 Gin 静态段/通配符冲突）
  - main.go 已注册两处路由；前端 `frontend/dist` 已有页面，无需改前端
  - 数据迁移后补齐账号聚合：`internal/pluginhost` 通过 EchoBird 引擎 stdin 握手 + `/operation` 调 `accounts.saved`，把 WorkBuddy/Claude Desktop/豆包等插件账号并入 `/api/accounts`（60s 缓存）；`echo:%` key 也从库中还原为账号卡片
- **未覆盖**（归入 T-07/T-11）：Amazon-Q/Antigravity/WorkBuddy/ZCode 浏览器授权轮询、EchoBird 原生账号（AES-GCM `enc:v1:hex` 另一套密钥）、额度抓取与签到
- **要点**：凭据入 `api_keys`，Fernet 密文与 Python 互解；`oauth_profile` 为平台 id，`alias=CLI-<platform>`（ZCode 为 `zcode:<email>`）

### T-06　WorkBuddy 接入后的回归 ✅（已完成，保留检查项）

- `internal/providers/workbuddy/client.go`(481) 已实现并接入 forwarder
- 回归项：真实 WorkBuddy 账号非流式/流式、工具调用聚合、reasoning_content 拼接

---

## P1 — 功能完整性

### T-07　OAuth 登录流程 ✅（代码完成，待真实平台端到端）

- **源**：`routers/oauth_flow.py`(148)、`routers/oauth_login.py`(218)、`services/oauth_providers.py`(667)
- **数据**：`data/oauth_profiles.json` → 已内置到 `internal/oauth/oauth_profiles.json`（用户同名文件可覆盖/补 client_id）
- **完成内容**：
  - `internal/oauth/profiles.go`：嵌入 9 个平台配置（Claude/Codex/GitHub Copilot/Kimi/CodeBuddy CN/xAI/Openference/GitLab Duo），支持数据目录覆盖
  - `internal/oauth/session.go`：PKCE auth-code 会话（verifier/challenge/state/loopback）、device flow（含 `authorization_pending`/`slow_down`、token_params/headers）、CodeBuddy 设备流、`exchange_url` 二次兑换、`StoreKey` / `EnsureFreshToken` / `EnsureProvider`
  - `internal/routers/oauth.go`：`/api/oauth/{start,callback,status,profiles,refresh}` + 自身授权服务器 `/oauth/authorize`（HTML 登录页，仅允许 loopback redirect）、`/oauth/token`（PKCE S256/plain、一次性 code）、`/api/auth/{status,credentials,login}`，复用 `browserauth` JWT
  - `api_keys.go` 的 `oauth_probe_headers` 桩已实现：合并平台 `upstream.extra_headers` 并补 Bearer
  - Cline 浏览器授权复用 T-05 的 `/api/cli/browser-start|callback|status`
- **测试**：auth-code PKCE URL 断言、device flow pending→success 入库、自身授权服务器登录→code→token→重放拒绝、非 loopback redirect 拒绝；`go test ./...`、`go vet ./...` 全绿
- **剩余**：真实平台浏览器授权（需用户参与）；WorkBuddy 专用浏览器授权协议未完整移植

### T-08　媒体端点 ✅（代码完成，待真实上游端到端）

- **端点**：`/v1/embeddings`、`/v1/images/generations`、`/v1/audio/transcriptions`、`/v1/audio/speech`、`/v1/videos`、`GET /v1/videos/{task_id}`（普通路由 + `/k/{key}` 别名均注册）
- **完成内容**：
  - `internal/forward/media.go`：对齐 Python 五个 forwarder 方法，支持 `openai/custom` 与 `gemini` 两种上游（batchEmbedContents / :predict / :generateContent / 内联音频转录 / TTS 音频抽取 / Veo 视频）；Claude 上游显式拒绝
  - `internal/routers/media.go`：媒体模型解析（`平台/模型id` 直连优先 + `model_type` 过滤）、Balancer 选 key、OpenAI 响应归一化（Gemini 图片转 b64_json、视频转 `video.generation`）、TTS 返回原始音频字节、转录支持 multipart
  - 测试：httptest 上游覆盖 embeddings/image/speech/video/multipart transcription 全链路；`go test ./...`、`go vet ./...` 全绿
- **注意**：媒体上游 client 与 chat 路径分离，`InsecureSkipVerify=true` 与 Python `ssl_relax` 对齐；视频查询需 `?_provider_id=<id>`

### T-09　多模型聚合 `/v1/multi/*` ✅（代码完成）

- **源**：`routers/proxy.py`(1411-1619, ~280 行)
- **完成内容**：
  - `internal/routers/multi.go`：解析 `targets`（`strategy` 或 `provider_id` + `model_id/model`）、策略规则 + `Balancer.SelectRule` + 选 key，复用 `forward.ForwardOnce` / `ForwardStream`
  - 非流式返回 `{"results":[...]}`（逐目标聚合，失败项带 error）；流式按目标顺序尝试，首个成功目标输出 `target: <label>` 前缀 + SSE 帧 + `[DONE]`，全失败输出 error SSE
  - 测试：httptest 上游 + 内存 SQLite，覆盖策略目标/直连目标/非法目标、流式首成功路径
- **差异**：Python 默认走 litellm 并发扇出；Go 版无 litellm，改为串行逐目标（结果语义一致，延迟略高）；`use_litellm` 字段被忽略

### T-10　插件系统（阶段 5）✅（Go 原生等价实现，Python 入口脚本不支持）

- **源**：`script_plugin_manager.py`(547)、`script_plugin_context.py`(210)、`script_plugin_permissions.py`(60)、`script_task_runner.py`(158)、`routers/script_plugins.py`(448)、`routers/plugins.py`(200)
- **完成内容**：
  - `internal/plugins`：插件记录持久化（`data/script_plugins/installed.json`、`data/plugins/installed.json`）、manifest URL 安装（SHA256 校验）、启停/卸载/设置、审计日志
  - 执行引擎：manifest 带 `http` 段的配置驱动插件由 Go 原生 HTTP 执行（支持 `{{param}}` 模板）；`.py` 入口明确返回"Python 脚本插件运行时未移植"，不伪装成功
  - `internal/plugins/tasks.go`：定时任务真正执行（`ExecuteTask` 写 `ScheduledTaskRun`、更新 `last_run_at/last_ok/next_run_at`），20s ticker 调度循环 + 分钟级去重，`main.go` 启动
  - `internal/routers/plugin_endpoints.go`：/api/plugins 与 /api/script-plugins 全部前端调用路径（check/install/task/enable/disable/settings/run/run-async/run-batch/audit/accounts/service-*）；原生插件二进制编排明确返回未支持
  - `scheduled_tasks.go`：补 `GET /runs`、`GET /stats`；手动触发改为真实执行（catch-all 路由规避 Gin 静态/通配符冲突）
- **测试**：manifest 安装→HTTP 执行→审计→禁用拒绝、定时执行写记录、插件端点与任务端点全链路
- **不支持**：CPython `importlib` 加载 `run(ctx)` 与 `ctx.credentials/database/settings` 能力注入、`__main_loop__`、UI 自动化类插件、apiserver 二进制编排、echobird 原生 worker 执行链

### T-11　周边端点 ✅（代码完成）

| 端点 | Python 源 | Go 实现 |
|---|---|---|
| `/api/monitor/recent`、`/stream` | `routers/monitor.py` | 近 5 小时日志 + token 聚合；`internal/monitorbus` 进程内事件总线，`forward.writeLog` 落库后广播；SSE 30s 心跳 |
| `/api/update/check`、`/apply`、`/status` | `routers/app_update.py` | GitHub Releases 对比（5 分钟缓存）；`dry_run=true` 返回计划，真实自更新落地明确返回未移植 |
| `/api/cloud/meta` | `routers/cloud_meta.py` | 公告 + 赞助席位，5 分钟缓存，公开端点直连 |
| `/api/providers/free-models`、`/join` | `routers/free_models.py` | OpenCode Zen / Kilo 免费池实时拉取（10 分钟缓存），join 创建免密 provider/key/models |
| `/api/providers/online-providers`、`/refresh` | `routers/online_providers.py` | 从 Python `data/online_providers.json` 导出内嵌快照（源码已有数据，避免运行期外网依赖） |
| `/api/providers/supported`、`/hot-providers` | `routers/providers.py`(91-155) | `scripts/export_provider_templates.py` 从 Python 注册表导出 32 个模板 + 热门清单内嵌，空弹窗问题已消除 |
| `/api/settings/repository`、`/repository/update` | `routers/settings.py` | git 状态（branch/behind/clean，可选 fetch）+ `git pull --ff-only`（要求工作区干净；Go 版提示需重新 go build） |

### T-12　原生桌面窗口壳 ⬜（可选）

- 当前：单 exe + 浏览器访问
- 方案：Wails v2 / webview_go 包一层 WebView2，隐藏命令行窗口

---

## P2 — 打磨与清理

| ID | 任务 | 文件位置 |
|---|---|---|
| ~~T-13~~ | ~~统一 balancer 入口~~ ✅ 已清理：`balancer.go` 仅留包注释与 `ErrNoKey` 移至 `full.go`，唯一实现为 `SelectRule`/`SelectKeyForProvider` | `internal/balancer/full.go` |
| ~~T-14~~ | ~~补 `/supported`、`/hot-providers` 静态清单~~ ✅ T-11 已完成 | `internal/peripherals/static.go` |
| ~~T-15~~ | ~~探测接口补 Qoder/OpenCode/Cline 分支~~ ✅ 已完成 | `internal/routers/api_keys.go` |
| ~~T-16~~ | ~~models fetch/sync 补 WorkBuddy 专用目录~~ ✅ `workbuddy.ListModels` GET /v3/config + 可见模型过滤 + cn/gl 前缀，fetch/sync 双路径已接入 | `internal/providers/workbuddy/catalog.go` + `internal/routers/models_api.go` |
| ~~T-17~~ | ~~更新 `docs/MAPPING.md` 状态~~ ✅ 全部阶段表格补完成/部分完成/不支持标记 | `docs/MAPPING.md` |
| ~~T-18~~ | ~~运维脚本/Docker~~ ✅ `start/stop/install.bat|sh` + Dockerfile + .dockerignore（Go 单端口 12003，Python 版 12002，前端已内嵌） | 项目根 |
| T-19 | 完整回归：自动化部分 ✅（`go test ./...` 全绿 + 全路由注册冒烟）；**真实账号端到端待用户执行**（需用户提供各平台凭据） | 全部 |

---

## 代码内 TODO 索引（已清零，保留历史清单）

```
[已完成] main.go:4                 调度器启动（apiserver 编排明确未移植）
[已完成] main.go:65                plugins / monitor 等路由注册
[已完成] internal/forward/forwarder.go:5   provider 接入（WorkBuddy/Qoder/ZCode/OpenCode/Cline）
[已完成] internal/forward/forwarder.go:107 非标准协议错误提示
[已完成] internal/balancer/balancer.go:57  failover 语义（full.go coolingRank）
[已完成] internal/balancer/balancer.go:73  轮询下标（rotationIndex.Next）
[已完成] internal/routers/api_keys.go:331  probeKey 分支桩
[已完成] internal/routers/providers.go:96  /supported 清单
[已完成] internal/routers/providers.go:101 /supported/{id}
[已完成] internal/routers/providers.go:105 /hot-providers
[已完成] internal/routers/proxy.go:57      多模型聚合
[已完成] internal/routers/scheduled_tasks.go:2,219,226  插件执行引擎
[已完成] internal/routers/models_api.go:53 专用模型目录
```

---

## 验收清单（整体"完成"的定义）

- [ ] `go test ./...` 全绿（当前 151+88+8+互操作样本）
- [ ] `go vet ./...` 干净
- [ ] 用 Python 真实 `app.db` 启动，平台/key/日志数量一致，Fernet 密文互解
- [ ] 4 个逆向 provider 用真实账号跑通非流式+流式
- [ ] `/api/accounts`、`/api/cli/*` 前端页面可用
- [ ] 插件定时任务能实际执行
- [ ] 全部前端页面无 404（尤其热门平台弹窗）
- [ ] 单 exe 在未装 Go/Python 的机器上可运行
