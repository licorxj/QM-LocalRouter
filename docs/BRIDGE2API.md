# 2api Release 插件接入（bridge2api）

把社区维护、仍在活跃更新的 Go 2api 网关 release 作为独立进程插件接入 Go 基座，
统一暴露为 OpenAI 兼容 Provider / ApiKey / 模型行，复用现有策略、负载均衡与监控链路。

## 选型结果（2026-12-01）

| 平台 | 选用项目 | 语言/许可 | 最新版本 | 覆盖方式 |
|---|---|---|---|---|
| WorkBuddy / TRAE / Qoder | `xu20060420fan-cell/workbuddy2api-trae-qoder-minimax-panel` | Go / MIT | `v1.15.14-panel` | 一个二进制覆盖三平台 |
| ZCode | `7sen1ot/zcode2api` | Go / Apache-2.0 | `v1.7.5` | 独立网关 |
| OpenCode | `jasonxu114514/opencode2api` | Go / GPL-3.0 | `v1.5.2` | 独立网关，仅以子进程方式使用，不链接进主程序 |
| Cline | `luawei1/cline2api` | Go / MIT | `v1.6.7` | 独立网关 |

筛选标准：Go 为主、近 30 天有提交、公开 Release 可下载、有明确许可证、有账号池与
OpenAI 兼容 `/v1/chat/completions`。AGPL/GPL 项目仅作为独立插件进程使用，其源码不进入本仓库。

## 工作方式

- 插件 release 下载到 `data/bridge2api/<id>/<tag>/`，校验 SHA256（若 release 提供 checksum），
  并在同目录写入生成的 `config.json` 与上游 `LICENSE`。
- 每个插件独立进程，端口互不冲突；日志写到插件目录 `plugin.log`。
- 基座启动时异步拉起所有 `enabled` 的已安装插件；若端口已有监听则直接接管，不会重复启动。
- `/v1/models` 拉取模型目录后，自动登记为：
  - `Provider`：`protocol=openai`、`auth_type=bridge2api:<id>:<platform>`、`base_url=http://127.0.0.1:<port>/v1`
  - `ApiKey`：`alias=bridge2api:<id>:<platform>`，密钥加密入库
  - `ModelRow`：模型 ID 原样登记，可直接用于策略或 `<providerID>/<modelID>` 直连
- 重复安装/注册幂等，不会重复创建 Provider/Key/Model；重复安装还会按当前 spec 重写
  生成的 `config.json`，让启动配置修复无需删除已下载 release。

## API

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/bridge2api/specs` | 内置插件清单 |
| GET | `/api/bridge2api/plugins` | 已安装插件与运行状态 |
| POST | `/api/bridge2api/plugins/:id/install` | 下载 release → 启动 → 登记平台 |
| POST | `/api/bridge2api/plugins/:id/start` | 启动并重新登记 |
| POST | `/api/bridge2api/plugins/:id/stop` | 停止进程 |
| POST | `/api/bridge2api/plugins/:id/register` | 仅重新拉取模型并登记 |
| GET | `/api/bridge2api/plugins/:id/models` | 查看插件返回的模型列表 |

示例：

```bash
curl -X POST http://127.0.0.1:12003/api/bridge2api/plugins/wb2api-panel/install
curl -X POST http://127.0.0.1:12003/api/bridge2api/plugins/zcode2api/install
curl -X POST http://127.0.0.1:12003/api/bridge2api/plugins/opencode2api/install
curl -X POST http://127.0.0.1:12003/api/bridge2api/plugins/cline2api/install
```

## 需要注意

- 插件自身的账号登录/凭据仍在其管理面板完成（这些项目都要求本人账号自托管），
  Go 基座只负责进程生命周期与路由接入。
- `zcode2api`、`cline2api` 的网关密钥由插件管理面板生成，安装时基座里的 ApiKey 留空；
  用户在插件面板生成密钥后，到 Go 的 API Keys 页面更新对应 `bridge2api:*` 记录即可。
- `opencode2api` 生成的配置会启用 `anonymous: true`，这样在没有上游凭据时也能启动并暴露
  `/v1/models`（通常为空）；实际推理仍需在插件配置中填 Zen API Key / Go Key / 已保存 OAuth。
  基座只生成 `server_keys` 与匿名开关。
- 插件端口固定见 `internal/bridge2api/specs.go`；端口被占用时启动会失败，日志见插件目录。
- 下载依赖 GitHub Release 与 `HTTPS_PROXY`；离线环境可预先把 release 放到
  `data/bridge2api/<id>/<tag>/` 并写入 `installed.json`。
