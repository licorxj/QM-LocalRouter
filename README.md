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

### 🚧 未移植（重要）

- **部分逆向 provider**：Qoder / ZCode / OpenCode / Cline / 本地CLI凭据导入尚未移植
  （移植 agent 遇 API 频率限制）。**WorkBuddy/CodeBuddy 已完整移植并接入**（用户主力账号）。
  标准 OpenAI/Gemini/Claude 协议平台**完全可用**。未移植平台调用时返回明确错误。
  详见 `docs/MAPPING.md` 阶段 3。
- 插件系统（进程内 Python 插件）、SSE 可视化监控、在线平台目录等周边端点。

## 快速开始

```bash
# 构建（缓存已指向 G:\gocache，见 scripts/build.bat）
scripts\build.bat v3.1.0

# 运行（双击 exe 亦可）—— 前端已内嵌
.\localrouter.exe
# → http://127.0.0.1:12002   （与 Python 版同端口）

# 指向 Python 版现有数据（无缝复用）
set LOCALROUTER_DATA_DIR=Y:\ApiRouteManeger\backend\data
.\localrouter.exe
```

**注意**：Python 版和 Go 版不要同时监听 12002。

## 数据兼容性

- 同一个 `app.db`：表结构/列名/DATETIME 格式逐项对齐；只对缺失表建表，存量表只补列，绝不重建。
- 同一把 `.encryption_key` / 同一个 `app_settings.json`：Fernet 密文双向可解。
- 迁移期可随时切回 Python 版，数据无损。

## 与 Python 版的差异

| 项 | Python | Go |
|---|---|---|
| 版本信息 | 运行时 git describe | 编译期 ldflags |
| litellm | `/v1/multi/*` 使用 | 移除（阶段 3 原生实现） |
| 前端 | 独立 dist 目录 | go:embed 编入二进制 |
| 逆向 provider | 全部支持 | 阶段 3（见上） |

## 测试

```bash
set GOTOOLCHAIN=local GOMODCACHE=G:\gocache\mod GOCACHE=G:\gocache\build
go test ./...          # 全部通过：adapter 151 样本 / crypto 互操作 / knownmodels 88 样本 / cron 8 样本
```
