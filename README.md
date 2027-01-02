# Antigravity BYOM Lite

Google Antigravity exposes only its built-in models unless requests pass through a local gateway. **Antigravity BYOM Lite** connects a single OpenAI-compatible provider (such as 9Router, Ollama, LM Studio, or vLLM) to Antigravity on Windows while leaving native Gemini and Claude models untouched. It ships as one Windows executable with no Go or Git required.

## Quick Start

Choose one installation mode. Both modes end with the gateway running, the system tray active, and [BYOM Studio](#byom-studio-and-model-limits) open.

### Quick Start: Double-Click Installer

1. Download `agy-byom-lite.exe` from [GitHub Releases](https://github.com/HaoNgo232/agy-byom-lite/releases/latest).
2. Double-click `agy-byom-lite.exe`. If Windows shows **Windows protected your PC**, click **More info → Run anyway**. Releases are not code-signed yet; compare the download with `SHA256SUMS.txt` from the release if you want to verify it.
3. In BYOM Studio, enter your **Base URL** and **API Key**, click **Fetch Models**, select your models, and click **Save & Sync**.

See [Local Gateway](#local-gateway) and [Transparent Environment Injection](#transparent-environment-injection) for how routing works.

### Quick Start: PowerShell One-Liner

1. Run this command in PowerShell to download the latest release, verify its SHA-256 checksum, and run [`agy-byom install --open-studio`](#agy-byom-install):

```powershell
irm https://raw.githubusercontent.com/HaoNgo232/agy-byom-lite/main/install.ps1 | iex
```

To install a specific release tag:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/HaoNgo232/agy-byom-lite/main/install.ps1))) -Version v1.5.1
```

2. Complete step 3 from [Double-Click Installer](#quick-start-double-click-installer).

## Learn

### Local Gateway

Antigravity sends model discovery and chat requests to Google endpoints. Without a proxy, custom OpenAI-compatible providers never appear in the model picker.

**Local Gateway** runs an HTTP/TLS server on loopback `127.0.0.1:24180`. It injects your enabled models into up to 979 Cloud Code catalog slots and translates OpenAI-compatible requests (up to 256 MiB bodies). Requests for native Gemini and Claude models pass through directly using your Antigravity session.

This unlocks [Transparent Environment Injection](#transparent-environment-injection).

### Transparent Environment Injection

On Windows, Antigravity does not load a login-shell hook at startup. Previously, users had to launch Antigravity through a custom shortcut or `.cmd` wrapper.

**Transparent Environment Injection** writes gateway variables to `HKCU\Environment` and broadcasts `WM_SETTINGCHANGE` while the gateway runs. Launching Antigravity from its normal Start Menu or taskbar icon routes through the gateway automatically. When the gateway stops via Quit or Uninstall, it removes only the variables it wrote, restoring native behavior.

<details>
<summary>Edge cases: opt-out and TLS trust store</summary>

Set [`AGY_BYOM_NO_USER_ENV`](#env-agy-byom-no-user-env) to `1` to disable writes to `HKCU\Environment`.

To keep Antigravity voice dictation and gRPC TLS working with the local dual HTTP/TLS listener, the gateway merges your pre-existing [`SSL_CERT_FILE`](#env-ssl-cert-file) (if any), the Windows ROOT certificate store, and its local CA certificate into `ca-bundle.pem`.

</details>

This unlocks [BYOM Studio and Model Limits](#byom-studio-and-model-limits).

### BYOM Studio and Model Limits

Editing JSON by hand for model limits and API keys is error-prone. An Antigravity session opened before the gateway started also lacks the injected environment.

**BYOM Studio** is the single-provider configuration interface served at [`/studio`](#http-studio) and inside the Antigravity sidecar. It stores one OpenAI-compatible provider in `config.json`, extracts per-model `contextWindow` and `maxTokens` limits on fetch, and toggles Orchestrator mode. Changes auto-save and sync. An **Overview** tab shows gateway health, live usage (requests, tokens, cache hit, latency), context-window fill, circuit breaker state, and recent requests. The interface follows the system light or dark theme and can be switched from the top bar.

If Antigravity started before the gateway wrote `HKCU\Environment`, BYOM Studio displays a **Restart Antigravity** banner backed by [`GET /api/v1/antigravity/status`](#http-antigravity-status) and [`POST /api/v1/antigravity/restart`](#http-antigravity-restart).

This unlocks [System Tray, Auto-Start, and In-App Updates](#system-tray-auto-start-and-in-app-updates).

### System Tray, Auto-Start, and In-App Updates

Users need a visible way to reopen BYOM Studio, restart stale Antigravity sessions, toggle auto-start, and update without reinstalling manually.

**System Tray** runs inside `agy-byom-lite.exe` and writes one auto-start entry under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\AgyByomLite` using [`agy-byom serve --supervise`](#agy-byom-serve). The supervisor restarts the gateway only on non-zero crash exits. Launching `agy-byom-lite.exe` again detects the single-instance mutex and opens BYOM Studio directly.

- **Left-click** opens BYOM Studio.
- **Right-click** opens actions for **Open BYOM Studio**, **Restart Antigravity** (or **Launch Antigravity**), **Start with Windows**, **Check for Updates**, **Uninstall**, and **Quit**.

**In-App Updates** query GitHub Releases, verify the downloaded binary against `SHA256SUMS.txt`, swap the executable via `.exe.old` with rollback on failure, and restart the tray.

This unlocks [Uninstall and Legacy Migration](#uninstall-and-legacy-migration).

### Uninstall and Legacy Migration

Older installs left behind a `BYOM-Lite` Scheduled Task, `agy-byom.vbs`, a Desktop shortcut, `launch-antigravity.cmd`, and `agy-byom-tray.exe`.

**Legacy Migration** runs automatically during [`agy-byom install`](#agy-byom-install) and removes those artifacts while keeping `config.json` intact.

**Uninstall** registers under **Windows Settings → Apps → Installed apps** (`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\AgyByomLite`). Running uninstall from Settings, the tray menu, or [`agy-byom uninstall`](#agy-byom-uninstall) stops the gateway, clears owned environment variables, removes registry entries, removes the CLI shim and Start Menu shortcut, and deletes the plugin. The GUI flow asks separately whether to purge `config.json`.

## Reference

### CLI Commands

The installer places `agy-byom-lite.exe` and the `agy-byom.cmd` shim in `%LOCALAPPDATA%\agy-byom\bin` and adds that folder to your user `PATH`. Run commands as `agy-byom <command>`.

#### `agy-byom serve`
Starts the [Local Gateway](#local-gateway) and [System Tray](#system-tray-auto-start-and-in-app-updates).
- `--port <int>`: Override listen port on `127.0.0.1` (default `24180`).
- `--config <path>`: Path to `config.json`.
- `--supervise`: Run the crash-recovery supervisor loop.
- `--no-tray`: Disable the Windows system tray icon.
- `--open-studio`: Open BYOM Studio after startup and prompt if Antigravity needs a restart.

#### `agy-byom lite status`
Prints the configured provider, enabled models, and Antigravity sync state for [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- `--config <path>`: Path to `config.json`.
- `--json`: Output JSON.

#### `agy-byom lite setup`
Configures the single OpenAI-compatible provider, fetches `/v1/models`, and enables selected models. See [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- `--url <baseUrl>`: Provider base URL (required).
- `--key <apiKey>`: Provider API key.
- `--models <id1,id2>` or `--all`: Enable listed model IDs or all fetched models.
- `--context <int>`: Default `contextWindow` (default `128000`).
- `--max-tokens <int>`: Default `maxTokens` (default `16384`).
- `--sync`: Apply Antigravity sync immediately.

#### `agy-byom lite models`
Enables, disables, or updates limits for existing models in `config.json`. See [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- `--enable <id1,id2>`: Enable listed model IDs.
- `--disable <id3>`: Disable listed model IDs.
- `--model <id>`: Target model for `--context` and `--max-tokens`.
- `--context <int>`: Set `contextWindow`.
- `--max-tokens <int>`: Set `maxTokens`.
- `--sync`: Apply Antigravity sync immediately.

#### `agy-byom sync-antigravity`
Synchronizes `config.json` models with Antigravity settings and [Transparent Environment Injection](#transparent-environment-injection).
- `--remove`: Remove synced entries.
- `--unlock-orchestrator`: Enable or persist Orchestrator mode unlock.

#### `agy-byom install`
Installs `agy-byom-lite.exe`, runs [Legacy Migration](#uninstall-and-legacy-migration), creates the CLI shim, registers auto-start and Installed Apps, installs the plugin, and starts the gateway.
- `--open-studio`: Open BYOM Studio after installation.
- `--sync`: Apply Antigravity sync (default `true`).
- `--unlock-orchestrator`: Persist Orchestrator mode unlock before installing.

#### `agy-byom install-plugin`
Installs the BYOM Studio sidecar plugin, rules, skill, and MCP config into `~/.gemini/config/plugins/agy-byom`. See [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- `--source <dir>`: Load plugin assets from a local directory instead of embedded assets.

#### `agy-byom uninstall`
Removes the installation described in [Uninstall and Legacy Migration](#uninstall-and-legacy-migration).
- `--gui`: Prompt with native Windows confirmation dialogs.
- `--keep-settings`: Keep `customModelsConfig` in Antigravity settings.
- `--purge`: Also delete `config.json`, telemetry data, and the installed plugin.

#### `agy-byom status`
Prints live gateway status and metrics as JSON. See [Local Gateway](#local-gateway).

#### `agy-byom doctor`
Checks `config.json` validation, Antigravity sync state, fallback warnings, and live upstreams. See [Local Gateway](#local-gateway).
- `--json`: Output JSON.

#### `agy-byom agy`
Launches an isolated `agy` CLI session routed through the [Local Gateway](#local-gateway).
- `--model <alias>`: Select a specific model alias.

#### `agy-byom mcp`
Runs the stdio MCP server exposing [Read-Only MCP Tools](#read-only-mcp-tools). See [Local Gateway](#local-gateway).

#### `agy-byom version`
Prints the application version (`-v`, `--version`). See [System Tray, Auto-Start, and In-App Updates](#system-tray-auto-start-and-in-app-updates).

#### `agy-byom help`
Prints CLI usage text (`-h`, `--help`). See [Local Gateway](#local-gateway).

### HTTP Admin Endpoints

All `/api/v1/*` endpoints are bound to loopback and protected against cross-origin browser requests.

- `GET /healthz`: Returns gateway liveness and `uptimeSec`. See [Local Gateway](#local-gateway).
- <a id="http-studio"></a>`GET /studio`: Serves the browser UI for [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- `GET /api/v1/overview`: Returns gateway health, metrics, and sync summary. See [Local Gateway](#local-gateway).
- `GET|PUT|POST /api/v1/config`: Reads or updates `config.json`. See [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- `POST /api/v1/providers/test`: Probes connectivity for the configured provider. See [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- `POST /api/v1/providers/models`: Fetches remote models and token limits. See [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- `POST /api/v1/antigravity/sync`: Applies Antigravity settings sync. See [Transparent Environment Injection](#transparent-environment-injection).
- <a id="http-antigravity-status"></a>`GET /api/v1/antigravity/status`: Reports whether Antigravity is installed, running, and needs a restart. See [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- <a id="http-antigravity-restart"></a>`POST /api/v1/antigravity/restart`: Restarts or launches `Antigravity.exe` with the active gateway environment. See [BYOM Studio and Model Limits](#byom-studio-and-model-limits).
- `POST /api/v1/shutdown`: Stops the running gateway gracefully. See [Uninstall and Legacy Migration](#uninstall-and-legacy-migration).
- `GET /api/v1/events`: Streams live request telemetry via SSE. See [Local Gateway](#local-gateway).
- `POST /api/v1/metrics/reset`: Resets live telemetry counters. See [Local Gateway](#local-gateway).
- `POST /api/v1/breaker/reset`: Resets circuit breaker state. See [Local Gateway](#local-gateway).

### Read-Only MCP Tools

Exposed by [`agy-byom mcp`](#agy-byom-mcp) for inspecting the [Local Gateway](#local-gateway):

- `byom_status`: Live status, active provider, routing, and circuit breaker health.
- `byom_stats`: Token usage, cache hit rate, average latency, and per-model breakdown.
- `byom_routes`: Tier mapping, background guard, multimodal auto-routing, and fallback order.
- `byom_models`: Configured models with optional filters (`provider`, `capability`, `query`) and pagination (`offset`, `limit`).

### Environment Variables

- <a id="env-agy-byom-no-user-env"></a>`AGY_BYOM_NO_USER_ENV`: Set to `1` to disable [Transparent Environment Injection](#transparent-environment-injection).
- <a id="env-ssl-cert-file"></a>`SSL_CERT_FILE`: Points to the combined `ca-bundle.pem` while the gateway runs. Pre-existing values are merged. See [Transparent Environment Injection](#transparent-environment-injection).
- `CLOUD_CODE_URL`, `GOOGLE_GEMINI_BASE_URL`, `AICODE_ENDPOINT_URL`: Loopback gateway base URLs written during [Transparent Environment Injection](#transparent-environment-injection).
- `GEMINI_API_KEY`: Set to `agy-byom-local` only when no `GEMINI_API_KEY` or `GOOGLE_API_KEY` is already defined. See [Transparent Environment Injection](#transparent-environment-injection).

## Guides

### Build from Source on Windows

**End result:** A compiled `agy-byom-lite.exe` built from source with passing tests.

**Assumes:** [Local Gateway](#local-gateway) and **Go 1.26+**.

1. Sync embedded plugin assets:

```powershell
Remove-Item -Recurse -Force internal\plugin\dist -ErrorAction SilentlyContinue
Copy-Item -Recurse -Force plugin internal\plugin\dist
```

2. Optionally embed the Windows icon, manifest, and version resource:

```powershell
go install github.com/tc-hib/go-winres@v0.3.3
go-winres make --in cmd/agy-byom/winres/winres.json --out cmd/agy-byom/rsrc --arch amd64 --product-version 1.5.1 --file-version 1.5.1
```

3. Run all tests and build the GUI executable (omit `-H windowsgui` for a console build):

```powershell
go test ./...
go build -trimpath -ldflags="-s -w -H windowsgui -X agy-byom/internal/version.Version=1.5.1" -o agy-byom-lite.exe ./cmd/agy-byom
```

If GNU `make` is installed, `make build`, `make build-console`, `make test`, and `make clean` run the same steps.

The Studio page (`plugin/sidecars/byom_studio/ui.html`) is styled with Tailwind CSS and daisyUI. Its compiled CSS is inlined into that file and committed, so the Go build does not need Node. After editing the markup or `tools/studio-ui/studio.css`, rebuild the stylesheet:

```powershell
cd tools\studio-ui
npm install
npm run build
```

Then re-sync `internal/plugin/dist` as in step 1 (or run `make ui` if GNU `make` is installed).

## License

Antigravity BYOM Lite is a fork of [agy-byom](https://github.com/minhdevtry/agy-byom) by minhdevtry, maintained at [HaoNgo232/agy-byom-lite](https://github.com/HaoNgo232/agy-byom-lite) by HaoNgo232. It is licensed under the Apache License, Version 2.0. See [`LICENSE`](LICENSE).

Portions derived from upstream `minhdevtry/agy-byom` remain under the MIT License. See [`NOTICE`](NOTICE).
