# AGENTS.md

## Project Overview

`omc-free-tier` (OMC Free Tier) is a multi-provider Go/cgo shared-library plugin
for CLIProxyAPI (CPA) v8+ and Oh-My-CPA. One plugin binary owns three credential
providers:

- `workbuddy`: WorkBuddy (China) and WorkBuddy AI (international) OAuth accounts.
  Both persist `"type": "workbuddy"` with `site` / `oauth_provider`; both OAuth
  entries (`workbuddy`, `workbuddy-ai`) share one executor and quota provider.
- `sensenova`: SenseNova public-beta free API accounts stored as API-key auth
  files (`"type": "sensenova"`). No OAuth login card is registered for SenseNova.
- `opencode-zen-free`: OpenCode Zen Free's keyless public credential
  (`Bearer public`) with a keyless OAuth-style card.

The plugin provides auth parsing/login, dynamic model discovery, OpenAI-compatible
chat execution (streaming and buffered non-streaming), quota metadata, and optional
server-side WorkBuddy automation with a built-in management page.

## Repository Map

- `go/main.go`: cgo ABI exports and host RPC bridge.
- `go/bridge.go`: initializes the OpenCode Zen package's host bridge.
- `go/dispatch.go`: plugin registration, provider ownership and multi-provider RPC
  routing. Primary OAuth identifier is `workbuddy`; primary executor/quota
  identifier is `sensenova` because it has no OAuth card while hosts also register
  adapters for every OAuth identifier automatically.
- `go/resources.go`: plugin ID `omc-free-tier`, embedded public assets and resource
  serving. `go/omc.go` embeds `go/assets/omc.json`.
- `go/auth.go`, `go/credential.go`, `go/state.go`: WorkBuddy OAuth, imports,
  rotating refresh-token single-flight and persisted credentials.
- `go/config.go`: root YAML validation plus WorkBuddy config and delegation to
  `opencodezen.ConfigureRoot` and `configureSenseNova`.
- `go/models.go`, `go/denials.go`, `go/payload.go`, `go/completion.go`,
  `go/executor.go`, `go/upstream.go`: WorkBuddy models, request normalization,
  shared completion builder, streaming/non-streaming execution and error mapping.
- `go/sensenova_*.go`: SenseNova config, API-key auth parser, live `/models`
  discovery/cache, request normalization, execution/stream pump, rate-limit and
  error mapping, quota placeholder, and the authenticated account-save endpoint
  (`POST /v0/management/plugins/omc-free-tier/sensenova/accounts`).
- `go/internal/opencodezen/`: ported OpenCode Zen Free provider (models, discovery,
  OpenCode identity/headers/tools, payload normalization, stream guard, quota) and
  its unit tests.
- `go/quota.go`, `go/usage_measurement.go`: WorkBuddy quota normalization and usage
  measurements.
- `go/automation/`: provider-agnostic scheduler, persistent run store, retries,
  per-account serialization and status model.
- `go/automation_bridge.go`, `go/automation_management.go`,
  `go/workbuddy_automation.go`, `go/workbuddy_tasks.go`, `go/workbuddy_growth.go`:
  WorkBuddy automation integration and authenticated management API.
- `go/assets/`: embedded artwork, `omc.json`, and WorkBuddy automation UI.
- `.github/scripts/`: release metadata validation, packaging, publishing and
  native ABI/resource smoke checks. `.github/workflows/build.yml` builds six
  OS/architecture targets.
- `docs/USAGE.md` (English) and `docs/AUTOMATION.md` (Chinese) are operator docs.
  `README.md` and `README.zh-CN.md` must stay in sync.

## Commands

Prerequisites: Go 1.27.1+, a C compiler with `CGO_ENABLED=1` for c-shared builds,
and Python 3 for release scripts. Go dependencies are cached before offline tests.

POSIX / Makefile:

```sh
make test          # offline Go tests + release tooling Python tests
make vet
make build         # native shared library in build/
```

PowerShell equivalents (tests on Windows still need a C compiler because the main
package imports C):

```powershell
Push-Location go
$env:GOPROXY = "off"; $env:GOSUMDB = "off"; $env:CGO_ENABLED = "1"
go test ./...
go vet ./...
Pop-Location
python -m unittest discover -s .github/scripts -p "test_*.py"
```

Build output is `build/omc-free-tier.so` on Linux, `.dylib` on macOS and `.dll` on
Windows. On this machine, WSL with gcc and Go is used for full cgo tests when the
Windows shell has no C compiler.

## Critical Invariants

- **Multi-provider dispatch**: keep `workbuddy`, `sensenova` and
  `opencode-zen-free` isolated in auth parsing, model listing (`model.for_auth`),
  execution, quota fetching and `executor.count_tokens`. `staticModels()` remains
  the WorkBuddy fallback; `combinedStaticModels()` publishes all three.
- **Two WorkBuddy builds, one path**: sign-in, model listing or request changes must
  cover both `workbuddy` and `workbuddy-ai`, including international GLM text-only
  and China Messages-only Claude differences.
- **SenseNova is API-key only**: never add a misleading OAuth card for it; never
  leak `api_key` into metadata, logs, messages or responses. Normalize
  `developer` -> `system` and `max_completion_tokens` -> `max_tokens`, always stream
  upstream with `include_usage`, and preserve `reasoning` vs `reasoning_content`.
  Filter image-only and known unroutable model IDs. Rate-limit mappings use
  `rate_limited` + retry hints; model availability denials use `unknown_model`.
- **OpenCode Zen identity**: keep the ported OpenCode 2 headers, trace/session/
  project IDs, `<env>` block, five core tool stand-ins, tool-name guards, tool-call
  buffering and shared daily allowance reset mapping intact.
- **Model routing names**: advertise CPA model IDs in lowercase; send the upstream
  catalogue key unchanged.
- **Offline hermetic tests**: unit tests must pass with `GOPROXY=off GOSUMDB=off` and
  never call real upstream services or use real accounts. Use `fakeSender`, injected
  seams and synchronous channels (no `time.Sleep` for coordination). Wait for pump
  completion signals before restoring stream seams.
- **ABI and error safety**: recover panics in exported calls, return
  `pluginabi.Error` with machine codes and HTTP statuses, and never expose tokens,
  API keys, auth paths or raw upstream network details.
- **Refresh and metadata preservation**: WorkBuddy foreground and automation
  refresh share the `renewToken` single-flight lock; preserve host-managed metadata
  (`note`, `priority`, `proxy_url`, `headers`, etc.) when parsing/refreshing auth.
- **Public resources**: resource routes are GET-only, serve only embedded published
  bytes, and never call host callbacks. Published assets under `assets/` must stay
  byte-identical to `go/assets/`. `omc.json` is embedded verbatim; its
  `plugin_version` must equal `go/dispatch.go`'s `pluginVersion` and the release
  version validated by `.github/scripts/release_metadata.py`.
- **Automation boundaries**: automation is opt-in; all jobs run only for China
  personal WorkBuddy accounts, while WorkBuddy AI personal accounts run check-in
  only. Runs are idempotent, never fabricate activity, and keep status/runtime
  state behind CPA authenticated management routes. State files are private
  (`0700` dir / `0600` file).
- **Secrets**: never commit tokens, API keys, auth JSON files, enterprise IDs,
  `.omc-free-tier-state.key`, legacy `.workbuddy-oauth-state.key`, or local
  `.opencode-zen-free-models.json` state.

## Style and Workflow

- Follow `CONTRIBUTING.md`: Conventional Commits, atomic focused changes, and a
  commit body covering Why / What changed / Boundaries / Verification.
- Keep code comments, commit messages and primary technical docs in English except
  the existing Chinese automation guide. Keep `README.md` and `README.zh-CN.md` in
  sync and update `docs/USAGE.md` when behavior changes.
- Add regression tests at the lowest layer (`go/*_test.go`,
  `go/automation/*_test.go`, or `go/internal/opencodezen/*_test.go`) and run
  `gofmt` on changed Go files.
- Do not modify unrelated code or generated `build/` artifacts.
