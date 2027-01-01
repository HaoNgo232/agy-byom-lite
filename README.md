# Antigravity BYOM Lite

Connect a single OpenAI-compatible provider (such as **9Router**, Ollama, LM Studio, or vLLM) to Google Antigravity via a tiny local gateway (`127.0.0.1:24180`) and minimal Studio UI. Native Gemini and Claude models continue to pass through untouched.

## Quick Install (Windows)

No Go or Git required.

### Option 1: Download & Double-Click (Recommended)

1. Download **`agy-byom-lite.exe`** from [GitHub Releases](https://github.com/HaoNgo232/agy-byom-lite/releases/latest).
2. Double-click **`agy-byom-lite.exe`**. It installs itself, starts the background gateway and system tray icon, and opens BYOM Studio.

### Option 2: PowerShell One-Liner

Downloads the latest release, verifies its SHA-256 checksum, and runs the installer:

```powershell
irm https://raw.githubusercontent.com/HaoNgo232/agy-byom-lite/main/install.ps1 | iex
```

To install a specific release tag:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/HaoNgo232/agy-byom-lite/main/install.ps1))) -Version v1.5.0
```

## Everyday Use

- **Use your normal Antigravity icon.** There is no extra BYOM Desktop shortcut to manage — launching Antigravity as usual picks up your configured models.
- **First run:** BYOM Studio opens automatically at `http://127.0.0.1:24180/studio`. Enter your **Base URL** (for example `http://localhost:20128/v1`) and **API Key**, click **Fetch Models**, tick the models you want, and click **Save & Sync**.
- **Restart banner:** If Antigravity was already running before a configuration or gateway update, Studio displays a **Restart Antigravity** banner so stale sessions can be refreshed in one click.
- **System Tray:**
  - **Left-click** — Open BYOM Studio.
  - **Right-click** — **Open Studio**, **Restart Antigravity**, **Start with Windows**, **Check for Updates**, **Uninstall**, or **Quit**.
- **Uninstall:** Remove **Antigravity BYOM Lite** from **Windows Settings → Apps → Installed apps**, choose **Uninstall** from the tray menu, or run `agy-byom uninstall` (add `--purge` to also delete your saved config, metrics, and plugin).

## CLI Reference

```powershell
# Inspect current provider, enabled models, and Antigravity sync state
agy-byom lite status [--json]

# Configure provider, fetch /v1/models, enable selected models, and sync
agy-byom lite setup --url http://localhost:20128/v1 --key sk-... --models model-a,model-b --context 128000 --max-tokens 16384

# Enable/disable models or tune contextWindow / maxTokens
agy-byom lite models --enable model-c --disable model-a
agy-byom lite models --model model-c --context 200000 --max-tokens 32768

# Run gateway manually (--no-tray hides the Windows tray icon; --supervise enables crash recovery)
agy-byom serve [--no-tray] [--supervise]

# Health check, live status, and uninstall
agy-byom doctor [--json]
agy-byom status
agy-byom uninstall [--purge]
```

## Building from Source (Developers)

Requires **Go 1.26+**.

```powershell
# Sync embedded plugin assets
Remove-Item -Recurse -Force internal\plugin\dist -ErrorAction SilentlyContinue
Copy-Item -Recurse -Force plugin internal\plugin\dist

# Optional: embed Windows icon, manifest, and version metadata
go install github.com/tc-hib/go-winres@latest
go-winres make --in cmd/agy-byom/winres/winres.json --out cmd/agy-byom/rsrc --arch amd64 --product-version 1.5.0 --file-version 1.5.0

# Run tests and build GUI executable (or omit -H windowsgui for a console build)
go test ./...
go build -trimpath -ldflags="-s -w -H windowsgui -X agy-byom/internal/version.Version=1.5.0" -o agy-byom-lite.exe ./cmd/agy-byom
```

If you have GNU `make` installed, `make build`, `make build-console`, `make test`, and `make clean` are also available.
