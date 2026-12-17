# AIStudio2API (vendored)

Source: <https://github.com/Akias86/cpa-plugin-aistudio2api> at commit
`e2f7c19bb12c38981c5495470638ce3c358a5207` (v2.1.1), an MIT-licensed native
CLIProxyAPI port of <https://github.com/Mag1cFall/AIStudio2API>. See `LICENSE`
for the upstream copyright notices.

Only the `internal/` packages required by the embedded Google AI Studio runtime
are vendored. The module keeps its original module path
`github.com/Mag1cFall/AIStudio2API` so its internal imports stay unchanged; the
combined plugin's `go.mod` uses a local `replace` directive.

Local modifications:

- `pluginbridge/` exposes the runtime through a JSON-only API so the combined
  plugin can embed it without importing `internal/` packages.
- `internal/cpa/models.go` extracts `buildCatalogModelInfos` and adds
  `StaticFallbackModels`, letting the host publish bootstrap models without
  starting the runtime.

The prebuilt SpiderMonkey (`v159.0-aistudio2api.7`) and libwebp
(`v1.6.0-aistudio2api.1`) static libraries are not checked in. The Makefile and
the CI workflow download the platform archives at build time.
