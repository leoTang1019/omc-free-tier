<p align="center">
  <img src="assets/logo.png" width="96" height="96" alt="OMC Free Tier logo">
</p>

<h1 align="center">OMC Free Tier</h1>

<p align="center">
  <a href="https://github.com/WizisCool/oh-my-cpa">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/WizisCool/oh-my-cpa/main/apps/web/src/shared/assets/brand/omc-wordmark-dark.svg">
      <img src="https://raw.githubusercontent.com/WizisCool/oh-my-cpa/main/apps/web/src/shared/assets/brand/omc-wordmark-light.svg" alt="Oh-My-CPA" height="22">
    </picture>
  </a>
</p>

<p align="center">
  面向 Oh-My-CPA 的多厂商免费额度 AI 插件，兼容
  <a href="https://github.com/router-for-me/CLIProxyAPI">CLIProxyAPI</a>：
  WorkBuddy、WorkBuddy AI、MiniMax Code、SenseNova、ModelScope、OpenCode Zen Free、OpenCode Go 与 Google AI Studio
</p>

<p align="center">
  <a href="https://github.com/leoTang1019/omc-free-tier/releases"><img src="https://img.shields.io/github/v/release/leoTang1019/omc-free-tier?label=release" alt="Release"></a>
  <a href="https://github.com/leoTang1019/omc-free-tier/actions/workflows/build.yml"><img src="https://img.shields.io/github/actions/workflow/status/leoTang1019/omc-free-tier/build.yml?label=CI" alt="CI"></a>
  <img src="https://img.shields.io/badge/CLIProxyAPI-v8+-4f46e5" alt="CLIProxyAPI v8+">
  <img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT license">
</p>

<p align="center">
  <a href="README.md">English</a> · <a href="README.zh-CN.md">简体中文</a>
</p>

OMC Free Tier 是一个原生 CLIProxyAPI 多厂商插件，把多个免费 AI 服务统一接入同一个
provider 集合：WorkBuddy / WorkBuddy AI / MiniMax Code / Google AI Studio OAuth、SenseNova 公测
免费 API、ModelScope API-Inference、OpenCode Zen 的免密免费模型，以及 OpenCode Go 订阅。插件提供模型发现、OpenAI 兼容对话执行、标准化配额元数据和可选的
WorkBuddy 服务端自动化，无需独立进程，也无需桌面客户端。

本项目是 [Oh-My-CPA](https://github.com/WizisCool/oh-my-cpa) 生态的一部分。插件、商店和
动态库标识统一为 `omc-free-tier`；各上游服务保留各自的 CPA 凭证 provider key。

## 支持的免费服务

| 服务 | CPA 凭证 key | 添加账号方式 | 上游地址 |
| --- | --- | --- | --- |
| WorkBuddy（中国版） | `workbuddy` | OAuth 卡片 `workbuddy` | `https://copilot.tencent.com` |
| WorkBuddy AI（国际版） | `workbuddy` | OAuth 卡片 `workbuddy-ai` | `https://www.workbuddy.ai` |
| MiniMax Code（中国版） | `minimax-code` | OAuth 卡片 `minimax-code`（设备码） | `https://agent.minimax.cn` |
| MiniMax Code（国际版） | `minimax-code` | OAuth 卡片 `minimax-code-global`（设备码） | `https://agent.minimax.io` |
| SenseNova（公测免费） | `sensenova` | API Key 凭证文件（`"type": "sensenova"`） | `https://token.sensenova.cn/v1` |
| ModelScope API-Inference | `modelscope` | API Key 凭证文件（`"type": "modelscope"`） | `https://api-inference.modelscope.cn/v1` |
| OpenCode Zen Free | `opencode-zen-free` | 免密卡片 `opencode-zen-free`（首次轮询即完成） | `https://opencode.ai/inference/openai/v1` |
| OpenCode Go | `opencode-go` | OAuth 卡片 `opencode-go`（设备码）、控制台 API Key 表单或凭证 JSON | `https://opencode.ai/inference/go` |
| Google AI Studio | `aistudio2api` | OAuth 卡片 `aistudio2api`（本机浏览器）或导入 AI Studio 凭证 JSON | `https://aistudio.google.com` |

各服务共用同一个插件后端，但凭证、模型列表、并发限制和配额边界彼此隔离。

插件默认给每个对外发布的模型加上供应商标识：模型 ID 为 `workbuddy/<id>`、
`workbuddy-ai/<id>`、`minimax-code/<id>`、`sensenova/<id>`、`modelscope/<id>`、
`opencode-zen-free/<id>`、`opencode-go/<id>` 或 `aistudio2api/<id>`，显示名以供应商名称开头，例如
`SenseNova · GLM-5.3`、`ModelScope · GLM-5.2`、`WorkBuddy AI · GLM-5.3`、
`Google AI Studio · Gemini 4 Argon`。这样在 Codex 等客户端的
模型选择器中，同一上游模型由不同供应商提供时也能区分并精确路由到所选供应商。执行器
在发往上游前会去掉供应商标识，上游目录 key 仍保持原样。将 `provider_model_prefix`
设为 `false` 可恢复原来的无前缀模型 ID 和显示名。

## WorkBuddy 与 WorkBuddy AI

WorkBuddy 分为两个版本，它们是不同主机上的不同账号。两者产生同一种凭证
（`"type": "workbuddy"`），并在 `site` 和 `oauth_provider` 中记录签发版本。

- 每个版本一个 OAuth 入口：中国版 `workbuddy`，国际版 `workbuddy-ai`。
- 登录使用 WorkBuddy 自带桌面端的浏览器流程，无需本地回调监听器或手动粘贴回调地址。
- 轮换式 refresh token 在同一凭证上同一时刻只使用一次；企业账号每次请求携带
  `X-Enterprise-Id` 与 `X-Tenant-Id`。
- 模型列表来自该版本的 `/v3/config`，读取失败时使用内置兜底列表。CPA 路由 ID 统一转小写，
  发往上游时保留目录中的原始模型 key。
- OpenAI 对话补全支持流式、聚合后的非流式、tool calls、reasoning、图片输入和 usage。插件会
  补上 WorkBuddy 需要的请求形态：`max_tokens`、`system`、默认 system 消息、`reasoning`，
  以及客户端未指定时的模型默认推理档位；显式指定但模型不支持的档位就近映射到受支持的正档
  （同距优先模型默认档）。出站消息形状、工具 JSON Schema 与工具/结果配对会在发送前预清洗，
  减少 `11101`/`11129`/`11133`/`11148`；目录中的非对话模型会被过滤。正文开头泄漏的
  `<think:SUF>` 内联思考会归入推理字段；设 `tool_markup_repair: true` 可额外启用将泄漏的
  DSML 工具标记还原为结构化 `tool_calls`。
- 支持[执行器计量](docs/USAGE.md#execution-details)的宿主会在用量事件中收到 WorkBuddy
  上游回报的单次积分消耗。
- 配额按套餐积分、额外积分、账号总计和预付费余额标准化，重置时间取自资源包清单。
- WorkBuddy 以套餐不含该模型为由拒绝的模型，会从该凭证列表中隐藏十二小时。
- 凭证上的 `proxy_url`（支持 `http`、`https`、`socks5`、`socks5h`，或 `direct`/`none`
  显式直连）统一作用于聊天、模型发现、配额查询、token 刷新与 WorkBuddy 自动化；未配置
  的凭证继续使用 CPA 宿主 HTTP 通道（自动化则沿用标准环境变量代理）。
- `11140` 按文案精确分野而非一律封号：命中真实账号风控限制时立即停手不换号，并按站点
  触发带退避的连坐暂停（上限受 `risk_control.restriction_hold_seconds` 约束）；模型限流
  与内容审核拦截保持模型级或请求级处理。未收到 `finish_reason` 或 `[DONE]` 就结束的流按
  `stream_truncated` 失败处理，不冷却凭证也不换号重放。
- 可选的云服务器端自动化默认关闭：为中国版与 WorkBuddy AI 个人账号定时执行每日签到，
  并为中国版个人账号执行任务中心自动接单/领奖和成长中心福利，支持失败退避、启动补跑
  以及与宿主共享单飞的 refresh token 轮换，由插件的多提供商控制台统一管理。详见
  [docs/AUTOMATION.md](docs/AUTOMATION.md)。

## MiniMax Code

MiniMax Code 使用 OAuth 2.0 设备码 + PKCE 流程（`mcode-public`、scope
`agent.default`、audience `agent-backend`）。两个卡片分别对应中国站与国际站账号：
`minimax-code`（`account.minimax.cn`，统一手机号登录）与 `minimax-code-global`
（`account.minimax.io`）。两者都保存 `"type": "minimax-code"`，并在 `region`
（`cn` / `global`）与 `oauth_provider` 中记录站点。

- Refresh token 只能使用一次。同一凭证的并发刷新会合并为一次换取，进程内还会短期记住已
  消费的 refresh token，避免宿主旧快照再次消费导致账号失效。
- 模型发现读取账号所属站点的 `GET /mavis/api/v1/models` 快照，遵循快照 TTL，过滤纯媒体
  模型；发现失败时回退到内置聊天模型目录（MiniMax M4、M3.1 Flash、M3、
  DeepSeek V4.1 Flash）。
- 对话通过 Anthropic Messages 网关 `POST /mavis/api/v1/llm/v1/messages` 执行，并携带
  MiniMax Code 需要的管理头（`Authorization: Bearer …`、`x-api-key: sk-xxx`、
  `X-Mavis-*`、`anthropic-version`）。执行器在 OpenAI 与 Anthropic 间双向转换，覆盖流式
  SSE、图片、工具调用、reasoning 与 usage。
- 配置位于 `minimax_code`：`max_concurrency`（默认 2）、`region`、可选 `base_url` 和
  `exclude_models`。M Plan 配额先解析个人工作区和分组，再读取账号会员信息中的套餐名、
  op 点数余额、Token Plan 档位、剩余 token 与到期时间，以及对应站点的 5 小时 / 7 天窗口；
  窗口接口失败时仍返回账号摘要与到期时间。不支持 token 计数和配额重置。

## SenseNova 公测免费 API

SenseNova 公测免费服务通过 [platform.sensenova.cn/docs](https://platform.sensenova.cn/docs)
控制台的 API Keys 页面创建密钥使用。它属于 API Key provider，不是 OAuth provider，因此
插件不会为它增加一张会误导用户的 OAuth 登录卡。

在 CPA 的认证目录中添加凭证文件（例如 `auths/sensenova-lab.json`）：

```json
{
  "type": "sensenova",
  "api_key": "sk-...",
  "label": "SenseNova Lab",
  "base_url": "https://token.sensenova.cn/v1"
}
```

`label`、`name`、`email`、`base_url` 均可选；导入时也接受 `access_token` 作为
`api_key` 的别名。`note`、`priority`、`proxy_url`、`headers` 等宿主管理字段会被保留。

也可以通过受认证管理接口 `POST /v0/management/plugins/omc-free-tier/sensenova/accounts`
保存密钥，JSON 字段为 `api_key`，可选 `label` 与 `base_url`；接口不会回显密钥。

插件通过 `GET /v1/models` 发现文本输出模型，过滤文生图模型和已知不可路由的 ID，再通过
`POST /v1/chat/completions` 执行对话。请求会把 `developer` 角色转为 `system`，
把 `max_completion_tokens` 转为 `max_tokens`，保留推理和工具参数，支持流式与非流式，
并把按 key 的 429 / 424 限流映射为带退避提示的 `rate_limited`。SenseNova 的积分余额目前
只在控制台展示，因此配额视图只标明套餐，不编造剩余比例。每个 key 的并发默认值为 1。

## ModelScope API-Inference

ModelScope API-Inference 使用控制台创建的访问令牌。它属于 API Key provider，不是 OAuth
provider，因此插件不会为它增加 OAuth 登录卡。

ModelScope 的模型发现需要 **CPA v8.0.70 或更新版本**：更早的宿主只按插件的 OAuth
`identifiers` 匹配 `model.for_auth` 与执行器绑定，因此 `modelscope` 凭证能加载但不会发布模型。

在 CPA 的认证目录中添加凭证文件（例如 `auths/modelscope-team.json`）：

```json
{
  "type": "modelscope",
  "api_key": "ms-...",
  "label": "ModelScope Team",
  "base_url": "https://api-inference.modelscope.cn/v1"
}
```

`label`、`name`、`email`、`base_url` 均可选；导入时也接受 `access_token` 作为
`api_key` 的别名。宿主管理字段会被保留。

也可以通过受认证管理接口
`POST /v0/management/plugins/omc-free-tier/modelscope/accounts` 保存令牌，JSON 字段为
`api_key`，可选 `label` 与 `base_url`；接口不会回显令牌。

插件通过 `GET /v1/models` 发现聊天模型，过滤已知非对话 ID，再通过
`POST /v1/chat/completions` 执行对话。它遵循与 SenseNova 相同的 OpenAI 兼容规则，将账号
限流映射为带退避提示的 `rate_limited`，并在配额视图中标注 ModelScope 免费套餐而不编造魔粒
余额。每个 key 的并发默认值为 1。

## OpenCode Zen Free

OpenCode Zen 免费层使用 OpenCode 的公共身份（`Bearer public`），没有个人账号或 API Key。
`opencode-zen-free` 卡片免密，首次轮询即返回凭证；重复登录会替换同一个公共凭证文件。

该实现遵循 OpenCode 2 的请求身份：从 OpenCode 更新接口获取的 `User-Agent`、
`x-opencode-client: cli`、`b3` / `traceparent` 追踪头、项目与会话 ID、`<env>` 块，以及
十二个核心工具占位。插件从 Zen 实时列表发现免费对话模型，排除已下线、SystemOne 和非 Chat
Completions 模型，在工具调用参数完整后才下发，并将共享每日额度 `FreeUsageLimitError`
映射到下一个 00:00 UTC 重置时间。实现移植自 MIT 许可的 `omc-opencode-zen-free` 项目，
协议来源记录在 [NOTICE.md](NOTICE.md)。
对话请求使用 Bun 形态的 TLS 指纹，优先 IPv6 且默认保持直连；只有凭证配置了显式
`proxy_url` 时才走代理。

## OpenCode Go

OpenCode Go 通过 `opencode-go` 凭证 provider 接入 Go / Go Plus / Go Teams 订阅。
`opencode-go` OAuth 卡片使用 OpenCode 设备码流程
（`/console/auth/device/code` 与 `/auth/device/token`），也可导入
`"type": "opencode-go"` 凭证，或在控制台点击 **填入 API Key** 直接粘贴 API Key；
`opencode-go-oauth` 与 OpenCode CLI 原生凭证格式会作为别名兼容。OAuth 的
Access token、refresh token 仅保存在 `StorageJSON` 中，同一凭证并发刷新会合并为单次
交换，且不会复制到 metadata。

API Key 账号通过
`POST /v0/management/plugins/omc-free-tier/opencode-go/accounts` 保存，JSON 字段为
`api_key` 与可选的 `label`。插件将其保存为私有 `"type": "opencode-go"` 凭证文件，
以 `Authorization: Bearer <api_key>` 调用上游，密钥不会回显或写入 metadata；重复提交同一
Key 会更新原凭证。API Key 凭证没有 refresh token，刷新时保持不变。

模型发现读取 `/inference/go/v1/models`，过滤决策/向量模型并保留每个聊天模型的原生协议。
执行时按实时 `api` 映射分别路由到 OpenAI Chat Completions、OpenAI Responses、
Anthropic Messages 或 Gemini `generateContent` / `streamGenerateContent`。插件对 CPA
仍声明 OpenAI 输入/输出协议，因此 Claude、Responses 和 Gemini 客户端由宿主完成协议
转换，插件负责在所选模型的原生协议与 OpenAI 之间转换。

额度查询调用 `/inference/go/v1/usage`，输出共享的 5 小时、每周和每月剩余比例及重置时间。
套餐标签来自已完成请求的 `usage.opencode.billing_source`，也可通过 `opencode_go.plan`
显式指定；未知套餐保持未命名，不做猜测。额度重置不可用（`501`）。

配置位于 `opencode_go`：`max_concurrency`（默认 2）、`session_id`（默认 `cpa-main`）、
`user_agent`（默认 `opencode/1.2.0`）、`base_url`、`console_url`、`plan`
（`auto` / `go` / `go-plus` / `go-teams`）和 `exclude_models`。两个端点均须使用
HTTPS。请将 `console_url` 设为控制台的最终地址。若凭证签发方与配置不符，请重新登录。

## Google AI Studio

Google AI Studio 支持内嵌了来自 MIT 许可项目
[`Akias86/cpa-plugin-aistudio2api`](https://github.com/Akias86/cpa-plugin-aistudio2api)
（上游为 `Mag1cFall/AIStudio2API`）的运行时，并沿用上游 provider key `aistudio2api`、
凭证格式和默认数据目录 `~/.aistudio2api`，从独立插件迁移的凭证可以直接复用。

- `aistudio2api` OAuth 卡片会在运行 CPA 的机器上启动独立的 Chrome / Edge / Brave
  登录窗口。本机没有浏览器时，也可在宿主凭证管理中导入 AI Studio 凭证 JSON
  （`"type": "aistudio2api"`，包含 `storage_state` cookie 或 `cookie_header`）。
- 内嵌运行时使用进程内 SpiderMonkey BotGuard WAA 引擎和浏览器身份栈，自行负责模型发现、
  上游协议转换与冷却处理。
- `-build` 代码助手模型默认关闭（`enable_assistant_models: false`），因为 Google 会对
  频繁使用此类模型的账号触发限制；仅建议在一次性测试账号中显式开启。
- 支持 Google 思考等级后缀、`-search` 别名，以及流式和非流式 OpenAI 对话补全。
- 配置位于 `aistudio2api`：`data_dir`（默认 `~/.aistudio2api`）、`proxy`、`warm_workers`、
  `max_active_workers`、`per_account_concurrency`、`enable_assistant_models`、
  `max_regenerations`、`search_model_aliases`、`hide_models` 与 `exclude_models`。上游选项如
  `waa_backend`、`model_aliases`、`allowed_mcp_hosts` 会原样传递。

## 安装

把 OMC 官方商店来源加入配置，并以新的插件标识启用：

```yaml
plugins:
  enabled: true
  dir: /path/to/plugins
  store-sources:
    - https://raw.githubusercontent.com/omc-community/omc-plugins/main/official.json
  configs:
    omc-free-tier:
      enabled: true
```

从插件商店安装 `omc-free-tier`，随后即可使用 WorkBuddy / WorkBuddy AI / MiniMax Code /
OpenCode Zen Free / OpenCode Go / Google AI Studio 的 OAuth 卡片，并按上文添加
SenseNova API Key 凭证文件。

## 图形化管理控制台

插件在 CPA 的插件页面侧边栏注册受认证的 **OMC Free Tier 控制台**
（`/v0/resource/plugins/omc-free-tier/automation`）。页面本身不含账号或凭证内容；
它会优先复用 CPA 管理面板保存在浏览器中的管理密钥，未保存时允许在当前标签页输入
一次，所有数据与操作都通过 CPA 受认证管理接口完成：

- **概览**：展示启用供应商数、有效凭证数、可用模型数和自动化状态；供应商卡片提供启停、
  凭证数、模型数与快捷入口；关注列表整合凭证、运行记录、上游劣化与插件本地风控暂停提示。
  运行观测面板展示近 5 分钟慢 TTFB / 5xx 劣化摘要、本地暂停（可一键解除）、模型 24h 窗口利用率、
  `/v3/config` 目录变更摘要与仅含元数据的最近请求（不含提示词/回复，自测流量不计入）。
- **供应商**：按供应商集中管理「凭证」和「配置」。凭证页支持 WorkBuddy、WorkBuddy AI、
  MiniMax Code 中国版/国际版、OpenCode Go 和 Google AI Studio 的 OAuth 添加流程，多次提交不同
  SenseNova API Key、ModelScope 访问令牌或 OpenCode Go API Key，以及凭证启停、刷新和删除；OpenCode Zen
  Free 免密凭证由 CPA 自身的插件卡片添加，控制台页没有对应按钮。配置页只显示当前
  供应商字段，并统一提供模型 ID / 名称的供应商标识开关。
- **模型**：支持供应商标签、搜索、启用状态以及推理、图片、上下文、停用原因和测试结果
  等多维筛选。复选框统一用于批量启用、停用、测试和仅保留，选择在筛选切换后仍保留，
  供应商标题支持三态全选，批量操作栏滚动时保持可用。每个模型行提供“仅保留”，一次点击
  即可启用该模型并停用同厂商其他已启用模型，不影响其他厂商、原本已停用的模型或供应商
  开关；也可在单一厂商内勾选模型后使用“仅保留所选”。每个模型开关及批量启用、停用、
  仅保留操作都会立即写入 `disabled_models` / `exclude_models` 并经 CPA 热重载生效，
  撤销操作同样立即持久化，无需再点保存确认。测试会按顺序尝试该供应商的全部可用凭证直到
  成功（单个凭证限流或套餐不含该模型不会误判模型不可用），通过
   `POST /v0/management/plugins/omc-free-tier/models/test` 发送一次 `max_tokens=16`
   的非流式小请求（总超时 45 秒），展示时延、回复预览、尝试凭证数和分类后的失败原因；
   只有全部已尝试凭证都明确判定模型不可用时才可一键停用，限流、鉴权、超时、网络和
  不确定错误不会误禁用。`ModelRateLimitCap` 付费变体带“付费变体”徽标并标明对应免费模型，
  绝不自动改道到付费模型；“查询繁忙度”按钮拉取只读中国版 `/v2/chat/busy` 徽标，不影响选号或冷却。
- **自动化**：状态摘要加「调度 / 托管账号 / 运行记录」三个子页，保留手动运行、账号详情、
  结果筛选与执行记录。

CPA 管理接口要求每次请求都携带 `Authorization: Bearer ...` 管理密钥，从同源管理面板
打开本页不会替代该请求头。从管理面板打开本页时，若面板已勾选“记住密码”，控制台会
自动复用其本地保存的密钥；否则页面会显示密钥输入卡片，手动输入的密钥仅保存在当前
标签页的 `sessionStorage`。公开资源页本身不包含账号或密钥，控制台也不会把管理密钥
写入日志。

控制台支持自动、浅色和深色主题，切换页面时保留未保存草稿，删除操作使用明确确认框，
并通过 `#/providers/sensenova/credentials`、`#/automation/accounts` 等客户端哈希路由
保留当前视图。

WorkBuddy、WorkBuddy AI、MiniMax Code、OpenCode Go、SenseNova、ModelScope 和 Google AI Studio 均支持
任意数量的账号或 Key；OpenCode Zen Free 只有一个共享免密凭证，重复添加会替换该凭证。
停用供应商或模型不会删除凭证和配置，只是停止向 CPA 发布对应模型并拒绝执行。

> 从 `omc-workbuddy-oauth` 升级时：插件、商店标识和配置键已改为 `omc-free-tier`。已有的
> `"type": "workbuddy"` 凭证文件仍然有效，只需把原 WorkBuddy 配置迁移到
> `plugins.configs.omc-free-tier` 下。

## 配置

顶层字段用于 WorkBuddy 与共享自动化，各厂商专属配置放在嵌套对象中：

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `site` | enum | `workbuddy` | 登录未指定入口时的 WorkBuddy 兜底版本：`workbuddy` 或 `workbuddy-ai` |
| `max_concurrency` | integer | `2` | WorkBuddy 中国版每凭证并发请求数（1–100） |
| `intl_max_concurrency` | integer | `1` | WorkBuddy AI 每凭证并发请求数（1–100） |
| `app_version` | string | `5.13.1` | WorkBuddy 中国版客户端在 `User-Agent` 中声明的桌面端版本 |
| `cli_version` | string | `2.185.0` | WorkBuddy 中国版客户端在 `User-Agent` 中声明的 CLI 版本 |
| `intl_app_version` | string | `5.12.5` | WorkBuddy AI 客户端在 `User-Agent` 中声明的桌面端版本 |
| `intl_cli_version` | string | `2.181.0` | WorkBuddy AI 客户端在 `User-Agent` 中声明的 CLI 版本 |
| `risk_control` | object | 关闭 | WorkBuddy RPM/TPM/请求抖动/全局并发准入限制（`enabled` 默认关闭，插件本地限制不会冷却凭证）及 `restriction_hold_seconds`（默认 `1800` 秒，设为 `0` 关闭跨账号 `11140` 站点连坐暂停） |
| `exclude_models` | array | `[]` | WorkBuddy 永不发布的模型 ID |
| `sanitize_fingerprints` | boolean | `true` | 清洗会触发 WorkBuddy `11128` 的已知 Claude Code、Codex 与 DeepSeek Harness 指纹模板 |
| `tool_markup_repair` | boolean | `false` | 可选开启将正文里泄漏的 DSML 工具调用标记还原为结构化 `tool_calls`，不覆盖真实工具调用 |
| `model_quota_skip_percent` | integer | `0` | 当凭证的 `usage.quota` 24h 窗口达到该百分比时本地停车到 `reset_at`（`0` 关闭，`1–100` 开启）；只回模型级 429，不罚整号 |
| `provider_model_prefix` | boolean | `true` | 给对外发布的模型 ID 和显示名加上供应商标识（如 `workbuddy-ai/glm-5.3`、`WorkBuddy AI · GLM-5.3`）；设为 `false` 可保留无前缀的旧 ID 与名称 |
| `disabled_providers` | array | `[]` | 在路由层停用的供应商实例：`workbuddy`、`workbuddy-ai`、`sensenova`、`modelscope`、`opencode-zen-free`、`opencode-go`、`minimax-code`、`aistudio2api` |
| `disabled_models` | array | `[]` | 在路由层停用的模型，格式为 `provider:model`，模型部分使用不带供应商前缀的原始目录 ID（例如 `sensenova:glm-5.3`，不受 `provider_model_prefix` 影响） |
| `automation` | object | 关闭 | WorkBuddy 签到 / 任务中心 / 成长中心自动化；见 [docs/AUTOMATION.md](docs/AUTOMATION.md) |
| `opencode_zen.max_concurrency` | integer | `2` | OpenCode Zen 每凭证并发请求数（1–100） |
| `opencode_zen.opencode_version` | string | `2.2.5` | `User-Agent` 中声明的最低 OpenCode 版本 |
| `opencode_zen.exclude_models` | array | `[]` | OpenCode Zen 永不发布的模型 ID |
| `opencode_go.max_concurrency` | integer | `2` | OpenCode Go 每凭证并发请求数（1–100） |
| `opencode_go.session_id` | string | `cpa-main` | 默认 `x-opencode-session` 请求头 |
| `opencode_go.user_agent` | string | `opencode/1.2.0` | 发往 OpenCode Go 的 `User-Agent` |
| `opencode_go.base_url` | string | `https://opencode.ai/inference/go` | OpenCode Go 推理 API 基址 |
| `opencode_go.console_url` | string | `https://opencode.ai/console` | OpenCode 控制台/OAuth 基址 |
| `opencode_go.plan` | enum | `auto` | 套餐标签：`auto`、`go`、`go-plus` 或 `go-teams` |
| `opencode_go.exclude_models` | array | `[]` | OpenCode Go 永不发布的模型 ID |
| `sensenova.max_concurrency` | integer | `1` | SenseNova 每凭证并发请求数（1–100） |
| `sensenova.base_url` | string | `https://token.sensenova.cn/v1` | SenseNova OpenAI 兼容 API 基址 |
| `sensenova.exclude_models` | array | `[]` | SenseNova 永不发布的模型 ID |
| `modelscope.max_concurrency` | integer | `1` | ModelScope 每凭证并发请求数（1–100） |
| `modelscope.base_url` | string | `https://api-inference.modelscope.cn/v1` | ModelScope OpenAI 兼容 API 基址 |
| `modelscope.exclude_models` | array | `[]` | ModelScope 永不发布的模型 ID |
| `minimax_code.max_concurrency` | integer | `2` | MiniMax Code 每凭证并发请求数（1–100） |
| `minimax_code.region` | enum | `cn` | 登录未指定入口时的 MiniMax Code 兜底站点：`cn` 或 `global` |
| `minimax_code.base_url` | string | 空 | 可选 MiniMax Code Gateway 基址覆盖 |
| `minimax_code.exclude_models` | array | `[]` | MiniMax Code 永不发布的模型 ID |
| `aistudio2api.data_dir` | string | `~/.aistudio2api` | AI Studio 私有会话缓存目录 |
| `aistudio2api.proxy` | string | 空 | 可选 AI Studio 默认 HTTP/SOCKS5 代理 |
| `aistudio2api.per_account_concurrency` | integer | `2` | 每个 AI Studio 账号的并发生成请求数（1–100） |
| `aistudio2api.warm_workers` | integer | `2` | BotGuard WAA 预热工作线程数（`0` 表示不预热） |
| `aistudio2api.max_active_workers` | integer | `5` | 最大活跃 BotGuard WAA 工作线程数 |
| `aistudio2api.enable_assistant_models` | boolean | `false` | 是否公开高风险 `-build` 代码助手模型 |
| `aistudio2api.exclude_models` | array | `[]` | AI Studio 永不发布的模型 ID |

WorkBuddy 会拒绝 `User-Agent` 不以 `WorkBuddy/<version>` 开头的对话（错误 `10085`），
因此其版本字段保持可配置。

## 公共资源与安全

公共插件资源都是被动 GET 字节：`logo.png`、`workbuddy.svg`、`codebuddy-color.svg`、
`zen.png`、`opencode-go.png`、`sensenova.png`、`minimax.png`、`aistudio.svg`、AI Studio 登录说明页
`aistudio-login`、可选的 `omc.json` 声明，以及多提供商控制台页面
（`automation`、`automation.css`、`automation.js`）。这些路由不能发起登录、读取认证目录、
调用宿主回调，也不会根据查询参数执行动作。

OAuth 发起、轮询和会话管理使用 CPA 原生受认证管理 API。自动化状态也只能通过受认证管理
路由访问。Token 与 API Key 不会写入日志、公共资源或状态响应。

## 开发

插件实现位于 [`go/`](go/)。Google AI Studio 会静态链接预构建的 SpiderMonkey 与 libwebp
库；Makefile 会下载当前宿主目标的依赖（`make aistudio-deps`），并在未指定编译器时自动使用
Zig 0.17.0 包装器。依赖就绪后，测试可离线运行：

```sh
make test
make vet
```

本机原生构建（需要 `CGO_ENABLED=1`、Go 1.27.4+，以及用于链接静态运行时的
Linux/macOS Zig 0.17.0 或 Windows LLVM-MinGW）：

```sh
make build
```

macOS 使用 `.dylib`，Windows 使用 `.dll`。`build/` 已被 git 忽略。

推送 `v*` 标签后，发布工作流会构建六个平台压缩包：

```text
omc-free-tier_<version>_linux_amd64.zip
omc-free-tier_<version>_linux_arm64.zip
omc-free-tier_<version>_darwin_amd64.zip
omc-free-tier_<version>_darwin_arm64.zip
omc-free-tier_<version>_windows_amd64.zip
omc-free-tier_<version>_windows_arm64.zip
checksums.txt
omc-free-tier.omc.json
```

每个压缩包根目录只包含名称正确的原生动态库；插件商店按 `checksums.txt` 校验。
`omc-free-tier.omc.json` 与插件内嵌并对外提供声明的字节完全一致。

提交规范、测试要求与生态开发标准见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 项目结构

```text
assets/logo.png             中性插件贴纸：插件在商店中的标识
assets/workbuddy.svg        WorkBuddy 标识
assets/codebuddy-color.svg  WorkBuddy AI 的 CodeBuddy 标识
assets/zen.png              OpenCode Zen 标识
assets/opencode-go.png      OpenCode Go 标识
assets/sensenova.png        SenseNova 标识
assets/minimax.png          MiniMax Code 标识
assets/aistudio.svg         Google AI Studio 标识
go/                         公共分发、WorkBuddy / SenseNova / MiniMax Code / AI Studio 实现及测试
go/internal/opencodezen/    OpenCode Zen 协议、发现、请求加工与测试
go/internal/opencodego/     OpenCode Go OAuth、模型路由、额度与协议兼容
go/third_party/aistudio2api/ 内嵌 Google AI Studio 运行时（MIT）
go/assets/                  内嵌资源、omc.json 与管理控制台界面
go/automation/              厂商无关的自动化引擎
docs/USAGE.md               安装、使用与故障排查
docs/AUTOMATION.md          WorkBuddy 自动化指南
```

Go 实现为独立代码，协议来源记录在 [NOTICE.md](NOTICE.md)。

## 许可证

[MIT](LICENSE)
