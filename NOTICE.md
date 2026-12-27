# Source note

The plugin's WorkBuddy protocol support is ported from WorkBuddy's own clients and
from the MIT-licensed `workbuddy` package in `magpie-community/plugins`. The Go
implementation in `go/` is independent code, but its wire behaviour follows those
sources:

- **Sign-in flow**: the browser page WorkBuddy's desktop opens
  (`POST /v2/plugin/auth/state`, `GET /v2/plugin/auth/token`,
  `GET /v2/plugin/login/account`), the `version` and `loginSessionId` the desktop
  adds to the page, and the pending codes `11217` and `12151`.
- **Token refresh**: `POST /v2/plugin/auth/token/refresh` with the refresh token in
  `X-Refresh-Token`, `X-Auth-Refresh-Source: plugin`, the account's `X-Domain` and
  the enterprise headers WorkBuddy's own client sends.
- **Request headers**: the desktop's `User-Agent`
  (`WorkBuddy/<app> <appName>/<app> CLI/<cli>`), the client attribution its usage
  list reads (`X-Product`, `X-IDE-Type`, `X-IDE-Name`, `X-IDE-Version`,
  `X-Agent-Purpose`, `X-Agent-Intent`, `X-Requested-With`), the agent and runtime
  headers, the `X-Stainless-*` set of the bundled OpenAI SDK, and the four
  conversation headers.
- **Request shaping**: `max_tokens` instead of `max_completion_tokens`, `system`
  instead of `developer`, `reasoning` instead of `reasoning_content`, the default
  system message, and the reworded lines WorkBuddy refuses as an unapproved channel
  (error `11128`).
- **Model listing**: the `cli` agent's models in `/v3/config`, the effort and image
  fields that describe them, and the per-build differences (WorkBuddy AI's text-only
  GLM models, the China build's Messages-only Claude models).
- **Billing**: `/billing/meter/get-user-resource-summary` and its credit groups and
  packages, `/billing/meter/get-user-resource` for the packages' cycles,
  `/billing/meter/get-enterprise-user-usage` for a team account, and the UTC+8
  timestamps each sends.

## Free-service automation protocol references

The optional server-side automation jobs were implemented independently in Go,
without copying code, after comparing the observed WorkBuddy endpoints and
behaviour documented by these MIT-licensed community projects:

- `88lin/workbuddy-auto-signin` — check-in status/claim flow, growth-center task
  acceptance and claiming, travel, gift/compensation, streak redemption, makeup
  card, and lottery endpoints (no fabricated events).
- `L0NE-6/WorkBuddy-Daily` — billing domain routing, growth task/claim shapes,
  travel/streak/makeup/lottery payloads, and multi-account server operation.
- `linguo2625469/workbuddy2api-panel` — chat/billing/web domain split, channel
  headers for desktop/miniprogram/web tasks, and single-flight refresh-token
  rotation safety.

The automation framework itself (`go/automation/`) is original code designed in
this project to host WorkBuddy and future vendor integrations behind one
scheduler, credential bridge, persistence layer and management API.

## WorkBuddy payload and stream compatibility sources

Tool parameter/schema normalization (`go/tool_schema.go`), tool pairing repair
(`go/tool_pairing.go`), inline think-tag lifting (`go/thinktag.go`), opt-in DSML
tool markup repair (`go/dsml.go`, `go/stream_rewrite.go`) and related reasoning
effort / error-classification rules are adapted from the MIT-licensed
`misakano7545/workbuddy2api-panel` project
(https://github.com/misakano7545/workbuddy2api-panel). The upstream project is
MIT-licensed with the following notices:

Copyright (c) 2026 Sliverkiss (original project: https://github.com/Sliverkiss/workbuddy2api)
Copyright (c) 2026 linguo2625469 (fork: https://github.com/linguo2625469/workbuddy2api-panel)
Copyright (c) 2026 misakano7545 (this fork: https://github.com/misakano7545/workbuddy2api-panel)

Permission is hereby granted, free of charge, to any person obtaining a copy of
this software and associated documentation files (the "Software"), to deal in
the Software without restriction, including without limitation the rights to
use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
the Software, and to permit persons to whom the Software is furnished to do so,
subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

## SenseNova protocol references

The SenseNova provider (`go/sensenova_*.go`) is independent Go code built against
the public SenseNova API documentation at
`https://platform.sensenova.cn/docs`:

- OpenAI-compatible endpoints `https://token.sensenova.cn/v1/chat/completions` and
  `https://token.sensenova.cn/v1/models`, Bearer API-key authentication, streaming
  `stream_options.include_usage`, multimodal `image_url` inputs, tool calls,
  `reasoning_effort`, and the documented response/error envelopes.
- The public-beta points model and the fact that remaining balances are shown in
  the console rather than through a documented quota API.

The MIT-licensed `modesthub/dsh-sensenova-freeapi` project was consulted for
observed operational details (per-key concurrency, quota/rate-limit 429 codes and
backoff guidance, terminal 424 handling, and model metadata overrides). No source
files were copied from it.

## OpenCode Zen Free protocol references

The OpenCode Zen Free provider lives in `go/internal/opencodezen/`. Its protocol
support is ported from the MIT-licensed `omc-opencode-zen-free` project and the
MIT-licensed `zen-free` package in `magpie-community/plugins` (`packages/zen-free`),
following what OpenCode itself sends:

- the shared public credential (`Authorization: Bearer public`), OpenCode's
  updater-derived `User-Agent`, `x-opencode-client: cli`, `b3` / `traceparent`,
  project and session IDs, the `<env>` block, and the five core tool stand-ins;
- the live model list at `https://opencode.ai/inference/v1/models`, models.dev's v2
  catalog, the free/retired/protocol filters, context-floor override, last-good
  model persistence, and bootstrap tables;
- tool-name refusal rules and case/separator folding, stream guards that hold tool
  calls until complete, cut-short handling, and bare JSON payload forwarding to the
  host's SSE framing.

## OpenCode Go protocol references

The OpenCode Go provider lives in `go/internal/opencodego/`. Its device-code OAuth
flow, inference paths, model-catalogue handling and usage parsing were implemented
after comparing the MIT-licensed
[`CLIProxyAPI-OpenCode-Go-Plugin`](https://github.com/esauvisky/CLIProxyAPI-OpenCode-Go-Plugin)
and the public OpenCode endpoints:

- device authorization at `/console/auth/device/code` and
  `/auth/device/token`, followed by `/api/user` and `/api/orgs` for account labels;
- `Authorization: Bearer ...`, `x-opencode-session`, optional
  `x-opencode-org-id`, and per-model upstream routing under
  `https://opencode.ai/inference/go`;
- live discovery from `/inference/go/v1/models` and the OpenAI Chat, OpenAI
  Responses, Anthropic Messages and Google `generateContent` protocol families;
- live allowance data from `/inference/go/v1/usage` (`rolling`, `weekly`,
  `monthly`) and passive `usage.opencode.billing_source` plan identification.

`assets/opencode-go.png` / `go/assets/opencode-go.png` are the OpenCode Go mark
from that MIT-licensed plugin, used only to identify the subscribed service in the
sign-in card and management console.

The referenced project is MIT-licensed with the following notice:

Copyright (c) 2026 esauvisky

Permission is hereby granted, free of charge, to any person obtaining a copy of
this software and associated documentation files (the "Software"), to deal in the
Software without restriction, including without limitation the rights to use, copy,
modify, merge, publish, distribute, sublicense, and/or sell copies of the Software,
and to permit persons to whom the Software is furnished to do so, subject to the
following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED,
INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A
PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT
HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF
CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE
OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

## Google AI Studio protocol references

The Google AI Studio provider is embedded from the MIT-licensed
[`Akias86/cpa-plugin-aistudio2api`](https://github.com/Akias86/cpa-plugin-aistudio2api)
project, itself a native CLIProxyAPI port of the MIT-licensed
[`Mag1cFall/AIStudio2API`](https://github.com/Mag1cFall/AIStudio2API) protocol
stack. The vendored source lives in `go/third_party/aistudio2api/` and retains
its MIT license. Local changes are limited to JSON bridge plumbing, a
runtime-free fallback model catalogue and the plugin's own configuration and
dispatch wiring. The embedded runtime uses prebuilt SpiderMonkey and libwebp
static libraries published by the upstream project repositories.

WorkBuddy, CodeBuddy, SenseNova, OpenCode and their marks belong to their owners.
This project is not affiliated with or endorsed by them.

## Marks

`assets/workbuddy.svg` is WorkBuddy's own mark, the artwork its clients and site
publish. It is the China build's sign-in card.
`assets/codebuddy-color.svg` is CodeBuddy's mark, which the international build's
assets are served from; it is the WorkBuddy AI card. Both are used only to identify
the service a credential signs in to.

`assets/zen.png` is OpenCode's own mark, drawn from the glyph in its public
`logo-dark.svg`. It is the OpenCode Zen Free sign-in card.

`assets/opencode-go.png` is the OpenCode Go mark used by the MIT-licensed
`CLIProxyAPI-OpenCode-Go-Plugin`, described above. It identifies the OpenCode Go
subscription card.

`assets/sensenova.png` is SenseNova's official platform icon
(`https://www.sensenova.cn/icon.png`), used to identify the SenseNova provider.

`assets/aistudio.svg` is this project's own four-point star mark for Google AI
Studio; it is not Google's trademarked logo.

`assets/logo.png` is this plugin's own neutral store face: a multi-service glyph on
the OMC sticker style. It identifies the plugin rather than any one service, and no
sign-in card uses it.

`go/assets/` holds the copies the plugin embeds and serves, and they must stay
byte-identical to the files under `assets/`; the test suite compares them.
