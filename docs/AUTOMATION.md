# 自动签到、任务中心与免费服务自动化

插件内置一个厂商无关的自动化引擎（`go/automation/`），当前首先接入
WorkBuddy，并预留了后续添加其它厂商免费服务（例如 Qoder、Trae 等）的统一扩展点。
所有任务都在 CPA 进程内以纯服务端 HTTP 方式执行：不需要 WorkBuddy 桌面端、浏览器、
本地定时任务或本机凭据文件，因此可直接运行在 Linux 云服务器 / Docker 中。

> 自动化默认关闭，需要显式设置 `automation.enabled: true` 才会启动后台调度。

## 已内置的 WorkBuddy 任务

| 任务 ID | 默认时间（Asia/Shanghai） | 说明 |
| --- | --- | --- |
| `checkin` | `08:40,20:40` | 查询签到活动状态并领取当日积分（中国版与 WorkBuddy AI 个人账号）；已签到 / 重复领取按幂等处理 |
| `tasks` | `09:10` | 拉取桌面端、小程序端与等级任务列表；自动接取 `not_accepted` 任务；领取已达标未领奖的任务（仅中国版个人账号） |
| `growth` | `09:40` | 领取 Buddy 旅行奖励并按需派出、新手礼包、补偿积分、次日断登补签、连登档位兑换、抽奖（仅中国版个人账号） |

说明：

- 中国版个人账号执行全部三项任务；`workbuddy-ai`（WorkBuddy AI 国际版）个人账号只执行
  `checkin` 每日签到。国际版请求按凭证 `domain` 路由到 `www.workbuddy.ai` 或
  `www.codebuddy.ai`，兼容非 `/v2` 状态接口回退、`credit_delayed` 延迟入账回执和中英文
  重复领取提示；活动未开放（含 `code=41000`）按 `skipped` 记录。
- `workbuddy-ai` 的 `tasks` / `growth` 以及所有企业账号的三项任务均直接记为 `skipped`，
  不会刷新 token 或向上游发送无意义的请求。
- 插件自动“接单 + 领取已完成奖励”，任务进度本身仍由真实使用驱动。项目不伪造
  对话、点击或活跃事件，以免触发上游风控或违反服务条款。需要推进的待办任务会显示在
  状态接口的 `details.pending` 中。
- **接单回读补登**：`accept` 接口返回 200 不代表上游一定落账。每批接单后任务引擎会回读一次
  该通道任务列表，对仍明确返回 `accept_status == "not_accepted"` 的任务自动补登一次
  （同一轮内每个任务最多补登一次）；补登次数单独计入 `details.retry_accepted`，`accepted`
  仍按去重后的任务数统计，不会重复计数。
- **可选签到连登管家（`automation.streak_redeem_on_checkin`，默认 `false`）**：开启后，中国版
  个人账号在签到完成后（包括“今日已签到”幂等分支）顺带执行连登档位兑换与抽完已有抽奖次数，
  只领取已解锁权益、不伪造任何活跃。结果写入 `details.streak_redeemed` / `lottery_draws` /
  `streak_actions`，积分累加进 `result.credits`；子步骤失败只记录 `streak_warnings`，不会把
  已完成的签到判为失败。国际版与企业账号始终不执行该旁路；它也不替代 `growth` 任务中的
  旅行、礼包、补签等步骤。
- 所有写操作按幂等语义处理：重复运行不会重复领奖；出现业务拒绝（如“已签到”、
  “already_claimed”）不会当作凭证失败。
- `tasks` 会自动处理小程序专属任务：列表 / 接单使用 `X-Client-Platform: miniprogram`，
  领奖先尝试聊天域端点，必要时回退到 Web 成长中心端点。
- 对于无法仅靠“接单 + 领奖”推进的厂商专属任务，可在
  `go/workbuddy_tasks.go` 中通过 `registerWBTaskCompletion(taskCode, fn)` 注册任务动作
  钩子：动作执行后引擎会重新回读任务列表，并自动领取新完成的奖励。默认不内置任何
  伪造事件的动作，保持行为透明、可审计。

## 云服务器运行要点

- **凭证来源**：后台调度通过 CPA 宿主回调 `host.auth.list` / `host.auth.get` 读取
  `type=workbuddy` 的凭证；如果宿主尚未就绪，会回退扫描 CPA 的 auth 目录。
- **轮换式 refresh token**：刷新复用插件现有的 `renewToken()` 单飞锁，与前台
  `auth.refresh` 共享同一把并发锁；刷新前会重新读取宿主中的最新凭证，刷新成功后通过
  `host.auth.save` 原子回写，并保留 `note`、`priority`、`proxy_url` 等宿主管理字段。
  宿主不可用时回退为 0600 原子写入 auth 目录。
- **状态持久化**：运行记录写入 `<authDir>/automation/automation-state.json`
  （目录 0700、文件 0600），可用 `automation.state_dir` 覆盖。重启后会恢复上次成功日、
  重试时间与最近一次结果。
- **时区**：默认 `Asia/Shanghai`，通过内嵌 `time/tzdata` 解析，不依赖云主机是否安装
  tzdata。`at` 按配置时区计算。
- **补偿与重试**：`run_on_start: true` 时，进程在计划时间之后启动会补跑当天尚未执行的
  任务；失败按 `MaxAttempts` 和退避（15m / 1h / 4h）重试；同账号所有任务串行执行，
  账号间有 `account_delay` 限速。
- **网络与代理**：凭证配置了 `proxy_url`（`http`、`https`、`socks5` 或 `socks5h`，可写
  `"direct"` / `"none"` 强制直连）时，自动化的任务请求与 token 刷新统一走该凭证的代理
  传输（与前台聊天、刷新同一出口）；未配置 `proxy_url` 时使用引擎的 Go 标准
  `http.Client`，自动遵循 `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY` 环境变量。请求超时
  受引擎上下文和单任务超时约束，代理连接失败不会把账号判定为限流。
- **日志安全**：日志与状态接口不会输出 access token、refresh token 或请求头原文。

## 前端管理页面

插件在 CPA 的「插件页面」侧边栏注册了 **OMC Free Tier 控制台**
（资源路径 `/v0/resource/plugins/omc-free-tier/automation`，样式与脚本同源提供）。
控制台采用「概览 / 供应商 / 模型 / 自动化」四个主区域，支持自动、浅色和深色主题：

- **概览**：展示启用供应商、有效凭证、可用模型和自动化状态；供应商卡片提供启停、
  凭证数、模型数及快捷入口，仅根据现有凭证状态和自动化记录显示需要关注的事项。
- **供应商**：按供应商集中管理凭证与配置。凭证页提供 OAuth、API Key、访问令牌或免密
  凭证的添加入口及启停、刷新、删除操作，MiniMax Code 可选择中国版或国际版；配置页只显示
  当前供应商字段，并包含一次性的全局模型标识开关（`provider_model_prefix`）。
- **模型**：按供应商、状态、能力、上下文、停用原因和测试结果筛选模型；可全选当前结果、
  顺序批量测试并停止，只有全部已尝试凭证都明确返回模型不可用时才可一键标记停用。模型
  开关与批量启停、仅保留操作立即写入 `disabled_models`（`provider:model`）或对应
  `exclude_models`，经 CPA 热重载实时生效，撤销同样立即持久化；测试会按顺序尝试供应商
  全部可用凭证，单个凭证限流或套餐受限不会误判模型不可用。
- **自动化**：保留调度、手动运行、托管账号和执行记录，并以「调度 / 托管账号 / 运行记录」
  三个子页组织；运行记录可按结果筛选。

页面使用哈希地址保留当前位置（例如 `#/providers/sensenova/credentials` 或
`#/automation/accounts`），浏览器前进后退可恢复上下文。切换页面不会丢失未保存草稿，
删除凭证使用明确确认框。自动化区域的具体内容：

- **状态摘要**：调度运行状态、下次计划执行时间、托管账号数量、最近执行成功/跳过/失败统计。
- **任务与调度**：启停自动调度、设置时区、账号间隔、启动补跑，编辑 `checkin` / `tasks` /
  `growth` 的启用状态与每日时间，并可立即运行单个任务。
- **托管账号**：逐账号查看三类任务状态、摘要、下次运行时间与尝试次数；展开详情可查看
  待完成任务进度条、奖励、本轮动作、失败与告警；支持单账号全部运行或单账号单任务运行。
- **最近执行记录**：最近 30 条运行结果与积分变动。
- **鉴权**：页面本身不包含任何账号数据或密钥；所有数据通过 CPA 受认证管理接口读取/写入。
  页面优先复用 CPA 管理面板已保存的管理密钥（`cli-proxy-auth` 混淆存储），并以
  `Authorization: Bearer ...` 请求管理接口；未保存时在当前标签页输入一次，仅保存在
  `sessionStorage`。CPA 管理接口不会因页面同源而免除认证，因此未授权时页面会显示
  密钥输入卡片并提示重新登录或输入有效管理密钥。
- **自动刷新**：页面每 20 秒静默刷新一次；有未保存的调度草稿时暂停刷新，避免覆盖编辑。
- **保存调度**：通过 CPA v8 配置接口更新本插件的 `automation` 节点并触发热重载。
- **主题与密钥**：外观偏好保存在浏览器本地；退出当前页面密钥会清除本页会话状态，但不会
  修改 CPA 管理面板中另行保存的“记住密码”。

## 配置

在 CPA 的 `plugins.configs.omc-free-tier` 下增加 `automation`：

```yaml
plugins:
  configs:
    omc-free-tier:
      enabled: true
      automation:
        enabled: true
        timezone: Asia/Shanghai
        run_on_start: true
        account_delay: 2s
        state_dir: ""            # 留空则使用 <authDir>/automation
        streak_redeem_on_checkin: false   # 签到后顺带兑换连登档位并抽奖（仅中国个人号）
        providers:
          workbuddy:
            enabled: true
            jobs:
              checkin:            # 中国版与 WorkBuddy AI 个人账号
                enabled: true
                at: "08:40,20:40"   # 支持逗号分隔或 YAML 列表
              tasks:              # 仅中国版个人账号
                enabled: true
                at: "09:10"
              growth:             # 仅中国版个人账号
                enabled: true
                at: "09:40"
```

字段说明：

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `automation.enabled` | bool | `false` | 自动化总开关；关闭时仍可通过管理 API 手动触发 |
| `automation.timezone` | string | `Asia/Shanghai` | IANA 时区名，决定 `at` 的本地时间 |
| `automation.run_on_start` | bool | `true` | 启动时补跑当天已过时间点且未成功执行的任务 |
| `automation.account_delay` | duration | `2s` | 相邻账号之间的等待，范围 `0s`–`1m` |
| `automation.state_dir` | string | `""` | 状态目录；留空使用 `<authDir>/automation` |
| `automation.streak_redeem_on_checkin` | bool | `false` | 中国版个人账号签到后顺带执行连登档位兑换与抽奖（幂等领奖） |
| `automation.providers.<id>.enabled` | bool | `true` | 是否启用某个厂商适配器 |
| `automation.providers.<id>.jobs.<job>.enabled` | bool | `true` | 是否启用某个任务 |
| `...jobs.<job>.at` | string / list | 各任务默认值 | 每天的执行时间点（`HH:MM`），可多个 |
| `...jobs.<job>.interval` | duration | 空 | 固定间隔模式（如 `6h`），设置后优先于 `at` |

也可以只覆盖单个任务，未写出的字段会保留内置默认值。例如只关闭任务中心：

```yaml
automation:
  enabled: true
  providers:
    workbuddy:
      jobs:
        tasks:
          enabled: false
```

## 管理 API

以下路由注册在 CPA 的受认证 Management API 下，调用时需要 CPA 的管理密钥
（`Authorization: Bearer <management-key>`），不会通过公开资源路由暴露运行状态。

### 查询状态

```http
GET /v0/management/plugins/omc-free-tier/automation
```

返回示例（敏感字段已省略）：

```json
{
  "enabled": true,
  "loop_running": true,
  "timezone": "Asia/Shanghai",
  "state_dir": "/app/data/auth/automation",
  "providers": [
    {
      "id": "workbuddy",
      "name": "WorkBuddy",
      "enabled": true,
      "jobs": [
        {"id": "checkin", "schedule": "08:40,20:40", "enabled": true, "next_run": "2026-12-16T20:40:00+08:00"},
        {"id": "tasks", "schedule": "09:10", "enabled": true, "next_run": "2026-12-17T09:10:00+08:00"},
        {"id": "growth", "schedule": "09:40", "enabled": true, "next_run": "2026-12-17T09:40:00+08:00"}
      ]
    }
  ],
  "accounts": [
    {
      "provider": "workbuddy",
      "auth_id": "workbuddy-xxxx.json",
      "label": "Ada",
      "disabled": false,
      "jobs": {
        "checkin": {
          "schedule": "08:40,20:40",
          "next_run": "2026-12-16T20:40:00+08:00",
          "last": {
            "status": "ok",
            "summary": "签到成功 +100 积分（连续 3 天）",
            "details": {"credits_gained": 100, "streak_days": 3}
          }
        }
      }
    }
  ]
}
```

### 手动触发

```http
POST /v0/management/plugins/omc-free-tier/automation/run
Content-Type: application/json

{
  "provider": "workbuddy",
  "job": "checkin",
  "account": "Ada",
  "include_disabled": false
}
```

- 所有字段都可省略：省略 `provider` / `job` 会运行所有已启用任务；省略 `account`
  会运行所有匹配账号。
- `account` 可按 label、auth id、auth index 或名称做不区分大小写的匹配。
- 指定 `job` 时允许手动执行已在配置中关闭的任务；指定 `account` 时默认允许对单个
  账号（包括宿主标记为 disabled 的账号）排障。
- 返回 `{"ok": true, "count": 1, "failed": 0, "results": [...]}`；单账号结果与状态接口中的
  `last` 结构一致。
- 手动触发与定时调度共用同账号互斥锁，不会并发修改同一份凭证或重复领奖。

## 扩展新厂商服务

自动化引擎和厂商实现完全解耦。新增一个厂商只需要一个实现
`automation.Provider` 的文件，并在 `go/automation_bridge.go` 的
`newAutomationEngineLocked()` 中注册：

```go
type freeServiceProvider struct{}

func (p *freeServiceProvider) ID() string                { return "qoder" }
func (p *freeServiceProvider) Name() string              { return "Qoder" }
func (p *freeServiceProvider) CredentialTypes() []string { return []string{"qoder"} }

func (p *freeServiceProvider) Jobs() []automation.JobSpec {
    return []automation.JobSpec{{
        ID:           "daily",
        Name:         "每日领取",
        Description:  "领取每日免费额度",
        DefaultAt:    []string{"08:30"},
        OncePerDay:   true,
        MaxAttempts:  3,
        Timeout:      60 * time.Second,
    }}
}

func (p *freeServiceProvider) Run(ctx context.Context, job automation.JobSpec, env *automation.Env) (automation.Result, error) {
    // env.Credential.Raw 是宿主提供的该厂商凭证 JSON。
    // env.HTTP 是共享 HTTP 客户端（支持代理与超时）。
    // 需要刷新 token 时调用 env.Reload() 取最新凭证，再 env.Save(updated)。
    return automation.Result{
        Status:  automation.StatusOK,
        Summary: "领取成功",
        Credits: 100,
        Details: map[string]any{"provider": "qoder"},
    }, nil
}
```

注册：

```go
engine, err := automation.NewEngine(automationCredentialSource, []automation.Provider{
    &workbuddyAutomationProvider{},
    &freeServiceProvider{},
}, opts)
```

然后在配置中即可直接使用通用的 `providers.<id>` / `jobs.<job>` 配置结构：

```yaml
automation:
  enabled: true
  providers:
    qoder:
      enabled: true
      jobs:
        daily:
          at: "08:30"
```

扩展约定：

1. `CredentialTypes()` 返回的标识会与宿主 auth 条目的 `type` / `provider` 匹配，
   因此现有 `host.auth.list/get/save` 桥接器无需修改即可支持新厂商。
2. `Run()` 返回的 `Result.Details` 必须是可 JSON 序列化的无密数据（任务列表、积分、
   错误摘要等），会持久化并展示在管理 API / 状态中。
3. 写操作必须幂等；业务上的“已领取 / 已完成”应返回 `StatusSkipped` 或成功，不要返回
   `StatusFailed`，否则会触发无意义重试。
4. 新调度规则由引擎统一处理（时区、补跑、重试退避、单账号串行、状态持久化），
   Provider 内不需要再起定时器或自己保存调度状态。
5. 在 `go/automation/automation_test.go` 和对应 Provider 测试中注入假 HTTP Transport
   与假凭证源即可离线测试，不依赖真实网络或真实账号。

## 合规与安全边界

- 仅用于操作使用者本人已授权的账号；请勿用于账号池售卖、绕过配额或滥用上游服务。
- 不伪造行为事件、不绕过验证码/风控；仅调用账号正常前端/客户端会调用的业务接口。
- 调度状态与凭证文件均保持私有权限；不要把包含真实 token 的 auth 文件提交到版本库。
- WorkBuddy 上游接口可能随版本变化；任务失败会记录在状态中并自动退避重试，
  不会影响 OAuth、模型代理与配额等核心功能。

## 参考项目

协议行为参考了以下 MIT 开源项目（独立实现，未复制代码，详见 `NOTICE.md`）：

- <https://github.com/88lin/workbuddy-auto-signin>
- <https://github.com/L0NE-6/WorkBuddy-Daily>
- <https://github.com/linguo2625469/workbuddy2api-panel>
- <https://github.com/Nick-Job/workbuddy-checkin>
