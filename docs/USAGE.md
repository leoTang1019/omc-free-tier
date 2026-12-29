# Usage

## Requirements

- CLIProxyAPI v8 with dynamic plugin support and the quota provider.
- A CPA build that accepts the plugin's declared ABI and RPC schema: the plugin
  registers ABI 1 and schema 10 from its pinned SDK, and an older host refuses it at
  registration with `plugin schema version 10 is not supported`.
- **CPA v8.0.49 or later** to load the plugin (schema 10 first shipped there), and
  **CPA v8.0.51 or later** for distinct per-entry names and logos on the WorkBuddy,
  WorkBuddy AI, OpenCode Zen Free, OpenCode Go and Google AI Studio cards. On an older host the identifiers still
  work with the plugin's own default decoration.
- **CPA v8.0.70 or later** for ModelScope and other API-key credentials declared
  through `credential_providers`: earlier hosts match only the OAuth
  `identifiers` when calling `model.for_auth` or binding the plugin executor, so
  a ModelScope credential loads but publishes no models.
- Go 1.27.4 for local development. Google AI Studio links prebuilt SpiderMonkey and
  libwebp static libraries; the Makefile downloads the host target's dependencies
  (`make aistudio-deps`) and wraps Zig 0.17.0 on Linux/macOS when no compiler is
  supplied. Windows builds use LLVM-MinGW via `CC`/`CXX`. Release builds are
  produced by CI.

Live sign-in and chat are not covered by an offline test. The unit tests drive
upstream calls through fake senders, so the request and response shapes are
checked, but live OAuth for WorkBuddy / MiniMax Code / OpenCode Zen / OpenCode Go / Google AI
Studio and live API-key calls for SenseNova still need real accounts. Verify
against your own accounts before relying on a build, and report what you observe.

## Install from the plugin store

```yaml
plugins:
  enabled: true
  dir: /path/to/plugins
  store-sources:
    - https://raw.githubusercontent.com/omc-community/omc-plugins/main/official.json
  configs:
    omc-free-tier:
      enabled: true
      max_concurrency: 2
      intl_max_concurrency: 1
      app_version: 5.13.1
      cli_version: 2.185.0
      intl_app_version: 5.12.5
      intl_cli_version: 2.181.0
      # workbuddy (default) or workbuddy-ai. Only a fallback: a login request that
      # names an entry picks that entry's build.
      site: workbuddy
      # Prefix every advertised model ID and display name with its provider
      # instance (workbuddy/glm-5.3, sensenova/glm-5.3, OpenCode Zen · Big Pickle)
      # so Codex can distinguish and select the same model from different
      # providers. Set false to keep the original unprefixed IDs and names.
      provider_model_prefix: true
      # Model ids this plugin never advertises. WorkBuddy's product config lists
      # models an account's plan does not include, and that is only learned by
      # being refused. Naming them here keeps CPA from routing those models to
      # this credential at all, which matters when the credential has the highest
      # priority and no other provider serves the model.
      exclude_models: []
      # Keep enabled unless you have a reason to send coding-agent system
      # templates byte-for-byte. This rewrites known Claude Code, Codex and
      # DeepSeek Harness fingerprints that trigger WorkBuddy 11128.
      sanitize_fingerprints: true
      # Opt-in: convert leaked native DeepSeek DSML tool-call markup in plain
      # content into structured tool_calls. Off by default; never overwrites
      # real structured tool_calls or touches finish_reason=length content.
      tool_markup_repair: false
      # Park a credential's model locally once its 24h usage.quota window reaches
      # this percentage (0 disables; 1-100 enables). Model-scoped 429 hint only.
      model_quota_skip_percent: 0
      # exclude_models: [gpt-6-luna, gemini-3.8-flash]
      # Provider instances disabled at routing time. Credentials and settings stay
      # intact; disabled providers publish no models and reject execution.
      disabled_providers: []
      # Provider-scoped catalogue model ids disabled at routing time
      # (provider:model, using the bare upstream id even when model ids are
      # provider-qualified).
      disabled_models: []
      # Optional WorkBuddy admission guard. Start conservatively; raise only if
      # normal traffic is being delayed. 0 means no request/token-per-minute cap.
      # restriction_hold_seconds caps cross-account 11140 wave holds (default
      # 1800, range 0-86400). It works independently of `enabled`; 0 disables
      # site holds while still stopping rotation on the triggering request.
      risk_control:
        enabled: false
        max_global_concurrency: 6
        max_rpm: 20
        max_tpm: 120000
        jitter_milliseconds: 1500
        restriction_hold_seconds: 1800
      # Optional server-side automation (off by default). See docs/AUTOMATION.md.
      automation:
        enabled: false
        timezone: Asia/Shanghai
        # providers:
        #   workbuddy:
        #     jobs:
        #       checkin: {enabled: true, at: "08:40,20:40"}
        #       tasks:   {enabled: true, at: "09:10"}
        #       growth:  {enabled: true, at: "09:40"}
      # Per-provider settings. All provider sections are optional.
      opencode_zen:
        max_concurrency: 2
        opencode_version: 2.2.5
        exclude_models: []
      opencode_go:
        max_concurrency: 2
        session_id: cpa-main
        user_agent: opencode/1.2.0
        base_url: https://opencode.ai/inference/go
        console_url: https://opencode.ai/console
        plan: auto
        exclude_models: []
      sensenova:
        max_concurrency: 1
        base_url: https://token.sensenova.cn/v1
        exclude_models: []
      modelscope:
        max_concurrency: 1
        base_url: https://api-inference.modelscope.cn/v1
        exclude_models: []
      minimax_code:
        max_concurrency: 2
        region: cn
        base_url: ""
        exclude_models: []
      aistudio2api:
        data_dir: "~/.aistudio2api"
        proxy: ""
        warm_workers: 2
        max_active_workers: 5
        per_account_concurrency: 2
        enable_assistant_models: false
        exclude_models: []
```

The optional automation scheduler (check-in, task-center claiming, growth rewards, and
the management API) is documented in [AUTOMATION.md](AUTOMATION.md). Check-in runs for
both China and WorkBuddy AI personal accounts; task-center and growth-reward jobs run
only for China personal accounts, and enterprise accounts skip all three.

The plugin also registers an authenticated **OMC Free Tier 控制台** page in CPA's
plugin pages sidebar (`/v0/resource/plugins/omc-free-tier/automation`). It manages
multiple WorkBuddy / WorkBuddy AI / MiniMax Code / OpenCode Go / Google AI Studio OAuth accounts,
multiple SenseNova API keys, ModelScope access tokens and directly entered OpenCode Go API keys, the single OpenCode Zen
Free keyless credential (added through CPA's own plugin card, so the console page
has no add button for it), provider and model switches, provider settings, and the
WorkBuddy automation scheduler. The console is organized into Overview, Providers,
Models and Automation, supports system/light/dark themes, and keeps the current
view in a client-side hash route. Per-provider credential and configuration panes
replace the former separate accounts and settings pages. Provider and model
switches update `disabled_providers` and
`disabled_models` (or the existing per-provider `exclude_models` lists) through
CPA's configuration API and take effect after the plugin hot reload. The console
reads model metadata from `GET /v0/management/plugins/omc-free-tier/models` and
never returns tokens or API keys.

CPA's management APIs require the management key in `Authorization: Bearer ...` on every
request; opening the page from the same-origin management panel does not replace that
header. When the management panel has “remember password” enabled, the console reuses
the panel's locally stored key. Otherwise it shows a key gate, and a manually entered key
stays only in the current tab's `sessionStorage`. The public page never embeds accounts or
secrets and never writes the management key to logs.

The Models page also ships a built-in self-test. The toolbar combines provider
tabs, search, enabled/disabled status and advanced filters for reasoning, image
input, context length, disabled reason and test result. Checkboxes are the
single selection model for batch actions: selections are keyed by
`provider:model`, persist while filters change, and report how many selected
models are hidden by the current result set. A provider header checkbox selects
that provider's visible models, **全选当前结果** only changes visible entries,
and **清除选择** clears everything.

The page supports three convenient ways to leave one model enabled. Click
**仅保留** on any model row to enable it and disable every other currently
enabled model from the same provider in one step; models that were already
disabled, their disabled reasons, other providers and provider switches remain
untouched. Select one or more models from a single provider and click
**仅保留 <provider> 所选（N）** for the same result from the selection bar.
Alternatively, select the whole provider, clear the model to keep, and click
**停用选中（N）**. The selection bar also provides **启用选中（N）**,
**停用选中（N）** and **测试选中（N）**; batch enable/disable applies to all
selected models, including selected entries hidden by filters, while
keep-selected is available only when the selection belongs to one provider.

Each row keeps an inline **测试** button, and tests call
`POST /v0/management/plugins/omc-free-tier/models/test` with the provider, model
and optional credential index. Without an explicit credential index the test
tries every enabled credential of the provider in order until one succeeds, so
a rate-limited, expired or plan-limited credential does not label the model
unavailable while another credential still serves it. Each attempt sends one
tiny non-streaming chat request (`max_tokens` 16, 45-second total timeout), and
the final result reports latency, a reply preview, the attempt count and the
failure classification. The response includes a machine-readable `failure_kind`;
model-unavailable is reported only when every attempted credential explicitly
said so, and only those results are eligible for
**停用测试中无法访问的模型（N）**. Rate limits, auth failures, timeouts, network
errors, server failures and ambiguous responses stay classified as themselves
and are excluded. Every model toggle and bulk or keep-only mutation persists
immediately to `disabled_models` / `exclude_models` through CPA's hot reload;
the undo action persists the exact previous state. Batch self-tests skip
disabled models and disabled providers, run through the same
authenticated management surface, and never persist or log credentials, prompts
or replies.

Use CPA's plugin store to install `omc-free-tier`, or call:

```text
POST /v0/management/plugin-store/omc-free-tier/install
POST /v8/management/plugins/store/omc-free-tier/install
```

Add `?version=<version>` to install a specific release. The store requires the
release to carry `omc-free-tier_<version>_<os>_<arch>.zip` and
`checksums.txt`, and verifies the archive against the checksum before unpacking it.

The archive contains one library file and is installed under
`<plugins-dir>/<os>/<arch>/` as `omc-free-tier-v<version>.so`, `.dylib` or
`.dll`, depending on the target platform: the installed version is part of the file
name. CPA also loads a hand-placed unversioned `omc-free-tier.so`; that file
carries no version, so a pinned version in `plugins.configs` does not match it.
Restart CPA if it reports that the loaded plugin must be replaced.

Manual layout, for the version you install:

```text
<plugins-dir>/linux/amd64/omc-free-tier-v<version>.so
<plugins-dir>/linux/arm64/omc-free-tier-v<version>.so
<plugins-dir>/darwin/amd64/omc-free-tier-v<version>.dylib
<plugins-dir>/darwin/arm64/omc-free-tier-v<version>.dylib
<plugins-dir>/windows/amd64/omc-free-tier-v<version>.dll
<plugins-dir>/windows/arm64/omc-free-tier-v<version>.dll
```

## Description declaration

A release may publish an optional `<plugin_id>.omc.json` (`schema_version` 1) with
localized descriptions. When it does, the file is `omc-free-tier.omc.json` and
the plugin serves the same bytes at:

```text
GET /v0/resource/plugins/omc-free-tier/omc.json
```

The parts that matter here:

- `plugin_id` is `omc-free-tier`, and `plugin_version` is the release version
  without a leading `v`. A document naming another id or version is ignored, not
  guessed at.
- `i18n.description` may contain any subset of `zh`, `en`, `zh-Hant` and `ms`; each
  value is plain text.
- It declares no menu, settings label or action, and it never changes the plugin
  name, logo or the description CPA's store already shows.
- CPA serves plugin resources without management authentication, and answers 404 for
  them in Home mode. When the resource is unavailable, a reader uses the release
  asset; when neither exists, the description in the official plugin source is the
  result.

The served body is never re-serialized: the plugin embeds the same file that
packaging copies into the release, so served and published bytes are comparable by
hash. Bump the file together with the plugin version.

## Build locally

```sh
cd go
go mod download
GOPROXY=off GOSUMDB=off go test ./...
GOPROXY=off GOSUMDB=off go vet ./...
CGO_ENABLED=1 go build -buildmode=c-shared -o ../build/omc-free-tier.so .
```

Name the output with your platform's suffix: `.so` on Linux, `.dylib` on macOS,
`.dll` on Windows. `build/` is ignored by git. Official release artifacts for Linux,
macOS and Windows on both amd64 and arm64 are built by the release workflow when a
`v*` tag is pushed.

## Sign in and account setup

The plugin registers seven OAuth-style login cards. SenseNova is intentionally not
one of them because it uses API-key credentials:

| Entry identifier | Service | API host / behaviour |
| --- | --- | --- |
| `workbuddy` | WorkBuddy (China) | `https://copilot.tencent.com` |
| `workbuddy-ai` | WorkBuddy AI (international) | `https://www.workbuddy.ai` |
| `opencode-zen-free` | OpenCode Zen Free | Keyless; first poll returns the public credential |
| `opencode-go` | OpenCode Go | OpenCode console device-code OAuth for Go / Go Plus / Go Teams, or a directly entered API key |
| `minimax-code` | MiniMax Code (China) | `https://agent.minimax.cn` device-code OAuth |
| `minimax-code-global` | MiniMax Code (Global) | `https://agent.minimax.io` device-code OAuth |
| `aistudio2api` | Google AI Studio | Local browser sign-in on the CPA machine, or import an AI Studio credential JSON |

The China WorkBuddy card carries WorkBuddy's mark, the international card carries
CodeBuddy's mark, OpenCode Zen and OpenCode Go use their own marks, both MiniMax Code cards use
MiniMax's mark, and Google AI Studio uses the plugin's AI Studio star mark.
WorkBuddy's two entries share
the `"type": "workbuddy"` credential and executor. OpenCode Zen stores its own
`"type": "opencode-zen-free"` public credential; OpenCode Go stores
`"type": "opencode-go"` OAuth or API-key credentials. MiniMax Code entries share the
`"type": "minimax-code"` credential shape and executor while recording their region
in `region` and `oauth_provider`. Google AI Studio stores `"type": "aistudio2api"`
with `account_id` / `storage_state` and accepts the credential aliases `aistudio`
and `google-aistudio` when parsing or routing. On CPA v8.0.51+, each entry renders
as a card with its own name and logo.

Start a login through CPA's shared OAuth endpoint, which is the one plugin providers
use:

```text
GET /v8/management/oauth/auth-url?provider=workbuddy
GET /v8/management/oauth/auth-url?provider=workbuddy-ai
GET /v8/management/oauth/auth-url?provider=opencode-zen-free
GET /v8/management/oauth/auth-url?provider=opencode-go
GET /v8/management/oauth/auth-url?provider=minimax-code
GET /v8/management/oauth/auth-url?provider=minimax-code-global
GET /v8/management/oauth/auth-url?provider=aistudio2api
```

The caller must supply the management key in the `Authorization: Bearer ...`
header. Do not put the key in a URL. Use the URL returned by CPA to complete the
sign-in in the browser. A request without that header cannot initiate a flow.
Public plugin resources serve only the static `logo.png`, `workbuddy.svg`,
`codebuddy-color.svg`, `zen.png`, `opencode-go.png`, `sensenova.png`, `minimax.png`, `aistudio.svg`,
`aistudio-login` (sign-in instructions), `omc.json` assets and the management
console page resources; other paths answer 404 and a non-GET request answers 405.
Public resources never call host callbacks or start a login.

Build resolution order is: the entry the request names, then a `site` value in the
login request's metadata, then the configured `site`, then WorkBuddy. The entry
wins, so `provider=workbuddy&site=workbuddy-ai` signs in to the China build. `site`
matters only for a login start that names no entry, for example a host that calls
the plugin under its own identifier; an explicit invalid value there is rejected
rather than falling back to the configuration.

### Flow

1. The plugin asks the build for a sign-in page:
   `POST /v2/plugin/auth/state?platform=workbuddy` (or `workbuddy-ai`). WorkBuddy
   answers the flow's `state` and the page to open.
2. The page is Tencent's own, the one WorkBuddy's desktop opens. The plugin adds its
   claimed desktop version (`version`) and a fresh `loginSessionId`, which the page
   reads to decide what it offers for that build, and returns the URL. The page
   finishes in the browser tab.
3. The plugin polls `GET /v2/plugin/auth/token?state=<state>` with WorkBuddy's user
   agent. A token completes this step; code `11217` means the page is still open and
   keeps the flow pending; a transient status (`408`, `429`, `5xx`) keeps it pending
   too; another `4xx` ends the flow with WorkBuddy's message.

   The page finishes at WorkBuddy's `/login/started`, which asks the browser to open
   the WorkBuddy desktop app. **Cancel that prompt.** It is the vendor's hand-off to
   its own client, the sign-in is already complete at that point, and CPA has the
   token: the panel shows the credential either way.
4. `GET /v2/plugin/login/account?state=<state>` names the account: its uid, nickname,
   phone number, and an enterprise id and name when it is a team or education
   account. Code `12151` means the account is not named yet and keeps the flow
   pending. A failure here is not fatal when the token answer names a uid.
5. The credential is saved with the build as `site` and `oauth_provider`.

The opaque state CPA carries is sealed with AES-GCM under
`<auth-dir>/.omc-free-tier-state.key` (with a read fallback to the legacy
`.workbuddy-oauth-state.key`) and holds the build, the flow nonce and the
expiry. WorkBuddy's own `state` is kept beside the flow in the plugin process, under
the nonce, because it is long enough that sealing it would not fit CPA's
128-character state limit. Keep the auth directory private and writable.

A plugin restart between start and poll therefore ends an unfinished sign-in; the
poll answers `sign-in state is gone; sign in again` instead of asking WorkBuddy about
a state it no longer knows. Flows expire after five minutes, the window WorkBuddy's
own client allows, and at most 64 are kept at once.

Poll a pending flow with the state CPA returned:

```text
GET /v8/management/oauth/status?state=<opaque-state>
```

`/v0/management/get-auth-status?state=<opaque-state>` is the v0 alias. Cancel with
`DELETE /v8/management/oauth/session?state=<opaque-state>` (or
`DELETE /v0/management/oauth-session?state=<opaque-state>`). Cancellation is handled
by CPA; the plugin does not implement a separate cancellation endpoint.

### Credential

The saved file is `workbuddy-<hash>.json` and carries `"type": "workbuddy"`, the
build as `site`, the same value as `oauth_provider`, the account identity, the
enterprise when there is one, and the tokens:

| Field | Meaning |
| --- | --- |
| `access` | the access token model calls and billing reads carry |
| `refresh` | the refresh token, which WorkBuddy rotates on every use |
| `expires` | when the access token ends, in epoch milliseconds |
| `refresh_expires` | when the refresh token ends, when WorkBuddy says |
| `domain` | the `X-Domain` the token was issued for |
| `uid`, `name`, `phone`, `email` | the account it belongs to |
| `enterprise_id`, `enterprise_name` | the team the sign-in was bound to, if any |

A card label is the person's name, else a masked phone number, else the email, else
the uid; an enterprise account appends ` · <enterprise name>`, because one person's
personal and enterprise accounts share the uid and the nickname.

Refresh spends `POST /v2/plugin/auth/token/refresh` with the refresh token in
`X-Refresh-Token`, `X-Auth-Refresh-Source: plugin`, the account's `X-Domain` and its
enterprise headers. Concurrent refreshes for one credential share one exchange, so a
rotating token is never spent twice. The plugin asks CPA to renew about five minutes
before the access token ends. It supplies both the first renewal time and a
`refresh_interval` attribute for later renewals. Only CPA's refresh callback rotates
the token; the executor never spends it to replay a failed request. A refresh refused with `401` or `403` means the
credential needs a new sign-in. An existing `"type": "workbuddy"` auth file is
recognized and republished when CPA imports it.

A desktop sign-in is not offered. WorkBuddy's desktop keeps its sign-in in a
per-user file on the machine the app runs on, and recent builds seal it so only the
app opens it; a plugin inside a server-side CPA cannot read it by design.

## SenseNova API-key accounts

Create an API key in the SenseNova console (the documentation entry is
[platform.sensenova.cn/docs](https://platform.sensenova.cn/docs)). The free public
beta is consumed through that key; no OAuth login card is registered for SenseNova.

Save an auth file in CPA's auth directory (the file name must end in `.json`):

```json
{
  "type": "sensenova",
  "api_key": "sk-...",
  "label": "SenseNova Lab",
  "base_url": "https://token.sensenova.cn/v1"
}
```

`label`, `name`, `email` and `base_url` are optional. `access_token` is accepted as
an alias for `api_key` on import. The plugin reports the account under provider key
`sensenova`, preserves host-managed fields such as `note`, `priority`, `proxy_url`
and `headers`, and never exposes the key in public resources or logs.

You can also save a key through the plugin's authenticated management API instead
of writing the file yourself:

```text
POST /v0/management/plugins/omc-free-tier/sensenova/accounts
Authorization: Bearer <management-key>
Content-Type: application/json

{"api_key":"sk-...","label":"SenseNova Lab","base_url":"https://token.sensenova.cn/v1"}
```

The response returns only the generated auth-file name, label and provider; it
never echoes the API key. Re-submitting the same key replaces the same file.

- Model discovery: `GET {base_url}/models` with `Authorization: Bearer <key>`.
  Only text-output models are advertised; image-generation models
  (`sensenova-u1.6-lite`) and known stale IDs (`sensenova-6.7-flash-lite`,
  `deepseek-v4.1-flash`) are filtered out. The last listing is cached for one minute.
- Chat execution: `POST {base_url}/chat/completions`, always requesting an upstream
  stream with `stream_options.include_usage=true`. Streaming requests are forwarded
  as framed SSE events; non-streaming requests aggregate the stream into one
  `chat.completion` response, preserving `reasoning` / `reasoning_content` fields.
- Request normalization: `developer` is mapped to `system`, and
  `max_completion_tokens` is mapped to `max_tokens` when `max_tokens` is absent.
- Error mapping: `401` becomes `reauth_required`; per-key rate/quota limits
  (`429`, plus terminal `424` proxies) become `rate_limited` with a retry hint
  (capped at five minutes); model-not-found or plan denials become `unknown_model`
  so CPA can route another credential/provider; invalid requests stay request-scoped.
- Quota: SenseNova exposes its point windows only in the console, not through a
  documented quota API. The plugin reports `SenseNova Free (Public Beta)` and empty
  buckets instead of inventing remaining balances.

## ModelScope API-Inference

ModelScope model discovery and execution require **CPA v8.0.70 or later**. Hosts
up to v8.0.69 only match the plugin's OAuth `identifiers` for per-auth model
discovery and executor binding, so the `modelscope` credential loads but shows
no models.

Create a ModelScope access token in the ModelScope console and save an auth file
in CPA's auth directory:

```json
{
  "type": "modelscope",
  "api_key": "ms-...",
  "label": "ModelScope Team",
  "base_url": "https://api-inference.modelscope.cn/v1"
}
```

`label`, `name`, `email` and `base_url` are optional. `access_token` is accepted
as an alias for `api_key` on import. The provider key is `modelscope`, and
host-managed auth fields are preserved.

You can also save a token through the authenticated management API:

```text
POST /v0/management/plugins/omc-free-tier/modelscope/accounts
Authorization: Bearer <management-key>
Content-Type: application/json

{"api_key":"ms-...","label":"ModelScope Team","base_url":"https://api-inference.modelscope.cn/v1"}
```

The response returns only the generated auth-file name, label and provider; it
never echoes the token. Re-submitting the same token replaces the same file.

- Model discovery: `GET {base_url}/models` with `Authorization: Bearer <token>`.
  Known non-chat IDs are filtered out, catalogue keys remain case-preserved
  upstream, and CPA routing IDs are lowercase. The last listing is cached for one
  minute.
- Chat execution: `POST {base_url}/chat/completions`, always requesting an
  upstream stream with `stream_options.include_usage=true`. Streaming requests are
  forwarded as framed SSE events; non-streaming requests are aggregated while
  preserving reasoning fields.
- Request normalization and error mapping follow the SenseNova rules: `developer`
  becomes `system`, `max_completion_tokens` becomes `max_tokens`, account
  rate/quota limits become `rate_limited` with a capped retry hint, and model
  refusals become `unknown_model`.
- Quota: ModelScope exposes Magicube consumption in its console. The plugin
  reports `ModelScope Free (API-Inference)` and empty buckets rather than
  inventing a balance.

## OpenCode Zen Free

The `opencode-zen-free` credential is keyless: the shared key is `Bearer public`,
and the first poll of the sign-in flow returns `opencode-zen-free-public.json`.
Signing in again replaces that one file. There is no personal free-tier account.

- The provider follows OpenCode 2's request identity and tools: updater-derived
  `User-Agent`, `x-opencode-client: cli`, trace headers, project/session IDs, the
  `<env>` block, and the twelve core tool stand-ins.
- Model discovery uses Zen's live list and caches the last good list beside the auth
  material. Retired models, SystemOne models and non-chat protocols are excluded.
- Streaming holds tool calls until arguments are complete and closes streams with
  the refusal's real status when an error arrives inside an HTTP 200 stream.
- Chat requests use a Bun-shaped TLS 1.3 connection by default, prefer IPv6, and
  ignore ambient proxy variables; set `proxy_url` on the credential for an
  explicit HTTP, HTTPS or SOCKS5 proxy, or `"direct"` to enforce direct access.
- A shared daily `FreeUsageLimitError` cools the credential and carries the next
  00:00 UTC reset as a retry hint. Other 429s stay model-scoped.
- Configuration lives under `opencode_zen`: `max_concurrency` (default 2),
  `opencode_version` (default 2.2.5, never downgraded below the updater's answer),
  and `exclude_models`.

## OpenCode Go

OpenCode Go uses the `opencode-go` credential provider and supports Go, Go Plus
and Go Teams subscriptions.

1. Start device authorization from the `opencode-go` card or
   `GET /v8/management/oauth/auth-url?provider=opencode-go`, open the returned
   OpenCode console URL, and approve the displayed user code. Pending and
   `slow_down` polls stay pending; expired, denied and invalid states end the
   login with an error.
2. Successful login stores `"type": "opencode-go"` with `access_token`,
   `refresh_token`, `expires_at_ms`, `org_id`, `email` and the selected
   organization. Native OpenCode CLI credential JSON can also be imported;
   `opencode-go-oauth` and `opencode_go` are accepted type aliases. Host-managed
   metadata such as `note`, `priority`, `proxy_url` and `headers` is preserved
   through parse and refresh.
3. An OpenCode Go API key can be entered directly from the console's **填入 API Key**
   form or saved through
   `POST /v0/management/plugins/omc-free-tier/opencode-go/accounts` with JSON
   fields `api_key` and optional `label`. The plugin stores a private
   `"type": "opencode-go"` auth file containing `api_key` and `label`, sends it
   as `Authorization: Bearer <api_key>`, and never echoes it back or copies it
   into metadata. Re-submitting the same key updates the same file. API-key
   credentials have no refresh token, so refresh leaves them unchanged.
4. Refresh sends the stored refresh token to the configured HTTPS console's
   device-token endpoint. Concurrent refreshes for one credential share one
   exchange. If the stored issuer no longer matches the configured console or
   the endpoint rejects the token, sign in again. Device OAuth requests do not
   follow redirects. They use CPA's OAuth session or global proxy settings,
   with the credential's `proxy_url` taking precedence during refresh.
5. Model discovery reads `/inference/go/v1/models`, keeps chat models, and
   preserves each model's native API protocol. Execution routes OpenAI Chat
   requests to Chat Completions, Responses, Anthropic Messages, or Gemini
   `generateContent` / `streamGenerateContent` as named by the live API map.
   Responses, Anthropic and Gemini responses are converted back to OpenAI for
   CPA. Streams distinguish output limits from connections that close before
   a completion marker. Model discovery keeps its cache for the configured
   inference endpoint and briefly backs off after a failed listing.
6. Quota calls `GET /inference/go/v1/usage` with the credential's bearer token and
   optional `x-opencode-org-id`, and returns the shared 5-hour, weekly and
   monthly windows with reset timestamps. Plan labels (`go`, `go-plus`,
   `go-teams`) come from observed `usage.opencode.billing_source`, credential
   metadata or `opencode_go.plan`; unknown plans stay unnamed.

Configuration lives under `opencode_go`: `max_concurrency` (default 2),
`session_id` (default `cpa-main`), `user_agent` (default `opencode/1.2.0`),
`base_url`, `console_url`, `plan` (`auto`, `go`, `go-plus`, `go-teams`) and
`exclude_models`. `base_url` and `console_url` require HTTPS. Use the final
console endpoint when setting a custom URL. Token counting and quota reset
are not supported (`501`).

## MiniMax Code OAuth accounts

MiniMax Code signs in with the public `mcode-public` OAuth client using the device
code + PKCE S256 flow. `minimax-code` opens China's unified mobile-number login
(`https://account.minimax.cn`) and `minimax-code-global` signs in to the
international site (`https://account.minimax.io`). The plugin's account hosts are
`agent.minimax.cn` / `agent.minimax.io` for inference and model discovery, and
`www.minimaxi.com` / `platform.minimax.io` for M Plan usage.

1. Start the OAuth flow from the MiniMax Code card or
   `GET /v8/management/oauth/auth-url?provider=minimax-code` (or
   `minimax-code-global`).
2. Open the returned verification page and approve the displayed code. The device
   flow uses `expired_in`/`expires_in` and both polling variants (a standard
   `device_code` or MiniMax's `user_code` form). Pending, `slow_down`, `denied` and
   `expired` states map onto CPA's normal OAuth polling.
3. On success the credential is saved as `"type": "minimax-code"` with `access`,
   `refresh`, `expires`, `region` and `oauth_provider`. Refresh tokens are
   single-use; concurrent refreshes for one credential share one exchange and a
   spent-token replay cache prevents a stale host snapshot from rotating it twice.
   `invalid_grant` asks for a new sign-in.
4. Model discovery calls
   `GET <agent>/mavis/api/v1/models?region=cn|en&buildEnv=prod`, reads the
   `providers[providerId=minimax].config` snapshot, keeps every model the
   service delivered except media-only ones and those the snapshot marks
   `enabled: false`, and falls back to the built-in M Plan chat catalogue
   (MiniMax M4, M3.1 Flash, M3, and DeepSeek V4.1 Flash) when discovery is
   unavailable.
5. Execution sends the translated request to
   `POST <agent>/mavis/api/v1/llm/v1/messages` with `Authorization: Bearer …`,
   the placeholder `x-api-key: sk-xxx`, `anthropic-version: 2023-06-01`,
   `User-Agent: MiniMaxAgent`, `X-Mavis-Agent-Id: main`, a session id and the
   timezone offset. OpenAI chat requests are converted to Anthropic Messages
   (system/developer messages, images, tool definitions/results, stop sequences,
   reasoning effort) and both JSON and SSE responses are converted back to OpenAI
   chat chunks/completions, including `reasoning_content`, tool calls and usage.
6. M Plan quota resolves the personal workspace and group through the account
   gateway, reads membership for the plan name, op-credit summary, Token Plan
   tier, remaining tokens and expiry, then reads the region's 5-hour/7-day
   windows from `/v1/api/openplatform/coding_plan/remains` followed (for China)
   by `/backend/account/token_plan/remains_percent`. A window-endpoint failure
   keeps the membership summary, and an account without a Token Plan reports its
   op-credit balance instead of inventing windows. Token counting and quota reset
   are not supported (`501`).

Configuration lives under `minimax_code`: `max_concurrency` (default 2), `region`
(fallback `cn` or `global` when a login names no entry), optional `base_url`
gateway override, and `exclude_models`. The account's region determines the host;
an account's token is never sent to the other site.

## Google AI Studio accounts

Google AI Studio support is embedded from the MIT-licensed
`Akias86/cpa-plugin-aistudio2api` runtime. It keeps the upstream provider key
`aistudio2api` and credential format, so auth files copied from that standalone
plugin remain valid.

### Sign-in and import

1. Start `GET /v8/management/oauth/auth-url?provider=aistudio2api` through CPA's
   authenticated OAuth flow (the console's **+ Google AI Studio** button does
   this).
2. The plugin opens an isolated Chrome / Edge / Brave window on the machine
   running CPA and waits up to 10 minutes for Google sign-in. Complete sign-in in
   that window; the `/aistudio-login` instructions page may be closed once the
   browser window is open.
3. Polling returns an auth file named `aistudio2api-<account>.json` with
   `"type": "aistudio2api"` and the captured `storage_state`.

When no local browser is available, import an AI Studio credential JSON through
CPA's credential manager. It must carry a valid `storage_state` cookie jar (or
`cookies` / `cookie_header`) and `account_id` or `email`; the parser rejects an
empty or mismatched session. Host-managed fields such as `note`, `priority`,
`proxy_url`, `headers` and `disabled` are preserved.

### Data directory, models and execution

- `aistudio2api.data_dir` defaults to `~/.aistudio2api` (compatible with the
  standalone plugin). Session state lives under its private `accounts/`
  subdirectory (`0700` directory, `0600` files). Override `data_dir` to keep it
  beside another CPA data root.
- Model discovery comes from the account's AI Studio catalog with the shipped
  fallback list. With `provider_model_prefix: true`, IDs are published as
  `aistudio2api/<model>` (for example `aistudio2api/gemini-3.8-flash`) and
  display names as `Google AI Studio · <name>`. The executor strips that prefix
  and the legacy `aistudio/` prefix before resolving the model.
- `-build` code-assistant models are hidden unless
  `aistudio2api.enable_assistant_models: true`. Keep the default `false` on
  normal accounts: Google restricts accounts that create many Applets heavily.
  This switch is also available in the console's Settings tab with a warning.
- Requests use the embedded runtime's MakerSuite/Build stack, in-process
  SpiderMonkey BotGuard WAA engine and browser fingerprint profile. CPA translates
  OpenAI chat completions to the provider formats expected by the executor; both
  streaming and non-streaming chat are supported, including tools, reasoning,
  images and usage.
- The plugin context also accepts the aliases `aistudio` and `google-aistudio`
  in credential `type` / `provider` fields, `disabled_providers`,
  `disabled_models` and parse routing; the canonical provider key remains
  `aistudio2api`.
- Configuration keys under `aistudio2api`: `data_dir`, `proxy` (default
  HTTP/SOCKS5 proxy), `warm_workers` (`0` disables WAA prewarming),
  `max_active_workers`, `per_account_concurrency`, `max_regenerations`,
  `enable_assistant_models`, `search_model_aliases`, `hide_models`,
  `exclude_models` and pass-through upstream options (`waa_backend`,
  `model_aliases`, `allowed_mcp_hosts`, `allowed_webhook_hosts`, etc.).
- Quota reads report the account's catalog model count, benefit tier and
  per-model cooldown readiness rather than inventing a quota balance. Clearing
  cooldowns through `quota.reset` is supported by the embedded runtime when the
  host sends it for `aistudio2api`.

## Models and routing

SenseNova, OpenCode Zen, OpenCode Go and Google AI Studio use their own discovery rules described above. For
WorkBuddy, model IDs are the ids of the build's `/v3/config`, lowercased for CPA
routing. The plugin reads the `cli` agent's model list from that config once per
credential and caches it for ten minutes; a lookup that misses refreshes it once.

With `provider_model_prefix: true` (the default), the plugin qualifies every
published model ID with the provider instance: `workbuddy/<id>` for the China
build, `workbuddy-ai/<id>` for the international build, `sensenova/<id>`,
`modelscope/<id>`, `opencode-zen-free/<id>`, `opencode-go/<id>` and `aistudio2api/<id>`. The display
name is prefixed with the human provider label (`WorkBuddy`, `WorkBuddy AI`,
`SenseNova`, `ModelScope`, `OpenCode Zen`, `OpenCode Go`, `Google AI Studio`), unless the name
already starts with that label. This keeps duplicate models such as
`glm-5.3` from WorkBuddy, WorkBuddy AI and SenseNova as separate picker entries
with separate routing. Executors strip the provider tag, and an outer CPA auth
prefix if present, before resolving the upstream catalogue key. Set
`provider_model_prefix: false` to publish bare IDs and display names again.

- Context limits, output limits, image support and reasoning levels come from the
  config. A model whose config names no levels but does reason is advertised with
  `low`, `high` and `max`; a model that cannot turn thinking off is advertised
  without `none`.
- The international build's GLM models are advertised as text-only: WorkBuddy AI
  removes images from a chat to them and answers with a system reminder saying so,
  whatever its config claims. The China build's GLM models do read images.
- The China build serves its Claude models on Anthropic's Messages API, not chat.
  This executor speaks chat completions, so those models are not advertised: a chat
  to one is refused by the build. Listing a model that cannot be served was the
  worse answer.
- A failed read keeps the last good list for that account; with no cached list at
  all, the shipped fallback is used. The China build ships fifteen entries (Auto,
  Hy4 preview, Hy3, Hy3-X, DeepSeek, GLM, MiniMax and Kimi tiers); the international
  build ships sixteen (its Default/Fast/Balanced/Primary/Deep tiers plus GPT,
  Gemini, GLM, Hy3, Kimi and MiniMax).
- A `vendor/model` prefix is trimmed before lookup, so a prefixed ID resolves to the
  same entry. The plugin's own provider tag (`sensenova/glm-5.3`) is also stripped,
  including beneath a CPA auth prefix (`auth/sensenova/glm-5.3`); the remaining
  model key is matched against the upstream catalogue.
- A model WorkBuddy refuses as not included in the account's plan — the
  international build answers `model [gpt-6.1-sol] is not allowed for user type
  [personal_free_user]` for a model its own config lists — is dropped from that
  credential's list for twelve hours and reported to the client as a `400` with code
  `unknown_model`, worded as the model not being available for the plan. Hiding it
  keeps a probe, a route or a client from reaching the same refusal again, and the
  code is what keeps CPA's router treating the refusal as a credential-model
  mismatch — the code, not the wording, so the request falls through to another
  credential or provider instead of ending. The refusal is remembered across
  restarts, and the window lapses on its own, so a plan that gains the model gets
  it back without a restart.

Execution is OpenAI chat completions in and out: the plugin receives OpenAI chat
completion requests and answers in OpenAI chunks or in one OpenAI completion. CPA
translates Claude Messages, Responses and Gemini clients to OpenAI for this executor.

## Execution details

Every chat is sent to `<api host>/v2/chat/completions` with the headers WorkBuddy's
own desktop sends:

- `Authorization`, `X-User-Id`, `X-Domain`, `X-Product: SaaS`, `X-IDE-Type: WorkBuddy`,
  and `X-Enterprise-Id`/`X-Tenant-Id` for an enterprise account;
- the desktop CLI's `User-Agent`, `WorkBuddy/<app> <appName>/<app> CLI/<cli>`, because
  a request that does not start `WorkBuddy/<version>` is refused with error `10085`;
- the client attribution its usage list reads: `X-Agent-Purpose: conversation`,
  `X-IDE-Name: WorkBuddy`, `X-IDE-Version`, `X-Agent-Intent: craft`,
  `X-Requested-With`;
- the model request's own: `X-Agent-Type: main`, `X-Agent-Runtime: local-agent`, and
  the `X-Stainless-*` headers of the OpenAI SDK the CLI bundles;
- the conversation's ids: `X-Conversation-ID`, `X-Conversation-Request-ID`,
  `X-Conversation-Message-ID` and `X-Request-ID`.

The ids are derived from the chat, never from a random value per request: the
conversation's from the client's session id (CPA's `x-session-id`) or the first user
message, the turn's from the conversation, user turn number and last user message.
Both are scoped to the build, user and enterprise. The plugin derives a separate
ID key from the sign-in state key, so the IDs survive restarts with the same auth
directory. Without that key, IDs are local to the process. A tool loop therefore stays one request in
the account's usage detail, and the user's next message becomes the next request.

WorkBuddy streams every chat, and the plugin asks WorkBuddy for the usage
chunk on every request so both streaming accounting/translators and non-streaming
aggregation receive it. A non-streaming client request is answered from that
stream: content, reasoning, tool calls and usage are assembled into one
`chat.completion`.

If WorkBuddy reports a numeric `usage.credit`, the plugin reports it as a
`credits` measurement for that execution. CPA builds with the [executor
measurement contract](https://github.com/router-for-me/CLIProxyAPI/issues/8827)
include it in the existing usage event's `measurements` array. With the default
plugin ID, the entry is `{"name":"omc-free-tier:credits","value":0.01,"unit":"credits"}`.
An explicit zero is reported; a missing or invalid amount is omitted. The
original response and normal token accounting are unchanged. Older CPA builds
still serve inference but do not export this measurement.

The chat request body is shaped for the endpoint:

- Object-form `auto`, `required` and `none` choices become strings while
  standard named-function objects (`{"type":"function","function":{"name":...}}`)
  are preserved. A `none` choice removes tool definitions only when the
  conversation history contains no tool calls or tool results; otherwise
  `tool_choice: "none"` is kept alongside `tools`. Kimi K3.1 Pro receives a
  space for a tool-only assistant turn that otherwise has null or empty text.

- `max_completion_tokens` becomes `max_tokens`, and `developer` becomes `system`.
- A chat that does not open with a system message is given WorkBuddy's own default
  one, as its app does.
- An assistant turn's `reasoning_content` or `reasoning_details` becomes
  `reasoning`, the field WorkBuddy reads; WorkBuddy drops the other two.
- A chat that names no reasoning level is given the model's default one, unless its
  output budget is 1024 tokens or less: such a request cannot have meant to think,
  and WorkBuddy would spend the whole budget on reasoning.
- A `11128` refusal includes WorkBuddy's own reason and, when available, the
  upstream request ID. See [Error handling](#error-handling).

Token counting is not supported and answers `501`. WorkBuddy documents no
token-count endpoint, and a guess would misbill clients that trust it.

## Quota

```text
GET  /v8/management/plugins/omc-free-tier/quota
POST /v8/management/plugins/omc-free-tier/quota
{"auth_index":"<auth index>"}
```

`GET` describes the plugin's supported providers (`workbuddy`, `sensenova`,
`modelscope`, `opencode-zen-free`, `opencode-go`, `minimax-code`, `aistudio2api`), display name
`OMC Free Tier`, reset not supported. For a
WorkBuddy credential, `POST` fetches its credits from
`POST /billing/meter/get-user-resource-summary` and the plan's cycle from
`POST /billing/meter/get-user-resource` beside it. Neither call renews the
credential: WorkBuddy rotates the refresh token on every use and a quota read has
nowhere to save the new one, so the host renews on its own schedule.

For `minimax-code`, `POST` resolves the personal workspace and group, reads the
membership summary (`remaining`, optional `free`/`purchased`, and
`token_remaining` with plan expiry), and reads the M Plan 5-hour/7-day windows.
If the window endpoint fails, the membership summary is still returned; without
a Token Plan the plugin reports the op-credit balance and no windows.

For `sensenova`, `modelscope` and `opencode-zen-free`, `POST` returns the plan
name and empty buckets because neither service documents a remaining-balance API;
no balance is invented.

For `opencode-go`, `POST` reads `/inference/go/v1/usage` and reports one
`OpenCode Go Allowance` group with `5h`, `weekly` and `monthly` buckets. Each
bucket carries the remaining fraction and OpenCode's `resetsAt` timestamp; a
`rate-limited` window reports zero. The subscription label is inferred from
observed billing source or `opencode_go.plan` and omitted when unknown. Reset is
not supported (`501`).

For `aistudio2api`, `POST` returns the account's catalog model count, benefit
tier and cooldown readiness. The embedded runtime reports a 0–1 readiness
fraction from active model cooldowns and their reset times instead of fabricating
a credit balance.

The response is normalized into a subscription and one group of buckets:

- `Paid plan`, `Free plan`, or `Enterprise` for a team account. WorkBuddy's summary
  says whether the account is paid, not which plan it bought, so a paid account is
  named as one rather than given a name the vendor never said.
- When both exist the buckets come in the order `Total credits`, `Credits`,
  `Extra credits`: the account's whole is the pool that decides whether the
  credential is out, and the host gives a reading's first bucket a line of its own
  and pairs the rest, so the total stands across the top with the plan's credits
  and the extra credits beneath it.
- `Credits` is the plan's own credits; `Extra credits` is every other kind
  (benefits, top-ups, activity). `Total credits` is the account's whole, and it
  carries the plan's reset time. A summary that names no credit groups
  is split by package: the subscription's package, or the free plan's daily slice,
  against everything else.
- `Prepaid credits` appears when a package has credits left but no total: it is a
  balance, so its description carries the amount.
- Each bucket reports the remaining fraction and a `N / M credits left` description.
  The plan's window and the account's total also carry a reset: the cycle end of the
  package the summary names as the subscription, or — for an account whose summary
  names none, which is every free account — of its `CapacityType 4` slice. The
  summary states amounts only, so the cycle is read from the package meter, and both
  clocks are UTC+8. A cycle already over, a package the list does not carry, or a
  package meter that cannot be read leaves the reset out rather than guessing one,
  because the amounts are still a true reading.
- A team account is read from `/billing/meter/get-enterprise-user-usage`, the meter
  WorkBuddy's own usage page uses, because its resource summary answers with no
  packages.

An account with no credits at all reports `0 credits left` rather than no data.
Resets happen on WorkBuddy's own usage page; a reset request answers with that
message instead of performing one.

## Error handling

The plugin reports each attempt to CPA. The final client response depends on
CPA's routing policy and whether streaming output has already started.

| Upstream | Plugin reports to CPA |
| --- | --- |
| `401` | `401`, sign-in expired, sign in again |
| `402` | `402`, credits are spent |
| Codes `11128` / `11-128`, including an unapproved channel or missing initial system message | `400`, code `request_scoped`; no account penalty |
| Codes `11101`, `11115`, `11133` (invalid request/payload/signature) and `11159` | `400`, code `request_scoped`; no automatic replay or signature fabrication |
| Codes `11129`, `11152` (tool schema/name rejected) and `11148` (tool pairing mismatch), even under a 5xx wrapper | `400`, code `request_scoped`; no credential rotation. Outgoing tool schemas and pairing are normalized before send to avoid reaching upstream in this shape |
| Code `11102` / `14401` or `service info not found` / `route config not found` (on 2xx/400/404) | `400`, code `request_scoped`; the model id is unavailable on that route (model ids are case-sensitive), so other accounts are not tried |
| Code `11158` (account type cannot use the model, on 2xx/400/404) | `400`, code `unknown_model`; hidden for that credential for twelve hours while other accounts may still serve it (an HTTP `403` `11158` remains `403 forbidden`) |
| Code `11140` with account-restriction wording (`request illegal`, `账号存在异常行为`, `unusual activity`) | `403`, code `request_scoped`; stops rotation immediately without CPA cooldown, rests that account locally for 30 minutes and arms the per-site wave gate |
| Code `11140` with model rate-limit wording (`rate limit`, `rate-limiting`, etc.) | `429`, code `transient_rate_limit` (model-scoped, 30-second default retry hint) |
| Code `11140` with content-review wording (`content failed safety review`, etc.) or an ambiguous `11140` | `400` (content review) or `403`, both code `request_scoped` with no credential cooldown and no terminal `tos_violation` |
| Codes `6004` and `14003` (temporary model/capacity limits) | `429`, code `transient_rate_limit`; model-scoped, with a two-hour cap on a misread reset and a 30-second default for `14003` |
| Codes `6020`, `6021` (queue wait / queue full) and `11134` (provider overloaded, any HTTP status) | `429`, code `transient_rate_limit` (model-scoped, never cools the credential). Retry hint comes from `Retry-After` / `Retry-After-Ms` / `X-Ratelimit-Reset` headers, then body `data.retry_after` or `retry_policy.retry_after`, then message reset time, falling back to 5 seconds (capped at two hours) |
| Code `14017` or `trial not activated` wording | `429`, code `credential_quota` with `credential_scoped: true` (soft credential cooldown so other accounts can serve; 600-second default, capped at two hours) |
| Code `11166` (model offline) | `400`, code `unknown_model`; hidden for this account for twelve hours, including fallback lookup |
| `403`, code `11153` or `11158` (HTTP 403 entitlement refusal) | `403` with WorkBuddy's message |
| `429`, code `14018` | `429`, rate limited, with WorkBuddy's message including when the allowance resets |
| `400`, code `10085` (client identity refused) | `400` with WorkBuddy's message |
| A `400` saying `model [...] is not allowed for user type [...]` | `400`, code `unknown_model`, worded as the model not being available for the plan; the model is hidden from that credential's list for twelve hours |
| A `400` saying `prompt is too long` | `400`, worded as the prompt being longer than the model takes |
| Any other `4xx` | The upstream status with WorkBuddy's message and code |
| `5xx` | `502` |
| Connection-level failure before an HTTP answer | `502`, code `transient_transport`; no credential cooldown |
| Other transport failure, or an unavailable upstream stream | `503` |
| The caller closed the request before WorkBuddy answered (`context canceled`) | `499`, code `client_closed` |
| WorkBuddy did not answer within the host's limit (`deadline exceeded`) | `504`, code `upstream_timeout` |
| Upstream stream EOF before both `finish_reason` and `[DONE]` (or empty stream without an answer) | `502`, code `stream_truncated`; no credential cooldown and no cross-credential replay |
| Buffered stream ends with `finish_reason=length` and zero content/reasoning/tool output | `502`, code `request_scoped` (`zero output`; shorten input or increase `max_tokens`); no credential cooldown |

CPA owns account selection, retries, cooldowns and provider fallback. A
`request_scoped` error stops the request by default, including other providers.
This includes channel refusals and malformed request payloads, so it does not
cool the credential. The plugin never retries the request, switches accounts or
sets host routing rules.

The `14018` frequency limit applies to one model, not the whole credential.

For WorkBuddy cross-account `11140` wave protection, the wave threshold per build
(`workbuddy` and `workbuddy-ai` are separate realms) is `max(2, active_accounts/10)`
distinct accounts restricted within 15 minutes, where `active_accounts` counts
distinct accounts seen by this process in that window. A wave hold starts at 30
seconds, doubles on consecutive waves up to 10 minutes (and never exceeds
`risk_control.restriction_hold_seconds`, default 1800; `0` disables site holds),
and resets its backoff after 30 calm minutes. Holds live in process memory only,
apply to chat admission (checked before any model-list request), and end in
`503` + `request_scoped` + `Retry-After`. WorkBuddy's 6020 queue wait is not slept
through inside the plugin; the 429 retry hint is returned for CPA/client retry.

### WorkBuddy per-credential proxy

Setting `proxy_url` on a WorkBuddy credential (in its auth JSON or host-managed
metadata) routes chat (streaming and buffered), model discovery, quota reads and
token refresh through that proxy (`http`, `https`, `socks5` or `socks5h`; a bare
`host:port` implies `http://`). `"direct"` or `"none"` explicitly bypasses all
proxies including environment ones. Host metadata wins over the stored field.
WorkBuddy server-side automation uses the same credential proxy for its task and
token-refresh calls. Accounts without an explicit `proxy_url` continue to use
CPA's host HTTP bridge (preserving host request logging and global proxy policy),
and automation without one keeps its standard `HTTP_PROXY`/`HTTPS_PROXY` behavior.
Proxy connection failures report `transient_transport` and never cool the
account; an invalid `proxy_url` fails closed with a `request_scoped` 400 rather
than silently falling back to a direct datacenter IP. Proxy URLs (which can
contain credentials) are never echoed in error messages.

### WorkBuddy request and output normalization

Before signing a chat, WorkBuddy's executor normalizes protocol shapes that
upstream's Go structs otherwise reject with `11101` / `11129` / `11133` / `11148`:

- String `image_url` parts become `{"url": ...}`; string `stop` becomes a
  single-element array with whitespace intact; `reasoning_text` / `reasoning`
  items inside `content` arrays are removed (message-level reasoning is carried
  in the reasoning field).
- Tool call/result pairing is repaired in four steps: merge adjacent assistant
  tool-call batches, move early tool results after their declaration, move
  interleaved non-tool messages (such as Codex's resize notices) after the
  contiguous result block, and symmetrically drop unpaired tool calls/results or
  calls missing a function name. Losing one broken tool turn is preferred to
  upstream rejecting every later message of the conversation.
- Tool JSON Schemas are cleaned for upstream's strict typed decoder: top-level
  `$ref` into `$defs` is inlined (nested `$ref`s are kept), missing top-level
  `type` / `properties` filled, Python type aliases (`str`/`int`/`float`/`bool`/
  `dict`/`list`) mapped, stringified numeric/boolean keywords coerced, scalar
  `enum` and invalid keywords removed, `null` schema keywords dropped (while
  `default`/`const`/`enum` data values are never rewritten), `required` deduped,
  tuple `items` unwrapped, and regex `pattern`s rewritten to RE2 (`\_` -> `_`,
  `\uXXXX` -> `\x{...}`; NUL or uncompilable patterns dropped). Tool names are
  not renamed; `11129`/`11152` refusals remain `request_scoped` 400s.
- Non-chat entries in `/v3/config` are excluded from chat discovery:
  `nes-`/`completion-`/`codewise-` prefixes, `maxOutputTokens` between 1 and 256,
  and media-generation tags (`text-to-image`, `image-to-image`, `text-to-video`,
  `image-to-video`). Explicit `reasoning_effort` / `reasoning.effort` values not
  supported by the model map to the nearest supported positive level (ties
  prefer the model's default effort, then the higher level); `off`/`none` map
  only to a supported off level and are never used as a fallback for a positive
  request. `ThinkingSupport.ZeroAllowed` is published from the effort list.

In responses, content starting with an inline checkpoint tag `<think:SUF>` ...
`</think:SUF>` (occasionally leaked by reasoning parsers) is lifted into
`reasoning_content` in both streaming and buffered paths; prose mentioning the
tag mid-sentence is untouched. When `tool_markup_repair: true` is set, leaked
DSML `<｜DSML｜ calls>` blocks in content are converted into `tool_calls`: tool
names are matched strictly against declared/history tool names when known (or
an identifier shape check when the tool list was lost), non-streaming conversion
requires `finish_reason=stop` and no structured `tool_calls`, real structured
tool calls disable streaming conversion, and any rejected, placeholder or
unclosed block is emitted verbatim without losing bytes.

### Model windows, busy levels and observability

- **24h window usage and optional parking**: chat frames carrying `usage.quota`
  (`{percent, reset_at}`, where `reset_at` accepts string or numeric Unix seconds)
  update a process-local `(credential, model)` window tracker shown on the
  Overview observability panel. With `model_quota_skip_percent` between 1 and 100
  (default `0` = off), a credential's model at or above that percentage is parked
  until `reset_at`: chat requests fail fast before model lookup with model-scoped
  `429` / `transient_rate_limit` and `RetryAfterSeconds`, so CPA can route to
  another credential without recording account quota exhaustion. Only the
  reported model is parked, and `reset_at` expiry restores it automatically.
- **Read-only model busy levels**: the Models toolbar button **查询繁忙度**
  (`POST /v0/management/plugins/omc-free-tier/models/busy`, body optional
  `{"fresh": true, "models": [...]}`) queries official China `POST /v2/chat/busy`
  in batches of at most 50 models using the lightweight RPC header set (no chat
  heavy headers), trying up to 3 enabled China credentials and honoring their
  `proxy_url`. Results are cached for 60s server-side, and a 404 caches
  unsupported for the process lifetime. `busy_level` values `idle` / `normal` /
  `busy` / `congested` / `unavailable` / `unknown` render as badges only; `unknown`
  means the server had no data and is never treated as model unavailability, and
  busy levels never affect routing, model toggles or cooldowns.
- **Paid variants**: `productFeaturesConfig.ModelRateLimitCap.lines` (`freeId` ->
  `paidId`) are labeled `paid_variant_of` in the console model list (`付费变体`
  badge) and in model `Description`. Paid variants listed in `cfg.Models` but
  omitted from the cli agent list are surfaced explicitly so callers can name
  them. The plugin never routes a free model to its paid variant automatically.
- **Observability endpoints**: `GET /v0/management/plugins/omc-free-tier/observability`
  and `POST /v0/management/plugins/omc-free-tier/observability/release-restriction`
  sit behind CPA's management authentication. The snapshot includes:
  - A bounded 500-entry in-memory ring of recent WorkBuddy metadata (`time`,
    `model`, `credential_label`, `stream`, `status`, `ok`, `failure_kind`,
    `ttfb_ms`, `duration_ms`); never prompts, replies, tokens or headers.
    Console self-test traffic is tagged and excluded, and `499` / client-closed
    outcomes never enter the health window. Streaming TTFB is measured to the
    first upstream byte (buffered non-streaming TTFB is omitted so full
    generation time is not mistaken for TTFB).
  - A 5-minute sliding-window health summary using the reference thresholds:
    minimum 10 samples, slow TTFB >= 8s ratio >= 30%, or 5xx ratio >= 10% with at
    least 3 failures. Degraded windows log one aggregated WARN (throttled to at
    most once per 10 minutes) and show an attention item on Overview.
  - The `usage.quota` window table, recent `/v3/config` catalogue changes (first
    snapshot only establishes a baseline; last 100 changes kept in memory), and
    active plugin-local `11140` site holds and account cooldowns. Calling
    `release-restriction` with optional `{"site": "workbuddy"}` or
    `{"site": "workbuddy-ai"}` (empty releases both) clears site holds (and resets
    their backoff streak) and local 30-minute account restriction cooldowns.

Other behaviour worth knowing:

- A request that never got an answer is reported for what it was: `499` when the
  caller went away, `504` when the host's time limit ran out, `502 transient_transport`
  for connection-level failures, and `503` otherwise. CPA does not turn these
  pre-answer failures into credential warnings, so a caller's short timeout or a
  bad proxy connection never rests a healthy account.
- A streaming request is answered as soon as WorkBuddy's stream opens: the plugin
  spends at most two seconds looking for a refusal in the stream's first event, so a
  reasoning model's thinking is never spent before the client's headers go out.
- Refusals are checked before protocol translation. After output has begun, the
  plugin closes the stream with structured error details rather than sending an
  error as content. It cannot change an HTTP status already sent to the client.
- A stream event is forwarded as a complete `data: <json>\n\n` SSE event without
  `[DONE]`. The host's deframer normalizes same-format streams while cross-format
  translators (such as OpenAI to Anthropic) parse the `data:` prefix directly, and
  the host writes the terminal marker itself.
- A non-streaming answer with no text, no reasoning and no tool call is reported as
  `502` rather than an empty `200`.
- Panics are caught at the plugin boundary and answered as a machine-coded error, and
  client-facing messages never carry token bytes or internal paths.

## Troubleshooting

- **The plugin is absent:** enable the global `plugins` switch and
  `plugins.configs.omc-free-tier.enabled`, then restart CPA if the library was
  replaced.
- **Upgrading from the old WorkBuddy-only plugin:** move the config under
  `plugins.configs.omc-free-tier` and reinstall as `omc-free-tier`. Legacy
  `"type": "workbuddy"` auth files keep working.
- **SenseNova does not appear in the OAuth list:** that is intentional. Add a
  `sensenova-*.json` API-key auth file with `"type": "sensenova"`; the plugin then
  exposes models under provider key `sensenova`.
- **ModelScope does not appear in the OAuth list:** that is also intentional. Add
  a `modelscope-*.json` API-key auth file with `"type": "modelscope"`; the plugin
  exposes models under provider key `modelscope`.
- **OpenCode Zen card completes without a browser:** expected. Its free tier uses
  the shared public key and the first poll returns the credential.
- **Google AI Studio says local browser sign-in is unavailable:** the machine
  running CPA has no Chrome / Edge / Brave. Install one there, set
  `AISTUDIO2API_NO_AUTO_BROWSER` to force import mode, or import an AI Studio
  credential JSON through CPA's credential manager.
- **`-build` AI Studio models are missing:** expected. Set
  `aistudio2api.enable_assistant_models: true` only on disposable test accounts.
- **Google AI Studio credentials are not recognized:** check that the JSON uses
  `"type": "aistudio2api"` with a non-empty `storage_state` cookie jar; the
  aliases `aistudio` and `google-aistudio` are also accepted.
- **`unknown login entry: use workbuddy or workbuddy-ai` or `invalid login site: use
  workbuddy or workbuddy-ai`:** the login was started with another provider key or
  with an invalid `site` value. Start it from the `workbuddy` or `workbuddy-ai`
  entry, or set the native `site` field to one of those two values.
- **Login stays pending:** complete the browser page for the build you started. The
  flow expires after five minutes; start a new sign-in after that. If the plugin was
  restarted mid-flow, the poll answers that the state is gone.
- **`sign-in has expired; sign in again`:** the refresh token was refused, so the
  stored credential cannot be renewed. Start a new sign-in.
- **No models appear:** the config read failed and the shipped fallback took over, or
  the credential is not active. Check CPA logs for `model_error` and the credential
  status.
- **`unknown WorkBuddy model`:** the requested key is not in the account's list, or it
  is one of the China build's Claude models, which this executor does not serve. List
  the models from the panel and use the lowercase ID it shows.
- **`WorkBuddy refused this client's identity (10085)`:** the claimed desktop version
  is too old for what the endpoint expects. Set `app_version` and `cli_version` to
  the build WorkBuddy's update feed currently ships.
- **`11128`:** read the upstream message. A missing initial system message is a
  request format error. For an unapproved channel, verify `sanitize_fingerprints` is
  enabled and the plugin is current; the sanitizer rewrites known Claude Code, Codex
  and DeepSeek Harness templates in the outgoing request body before it is marshaled.
  A minimal model self-test can still pass while a real client is refused, because
  the self-test carries none of the client's system-prompt fingerprints. If a new
  client template still triggers it, start a new session so cached history no longer
  carries the refused lines, or use a client whose template is accepted. Include the
  request ID, when available, in a support report rather than sharing the prompt or
  credentials.
- **`499` with `context canceled`:** the caller stopped waiting, not WorkBuddy. The
  plugin reports it as `499` / `client_closed`, and CPA does not count it against the
  credential. Up to 0.1.2 a **streaming** request could earn this on its own: the
  plugin read until the stream's first answer event before it answered the client, and
  a reasoning model that thinks for a minute sent nothing at all in that time, so the
  caller — or a proxy in between — gave up on headers that never came.
  `deepseek-v4.1-flash-sg` is reasoning-only with `defaultEffort` `high`, which makes
  that window the worst it gets. From 0.1.3 the stream is handed to the client as soon
  as it is open, so an upgrade is the first thing to try. If it still happens, the
  caller's own timeout is the cause: read the stream with a longer one.
- **`504` with `upstream_timeout`:** the host's own limit ran out before WorkBuddy
  answered; raise CPA's timeout for the route, or stream it.
- **`403` on a model that is listed:** the account is not entitled to that model
  (WorkBuddy code `11158`), or its plan does not include it.
- **The credential shows a warning like `WorkBuddy AI: gpt-6.1-sol is not available
  for your plan (personal_free_user)`:** WorkBuddy listed a model its plan does not
  include for this account, and a request for it was refused. From 0.1.1 the plugin
  reports that as a `400` with code `unknown_model` and hides the model from the
  credential for twelve hours, so it is neither offered nor retried. The code is what
  makes CPA's router treat the refusal as a credential-model mismatch and fall
  through to another credential or provider rather than ending the request, so it
  does not depend on the message's wording. If no other
  provider in the deployment serves that model, the request still fails with this
  message: there is nothing to fall through to, which is the routing layer's
  answer, not the plugin's. To keep such a model off this credential from the first
  request, name it in `exclude_models`. The warning CPA
  already recorded is cleared by the next successful request on that credential.
  Nothing is wrong with the sign-in, and signing in again changes nothing.
- **Login fails with `CPA auth directory unavailable`:** CPA reported no auth
  directory to the plugin. Set one, and keep it writable: it holds the state key and
  the pending flows.
