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
  Multi-provider free-tier AI plugin for Oh-My-CPA, compatible with
  <a href="https://github.com/router-for-me/CLIProxyAPI">CLIProxyAPI</a>:
  WorkBuddy, WorkBuddy AI, MiniMax Code, SenseNova, ModelScope, OpenCode Zen Free, OpenCode Go and Google AI Studio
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

OMC Free Tier is a single native CLIProxyAPI plugin that brings several free and
subscription AI services into one provider bundle. It combines WorkBuddy,
WorkBuddy AI, MiniMax Code and Google AI Studio OAuth, the SenseNova public-beta
free API, OpenCode Zen's keyless free models and the OpenCode Go subscription,
with
model discovery, OpenAI-compatible chat execution, normalized quota metadata and
optional WorkBuddy server-side automation. No separate process or desktop client
is required.

The plugin is part of the [Oh-My-CPA](https://github.com/WizisCool/oh-my-cpa)
ecosystem. The plugin/store/library identifier is `omc-free-tier`; each upstream
service keeps its own CPA credential provider key.

## Providers

| Service | CPA credential key | How to add an account | Upstream |
| --- | --- | --- | --- |
| WorkBuddy (China) | `workbuddy` | OAuth card `workbuddy` | `https://copilot.tencent.com` |
| WorkBuddy AI (international) | `workbuddy` | OAuth card `workbuddy-ai` | `https://www.workbuddy.ai` |
| MiniMax Code (China) | `minimax-code` | OAuth card `minimax-code` (device code) | `https://agent.minimax.cn` |
| MiniMax Code (Global) | `minimax-code` | OAuth card `minimax-code-global` (device code) | `https://agent.minimax.io` |
| SenseNova (public beta) | `sensenova` | API-key auth file (`"type": "sensenova"`) | `https://token.sensenova.cn/v1` |
| ModelScope API-Inference | `modelscope` | API-key auth file (`"type": "modelscope"`) | `https://api-inference.modelscope.cn/v1` |
| OpenCode Zen Free | `opencode-zen-free` | Keyless card `opencode-zen-free` (first poll completes) | `https://opencode.ai/inference/openai/v1` |
| OpenCode Go | `opencode-go` | OAuth card `opencode-go` (device code), console API-key form or credential JSON | `https://opencode.ai/inference/go` |
| Google AI Studio | `aistudio2api` | OAuth card `aistudio2api` (local browser) or AI Studio credential JSON | `https://aistudio.google.com` |

All providers flow through the same plugin backend while keeping separate
credentials, model lists, concurrency controls and quota boundaries.

By default the plugin qualifies every advertised model with its provider
instance. Model IDs become `workbuddy/<id>`, `workbuddy-ai/<id>`,
`minimax-code/<id>`, `sensenova/<id>`, `modelscope/<id>`, `opencode-zen-free/<id>`,
`opencode-go/<id>` or `aistudio2api/<id>`, and display names start with the provider label, for
example `SenseNova · GLM-5.3`, `ModelScope · GLM-5.2`, `WorkBuddy AI · GLM-5.3` or
`Google AI Studio · Gemini 4 Argon`.
Codex and other model pickers can therefore tell apart the same upstream model
offered by different providers and route each selection to that provider. The
executors remove the provider tag before upstream lookup, so the upstream
catalogue key is still sent unchanged. Set `provider_model_prefix: false` to
keep the original unprefixed IDs and display names.

## WorkBuddy and WorkBuddy AI

WorkBuddy ships as two builds with separate accounts and hosts. Both persist the
same credential shape (`"type": "workbuddy"`) and record the issuing build in
`site` and `oauth_provider`.

- One OAuth entry per build: `workbuddy` for China, `workbuddy-ai` for
  international.
- Browser sign-in uses WorkBuddy's own desktop flow; no local callback listener or
  manual callback URL is needed.
- Token refresh spends each rotating refresh token once per credential; enterprise
  accounts send `X-Enterprise-Id` and `X-Tenant-Id` on every request.
- Model lists come from the build's `/v3/config`, with a shipped fallback when the
  config cannot be read. CPA routing IDs are lowercase; the upstream model key is
  sent unchanged.
- OpenAI chat completions support streaming, buffered non-streaming, tool calls,
  reasoning content, images and usage. Requests are shaped for WorkBuddy:
  `max_tokens`, `system`, the default system message, `reasoning`, and the model's
  default reasoning effort when the client names none. Unsupported explicit
  efforts map to the nearest supported positive level (ties prefer model default).
  Outgoing message shapes, tool JSON Schemas and tool/result pairing are
  pre-normalized before send to avoid `11101`/`11129`/`11133`/`11148`; non-chat
  models are filtered from discovery. Inline `<think:SUF>` leakage into content
  is lifted to reasoning; `tool_markup_repair: true` additionally opts into
  converting leaked DSML tool markup into structured `tool_calls`.
- On hosts with [executor measurements](docs/USAGE.md#execution-details), the
  upstream-reported per-request credits are included in usage events.
- Quota is normalized into plan credits, extra credits, account total and prepaid
  balance, with reset timing from the package meter.
- A model WorkBuddy refuses as unavailable on the account's plan is hidden from
  that credential for twelve hours.
- A credential's `proxy_url` (`http`, `https`, `socks5`, `socks5h`, or `direct`/
  `none` to bypass proxies) applies uniformly to chat, model discovery, quota
  reads, token refresh and WorkBuddy automation; accounts without one keep CPA's
  host HTTP transport (and standard environment proxy handling in automation).
- `11140` responses are classified by message rather than treated as blanket
  terminal bans: confirmed account restrictions stop rotation immediately and
  arm a per-build wave hold with backoff (`risk_control.restriction_hold_seconds`
  cap), while model throttles and content-review blocks stay model/request
  scoped. Streams ending before `finish_reason` or `[DONE]` fail as
  `stream_truncated` without cooling the credential or replaying on another one.
- Optional server-side automation (off by default) runs scheduled check-in
  (China and WorkBuddy AI personal accounts), task-center acceptance/claiming and
  growth-center rewards (China personal accounts) with backoff, startup catch-up
  and shared single-flight refresh rotation. It is managed from the plugin's
  multi-provider console; see [docs/AUTOMATION.md](docs/AUTOMATION.md).

## MiniMax Code

MiniMax Code uses an OAuth 2.0 device-code flow with PKCE (`mcode-public`,
scope `agent.default`, audience `agent-backend`). Two cards cover the two account
regions: `minimax-code` for China (`account.minimax.cn`, unified mobile-number
login) and
`minimax-code-global` for international accounts (`account.minimax.io`). Both
persist `"type": "minimax-code"` with `region` (`cn` or `global`) and
`oauth_provider`.

- Refresh tokens are single-use. Concurrent refreshes for one credential share
  one exchange, and the process keeps a short spent-token replay cache so a stale
  host snapshot cannot spend an already rotated refresh token again.
- Model discovery reads the account's `GET /mavis/api/v1/models` snapshot from
  the region's `agent.minimax.*` gateway, honors the snapshot TTL, filters
  media-only models, and falls back to a shipped chat catalogue (MiniMax M4,
  M3.1 Flash, M3, DeepSeek V4.1 Flash) when discovery is unavailable.
- Chat runs on the Anthropic Messages gateway at
  `POST /mavis/api/v1/llm/v1/messages` with MiniMax Code's managed headers
  (`Authorization: Bearer …`, `x-api-key: sk-xxx`, `X-Mavis-*`,
  `anthropic-version`). The executor translates OpenAI chat requests and
  responses both ways, including streaming SSE, images, tool calls, reasoning
  content and usage.
- Configuration lives under `minimax_code`: `max_concurrency` (default 2),
  `region`, optional `base_url`, and `exclude_models`. M Plan quota first
  resolves the personal workspace and group, then reads account membership for
  the plan name, op-credit balance, Token Plan tier, remaining tokens and expiry
  alongside the region's 5-hour and 7-day windows. If the window endpoint fails,
  the account summary and expiry are still returned. Token counting and quota
  reset are not supported.

## SenseNova free public beta

SenseNova's free public beta is available through an API key created at
[platform.sensenova.cn/docs](https://platform.sensenova.cn/docs) → Console → API
Keys. It is an API-key provider, not an OAuth provider, so it does not add a
misleading OAuth login card.

Add a credential file to CPA's auth directory:

```json
{
  "type": "sensenova",
  "api_key": "sk-...",
  "label": "SenseNova Lab",
  "base_url": "https://token.sensenova.cn/v1"
}
```

`label`, `name`, `email` and `base_url` are optional; `access_token` is accepted
as an import alias for `api_key`. Host-managed auth fields such as `note`,
`priority`, `proxy_url` and `headers` are preserved.

The same key can be saved through the authenticated endpoint
`POST /v0/management/plugins/omc-free-tier/sensenova/accounts` with JSON fields
`api_key`, optional `label` and optional `base_url`; the key is never echoed back.

The plugin discovers text-output models from `GET /v1/models`, filters
image-generation and known unroutable IDs, and serves chat completions through
`POST /v1/chat/completions`. It normalizes `developer` roles to `system` and
`max_completion_tokens` to `max_tokens`, forwards reasoning and tool parameters,
supports streaming and buffered non-streaming, and maps per-key 429/424 limits to
retry hints. SenseNova point balances are console-only, so the quota view names
the plan without inventing remaining fractions. Per-key concurrency defaults to 1.

## ModelScope API-Inference

ModelScope's API-Inference service uses an access token from the ModelScope
console. It is an API-key provider, not an OAuth provider, so it does not add an
OAuth login card.

ModelScope model discovery requires **CPA v8.0.70 or later**: earlier hosts only
match the plugin's OAuth identifiers for per-auth `model.for_auth` discovery and
executor binding, so the `modelscope` credential loads without publishing models.

Add a credential file to CPA's auth directory:

```json
{
  "type": "modelscope",
  "api_key": "ms-...",
  "label": "ModelScope Team",
  "base_url": "https://api-inference.modelscope.cn/v1"
}
```

`label`, `name`, `email` and `base_url` are optional; `access_token` is accepted
as an import alias for `api_key`. Host-managed auth fields are preserved.

The authenticated endpoint
`POST /v0/management/plugins/omc-free-tier/modelscope/accounts` can save the
token with JSON fields `api_key`, optional `label` and optional `base_url`; the
token is never echoed back.

The plugin discovers chat models from `GET /v1/models`, filters known non-chat
IDs, and serves chat completions through `POST /v1/chat/completions`. It follows
the same OpenAI compatibility rules as SenseNova, maps account limits to
`rate_limited` with retry hints, and reports the ModelScope free plan without
inventing Magicube balances. Per-key concurrency defaults to 1.

## OpenCode Zen Free

OpenCode Zen's free tier uses OpenCode's public key (`Bearer public`); there is no
personal account or API key for the free models. The `opencode-zen-free` card is
keyless and completes on its first poll. Signing in again replaces the single
public credential file.

The port follows OpenCode 2's request identity: `User-Agent` with the current
OpenCode release discovered from its updater, `x-opencode-client: cli`, the
`b3` / `traceparent` trace pair, project and session IDs, the `<env>` block, and
the twelve core tool stand-ins. It discovers free chat models from Zen's live list,
excludes retired/SystemOne and non-chat protocols, holds tool calls until their
arguments are complete, and maps a shared daily `FreeUsageLimitError` to the next
00:00 UTC reset. The implementation is ported from the MIT-licensed
`omc-opencode-zen-free` project; see [NOTICE.md](NOTICE.md).
Chat requests use a Bun-shaped TLS fingerprint, prefer IPv6, and stay direct
unless the credential has an explicit `proxy_url`.

## OpenCode Go

OpenCode Go adds paid Go / Go Plus / Go Teams subscriptions through the
`opencode-go` provider key. The `opencode-go` OAuth card uses OpenCode's device
flow (`/console/auth/device/code` and `/auth/device/token`); credentials can also
be added by pasting an API key in the console's **填入 API Key** form, or imported
as `"type": "opencode-go"` (`opencode-go-oauth` and native OpenCode CLI
credential JSON are accepted aliases). OAuth access and refresh tokens are kept
in `StorageJSON`, refreshed with a single-flight exchange per credential, and
never copied into metadata.

API-key accounts are saved through
`POST /v0/management/plugins/omc-free-tier/opencode-go/accounts` with JSON
fields `api_key` and optional `label`. The plugin stores them as private
`"type": "opencode-go"` auth files with `api_key` and `label`, sends the key as
`Authorization: Bearer <api_key>`, and never echoes it back or copies it into
metadata. Re-submitting the same key updates the same file. API-key credentials
have no refresh token, so refresh leaves them unchanged.

Model discovery reads `/inference/go/v1/models`, excludes decision/embedding
entries, and retains each chat model's native protocol. Execution routes each
model to OpenAI Chat Completions, OpenAI Responses, Anthropic Messages, or
Gemini `generateContent` / `streamGenerateContent` according to the live API
map. The plugin still declares OpenAI input/output to CPA, so Claude, Responses
and Gemini clients are translated by the host, while the provider translates to
the selected upstream wire protocol and back to OpenAI for the host.

Quota fetches `/inference/go/v1/usage` and reports the shared 5-hour, weekly and
monthly remaining fractions with reset timestamps. The subscription label is
inferred from `usage.opencode.billing_source` observed on completed requests, or
can be set explicitly with `opencode_go.plan`; unknown plans are left unnamed
rather than guessed. Quota reset is not supported (`501`).

Configuration lives under `opencode_go`: `max_concurrency` (default 2),
`session_id` (default `cpa-main`), `user_agent` (default `opencode/1.2.0`),
`base_url`, `console_url`, `plan` (`auto`, `go`, `go-plus`, `go-teams`), and
`exclude_models`. Both endpoints require HTTPS. Set `console_url` to the final
console endpoint and sign in again if the credential's issuer no longer matches.

## Google AI Studio

Google AI Studio support embeds the MIT-licensed runtime from
[`Akias86/cpa-plugin-aistudio2api`](https://github.com/Akias86/cpa-plugin-aistudio2api)
(upstream `Mag1cFall/AIStudio2API`). It keeps the upstream provider key
`aistudio2api`, credential format and default data directory `~/.aistudio2api`, so
credentials copied from the standalone plugin keep working.

- The `aistudio2api` OAuth card starts the upstream isolated Chrome/Edge/Brave
  sign-in flow on the machine running CPA. When no local browser is available,
  import an AI Studio credential JSON (`"type": "aistudio2api"` with a
  `storage_state` cookie jar or `cookie_header`) through the host credential
  manager.
- The embedded runtime uses the in-process SpiderMonkey BotGuard WAA engine and
  browser identity stack; it owns model discovery, upstream protocol translation
  and cooldown handling.
- `-build` code-assistant models are disabled by default
  (`enable_assistant_models: false`) because Google restricts accounts that use
  them heavily. Enable them only on disposable test accounts.
- Google thinking-level suffixes and `-search` aliases are advertised; OpenAI
  chat completions are supported for streaming and non-streaming requests.
- Settings live under `aistudio2api`: `data_dir` (default `~/.aistudio2api`),
  `proxy`, `warm_workers`, `max_active_workers`, `per_account_concurrency`,
  `enable_assistant_models`, `max_regenerations`, `search_model_aliases`,
  `hide_models` and `exclude_models`. Upstream options such as `waa_backend`,
  `model_aliases` and `allowed_mcp_hosts` are passed through unchanged.

## Installation

Add the official OMC store source and enable the plugin under its identifier:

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

Install `omc-free-tier` from the plugin store, then use the WorkBuddy / WorkBuddy
AI / MiniMax Code / OpenCode Zen Free / OpenCode Go / Google AI Studio OAuth cards and add
SenseNova API-key auth files as above.

## Management console

The plugin registers an authenticated **OMC Free Tier 控制台** page in CPA's plugin
pages sidebar (`/v0/resource/plugins/omc-free-tier/automation`). The page contains no
embedded accounts or secrets; it authenticates CPA's management APIs with the management
key saved by the management panel or entered for the current browser session, and
provides:

- **Overview** — enabled-provider, valid-credential, available-model and automation
  summaries, provider cards with enable/disable switches and drill-down actions,
  and an attention list derived from credential, run, degradation and local
  restriction-hold status. A WorkBuddy observability panel shows the 5-minute
  slow-TTFB / 5xx degradation summary, active local holds (with manual release),
  model 24h window utilization, `/v3/config` change digest and recent metadata-only
  request metrics (self-tests and prompts/replies excluded).
- **Providers** — one provider workspace with Credentials and Configuration panes.
  Credentials covers OAuth sign-in for WorkBuddy, WorkBuddy AI, MiniMax Code
  China/Global, OpenCode Go and Google AI Studio, API-key/token forms for multiple
  SenseNova, ModelScope and OpenCode Go credentials, and enable/disable, refresh
  and delete actions.
  The OpenCode Zen Free keyless credential comes from CPA's own plugin card and
  has no add button on this page. Configuration keeps provider-specific fields
  together and places the shared provider model-prefix switch once.
- **Models** — inspect the known model catalogue for every provider and enable or
  disable individual models, with provider tabs, search, status filters and
  advanced filters for reasoning, image input, context length, disabled reason
  and test result. Checkboxes drive batch enable, disable, self-test and
  keep-selected actions across filters, with provider-level tri-state selection
  and a sticky action bar. A row-level **仅保留** action enables that model and
  disables the provider's other enabled models in one step, while leaving other
  providers, already-disabled models and provider switches untouched; a
  selection-scoped equivalent is available only within one provider. Every
  model toggle and bulk action persists immediately to `disabled_models` /
  `exclude_models` and is applied through CPA's hot reload; an undo action
  persists the exact previous state. Tests try every usable credential of the
  provider in order until one succeeds, send one tiny non-streaming chat request
  (`max_tokens` 16, 45-second total timeout) via
  `POST /v0/management/plugins/omc-free-tier/models/test`, and report latency, a
  reply preview, the attempt count and a classified failure reason. Only results
  where every attempted credential explicitly reports the model unavailable are
  eligible for disabling; a rate-limited or plan-limited credential never labels
  the model unavailable on its own. Paid variants from `ModelRateLimitCap` carry a
  `付费变体` badge with an explicit free-model mapping and never fall back to paid
  automatically; the **查询繁忙度** button loads read-only CN `/v2/chat/busy` badges
  that never affect routing or cooldowns.
- **Automation** — status summary plus Schedule, Managed accounts and Run history
  subpages, retaining manual run controls, expandable account details, result
  filtering and the run ledger.

CPA's management APIs require the management key in `Authorization: Bearer ...` on every
request; opening the page from the same-origin management panel does not replace it. When
the page is opened from the management panel and the panel has saved its key with
“remember password”, the console reuses that locally stored key. Otherwise it shows a
key gate and keeps a manually entered key only in the current tab's `sessionStorage`.
Public resources never embed accounts or secrets, and the console never writes the
management key to logs.

The console supports automatic, light and dark themes, remembers unsaved drafts
across view changes, uses explicit confirmation dialogs for destructive actions,
and stores the current view in client-side hash routes such as
`#/providers/sensenova/credentials` and `#/automation/accounts`.

WorkBuddy, WorkBuddy AI, MiniMax Code, OpenCode Go, SenseNova, ModelScope and Google AI Studio
support any number of accounts or keys. OpenCode Zen Free has one shared keyless
credential; adding it again replaces that credential. Provider and model switches
keep credentials and configuration intact and only stop the plugin from publishing
or executing the selected provider/model.

> Upgrading from `omc-workbuddy-oauth`? The plugin/store identifier and config key
> changed to `omc-free-tier`. Existing `"type": "workbuddy"` auth files remain
> valid; move the old WorkBuddy settings under `plugins.configs.omc-free-tier`.

## Configuration

Top-level fields configure WorkBuddy and shared automation; provider-specific
settings live in nested objects:

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `site` | enum | `workbuddy` | Fallback WorkBuddy build when a login names no entry: `workbuddy` or `workbuddy-ai` |
| `max_concurrency` | integer | `2` | WorkBuddy China simultaneous requests per credential (1–100) |
| `intl_max_concurrency` | integer | `1` | WorkBuddy AI simultaneous requests per credential (1–100) |
| `app_version` | string | `5.13.1` | WorkBuddy China desktop version claimed in `User-Agent` |
| `cli_version` | string | `2.185.0` | WorkBuddy China CLI version claimed in `User-Agent` |
| `intl_app_version` | string | `5.12.5` | WorkBuddy AI desktop version claimed in `User-Agent` |
| `intl_cli_version` | string | `2.181.0` | WorkBuddy AI CLI version claimed in `User-Agent` |
| `risk_control` | object | disabled | WorkBuddy RPM/TPM/jitter/global-concurrency admission guard (`enabled`, default off, local limits do not cool credentials) plus `restriction_hold_seconds` (default `1800`, `0` disables cross-account `11140` site wave holds) |
| `exclude_models` | array | `[]` | WorkBuddy model IDs never advertised |
| `sanitize_fingerprints` | boolean | `true` | Rewrite known Claude Code, Codex and DeepSeek Harness fingerprints that trigger WorkBuddy `11128` |
| `tool_markup_repair` | boolean | `false` | Opt-in conversion of leaked DSML tool-call markup in plain content into structured `tool_calls` without overwriting real tool calls |
| `model_quota_skip_percent` | integer | `0` | Park a WorkBuddy (credential, model) locally when its `usage.quota` 24h window reaches this percentage until `reset_at` (`0` off, `1–100` on); model-scoped 429, no account penalty |
| `provider_model_prefix` | boolean | `true` | Prefix advertised model IDs and display names with the provider instance (`workbuddy-ai/glm-5.3`, `WorkBuddy AI · GLM-5.3`); set `false` for unprefixed IDs and names |
| `disabled_providers` | array | `[]` | Provider instances disabled at routing time: `workbuddy`, `workbuddy-ai`, `sensenova`, `modelscope`, `opencode-zen-free`, `opencode-go`, `minimax-code`, `aistudio2api` |
| `disabled_models` | array | `[]` | Provider-scoped catalogue model IDs disabled at routing time, written as `provider:model` with the bare model ID (for example `sensenova:glm-5.3`, regardless of `provider_model_prefix`) |
| `automation` | object | disabled | WorkBuddy check-in / task-center / growth automation; see [docs/AUTOMATION.md](docs/AUTOMATION.md) |
| `opencode_zen.max_concurrency` | integer | `2` | OpenCode Zen requests per credential (1–100) |
| `opencode_zen.opencode_version` | string | `2.2.5` | Minimum OpenCode version claimed in `User-Agent` |
| `opencode_zen.exclude_models` | array | `[]` | OpenCode Zen model IDs never advertised |
| `opencode_go.max_concurrency` | integer | `2` | OpenCode Go requests per credential (1–100) |
| `opencode_go.session_id` | string | `cpa-main` | Default `x-opencode-session` header |
| `opencode_go.user_agent` | string | `opencode/1.2.0` | `User-Agent` sent to OpenCode Go |
| `opencode_go.base_url` | string | `https://opencode.ai/inference/go` | OpenCode Go inference API base URL |
| `opencode_go.console_url` | string | `https://opencode.ai/console` | OpenCode console/OAuth base URL |
| `opencode_go.plan` | enum | `auto` | Subscription label: `auto`, `go`, `go-plus` or `go-teams` |
| `opencode_go.exclude_models` | array | `[]` | OpenCode Go model IDs never advertised |
| `sensenova.max_concurrency` | integer | `1` | SenseNova requests per credential (1–100) |
| `sensenova.base_url` | string | `https://token.sensenova.cn/v1` | SenseNova OpenAI-compatible API base URL |
| `sensenova.exclude_models` | array | `[]` | SenseNova model IDs never advertised |
| `modelscope.max_concurrency` | integer | `1` | ModelScope requests per credential (1–100) |
| `modelscope.base_url` | string | `https://api-inference.modelscope.cn/v1` | ModelScope OpenAI-compatible API base URL |
| `modelscope.exclude_models` | array | `[]` | ModelScope model IDs never advertised |
| `minimax_code.max_concurrency` | integer | `2` | MiniMax Code requests per credential (1–100) |
| `minimax_code.region` | enum | `cn` | Fallback MiniMax Code region for legacy logins: `cn` or `global` |
| `minimax_code.base_url` | string | empty | Optional MiniMax Code gateway base URL override |
| `minimax_code.exclude_models` | array | `[]` | MiniMax Code model IDs never advertised |
| `aistudio2api.data_dir` | string | `~/.aistudio2api` | Private AI Studio session cache directory |
| `aistudio2api.proxy` | string | empty | Optional default HTTP/SOCKS5 proxy for AI Studio accounts |
| `aistudio2api.per_account_concurrency` | integer | `2` | AI Studio generation requests per account (1–100) |
| `aistudio2api.warm_workers` | integer | `2` | Prewarmed BotGuard WAA workers (`0` disables prewarming) |
| `aistudio2api.max_active_workers` | integer | `5` | Maximum active BotGuard WAA workers |
| `aistudio2api.enable_assistant_models` | boolean | `false` | Expose high-risk `-build` code-assistant models |
| `aistudio2api.exclude_models` | array | `[]` | AI Studio model IDs never advertised |

WorkBuddy refuses chats whose `User-Agent` does not start `WorkBuddy/<version>`
(error `10085`), so its version fields remain configurable.

## Public resources and security

Public plugin resources are passive GET-only bytes: `logo.png`, `workbuddy.svg`,
`codebuddy-color.svg`, `zen.png`, `opencode-go.png`, `sensenova.png`, `minimax.png`, `aistudio.svg`,
the AI Studio login instruction page (`aistudio-login`), the optional `omc.json`
declaration, and the management console page (`automation`, `automation.css`,
`automation.js`). They cannot start a login, read an auth directory, call a host
callback, or act on query parameters.

OAuth starts, polling and session management use CPA's authenticated management
API. Automation status is served only behind authenticated management routes.
Tokens and API keys are never written to logs, public resources or status
responses.

## Development

The implementation lives in [`go/`](go/). Google AI Studio links prebuilt
SpiderMonkey and libwebp static libraries; the Makefile downloads the host
target's dependencies (`make aistudio-deps`) and wraps Zig 0.17.0 automatically
when no compiler is supplied. After modules and static dependencies are present,
tests run offline:

```sh
make test
make vet
```

Local native build (requires `CGO_ENABLED=1`, Go 1.27.4+, and Zig 0.17.0 on
Linux/macOS, or LLVM-MinGW on Windows, to link the static runtime):

```sh
make build
```

Use `.dylib` on macOS and `.dll` on Windows. `build/` is ignored by git.

The release workflow builds six platform archives from a `v*` tag:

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

Each archive contains only the correctly named native library at its root; the
store verifies `checksums.txt`, and `omc-free-tier.omc.json` is byte-identical to
the embedded descriptor served by the plugin.

See [CONTRIBUTING.md](CONTRIBUTING.md) for commit and testing conventions.

## Project layout

```text
assets/logo.png             Neutral plugin sticker for the store
assets/workbuddy.svg        WorkBuddy mark
assets/codebuddy-color.svg  CodeBuddy mark for WorkBuddy AI
assets/zen.png              OpenCode Zen mark
assets/opencode-go.png      OpenCode Go mark
assets/sensenova.png        SenseNova mark
assets/minimax.png          MiniMax Code mark
assets/aistudio.svg         Google AI Studio mark
go/                         Shared plugin dispatch, WorkBuddy, SenseNova, MiniMax Code and AI Studio providers, tests
go/internal/opencodezen/    OpenCode Zen provider, discovery, request shaping and tests
go/internal/opencodego/     OpenCode Go OAuth, model routing, quota and protocol compatibility
go/third_party/aistudio2api/ Embedded Google AI Studio runtime (MIT)
go/assets/                  Embedded artwork, omc.json and management console UI
go/automation/              Provider-agnostic automation engine
docs/USAGE.md               Operator installation and troubleshooting
docs/AUTOMATION.md          WorkBuddy automation guide
```

The Go implementation is independent. Protocol provenance is recorded in
[NOTICE.md](NOTICE.md).

## License

[MIT](LICENSE)
