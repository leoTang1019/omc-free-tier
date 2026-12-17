# 自动签到、任务中心与免费服务自动化

插件内置一个厂商无关的自动化引擎（`go/automation/`），当前首先接入
WorkBuddy，并预留了后续添加其它厂商免费服务（例如 Qoder、Trae 等）的统一扩展点。
所有任务都在 CPA 进程内以纯服务端 HTTP 方式执行：不需要 WorkBuddy 桌面端、浏览器、
本地定时任务或本机凭据文件，因此可直接运行在 Linux 云服务器 / Docker 中。

> 自动化默认关闭，需要显式设置 `automation.enabled: true` 才会启动后台调度。

## 已内置的 WorkBuddy 任务

| 任务 ID | 默认时间（Asia/Shanghai） | 说明 |
| --- | --- | --- |
| `checkin` | `08:40,20:40` | 查询签到活动状态并领取当日积分；已签到 / `code=10001` 按幂等成功处理 |
| `tasks` | `09:10` | 拉取桌面端、小程序端与等级任务列表；自动接取 `not_accepted` 任务；领取已达标未领奖的任务（桌面端、小程序、等级任务） |
| `growth` | `09:40` | 领取 Buddy 旅行奖励并按需派出、新手礼包、补偿积分、次日断登补签、连登档位兑换、抽奖 |

说明：

- 中国版个人账号才会执行以上任务。`workbuddy-ai` 国际版与企业账号没有对应的个人
  签到/成长体系，会被记录为 `skipped`，不会向上游发无意义的 4xx 请求。
- 插件自动“接单 + 领取已完成奖励”，任务进度本身仍由真实使用驱动。项目不伪造
  对话、点击或活跃事件，以免触发上游风控或违反服务条款。需要推进的待办任务会显示在
  状态接口的 `details.pending` 中。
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
- **网络与代理**：使用 Go 标准 `http.Client`，自动遵循 `HTTP_PROXY` / `HTTPS_PROXY`
  / `NO_PROXY` 环境变量；请求超时受引擎上下文和单任务超时约束。
- **日志安全**：日志与状态接口不会输出 access token、refresh token 或请求头原文。

## 前端管理页面

插件在 CPA 的「插件页面」侧边栏注册了 **OMC Free Tier 控制台**
（资源路径 `/v0/resource/plugins/omc-free-tier/automation`，样式与脚本同源提供）。
控制台按多提供商组织为「概览 / 账号 / 模型 / 配置 / WorkBuddy 自动化」五个页签：

- **概览**：展示各供应商启用状态、账号数、模型数与自动化摘要；可直接启用或停用
  WorkBuddy、WorkBuddy AI、SenseNova、OpenCode Zen Free。
- **账号**：统一列出、启停、刷新和删除各供应商凭证；WorkBuddy / WorkBuddy AI 和
  OpenCode Zen Free 通过 OAuth 流程添加，SenseNova 支持多次提交不同 API Key 配置多个账号。
- **模型**：按供应商查看已知模型目录，逐个或整家供应商启用/停用模型；修改写入
  `disabled_models`（`provider:model`）或对应 `exclude_models`，经 CPA 热重载生效。
- **配置**：编辑 WorkBuddy 并发与版本、SenseNova 并发与 Base URL、OpenCode Zen 并发与版本，
  以及对外模型 ID / 名称的供应商标识开关（`provider_model_prefix`）。
- **WorkBuddy 自动化**：保留下述调度、手动运行、账号状态和执行记录功能。

自动化页签的具体内容：

- **概览**：调度运行状态、下次计划执行时间、托管账号数量、最近执行成功/跳过/失败统计。
- **任务与调度**：启停自动调度、设置时区、账号间隔、启动补跑，编辑 `checkin` / `tasks` /
  `growth` 的启用状态与每日时间，并可立即运行单个任务。
- **托管账号**：逐账号查看三类任务状态、摘要、下次运行时间与尝试次数；展开详情可查看
  待完成任务进度条、奖励、本轮动作、失败与告警；支持单账号全部运行或单账号单任务运行。
- **最近执行记录**：最近 30 条运行结果与积分变动。
- **鉴权**：页面本身不包含任何账号数据或密钥；所有数据通过 CPA 受认证管理接口读取/写入。
  页面会尝试复用管理面板已保存的管理密钥（`cli-proxy-auth` 混淆存储），未开启“记住密码”
  时在页内输入一次，仅保存在当前标签页 `sessionStorage`。
- **自动刷新**：页面每 20 秒静默刷新一次；有未保存的调度草稿时暂停刷新，避免覆盖编辑。
- **保存调度**：通过 CPA v8 配置接口更新本插件的 `automation` 节点并触发热重载。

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
        providers:
          workbuddy:
            enabled: true
            jobs:
              checkin:
                enabled: true
                at: "08:40,20:40"   # 支持逗号分隔或 YAML 列表
              tasks:
                enabled: true
                at: "09:10"
              growth:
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
