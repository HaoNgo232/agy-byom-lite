# agy-byom-lite

Local loopback gateway (`127.0.0.1:24180`) and minimal Studio UI for connecting a single OpenAI-compatible provider (such as **9Router**, Ollama, LM Studio, or vLLM) into Google Antigravity (Desktop App 2.0, IDE, and CLI).

## Features

- **Minimal Single-Provider UI (`/studio` & Sidecar):** Enter **Base URL**, **API Key**, click **Fetch Models**, tick the models you want to expose in Antigravity, and **Save & Sync**.
- **Native Models Untouched:** Requests to native Gemini / Claude models pass through directly using your Antigravity session. Selected BYOM models appear alongside them via CloudCode catalog injection.
- **Windows System Tray:** Custom tray icon (`cmd/agy-byom/tray_windows.go`) with quick actions: **Open BYOM Studio**, **Launch Antigravity**, and **Quit**.
- **Agent-Friendly CLI (`agy-byom lite`):** Manage URL, key, enabled models, and `contextWindow` / `maxTokens` directly from the terminal.

## Build

```powershell
# Sync embedded plugin assets
Remove-Item -Recurse -Force internal\plugin\dist -ErrorAction SilentlyContinue
Copy-Item -Recurse -Force plugin internal\plugin\dist

# Build Windows binary
go build -trimpath -ldflags="-s -w" -o agy-byom.exe .\cmd\agy-byom
```

## CLI Quick Reference

```powershell
# Inspect current provider, enabled models, context window, and sync status
agy-byom lite status [--json]

# Configure provider, fetch /v1/models, enable selected models, and sync
agy-byom lite setup --url http://localhost:20128/v1 --key sk-... --models model-a,model-b --context 128000 --max-tokens 16384

# Enable/disable models or update contextWindow / maxTokens
agy-byom lite models --enable model-c --disable model-a
agy-byom lite models --model model-c --context 200000 --max-tokens 32768

# Run gateway (Windows shows System Tray unless --no-tray is passed)
agy-byom serve [--no-tray]

# Install / uninstall background integration & plugin
agy-byom install
agy-byom install-plugin
agy-byom uninstall [--purge]
```

## Windows Notes

- On **Antigravity Desktop App 2.0**, launch Antigravity via `%APPDATA%\agy-byom\launch-antigravity.cmd` (or **Launch Antigravity** from the System Tray menu) so `CLOUD_CODE_URL` and `GOOGLE_GEMINI_BASE_URL` point to `http://127.0.0.1:24180`.
- For persistent background startup independent of terminal sessions, run `agy-byom-tray.exe serve` via a Windows Scheduled Task at logon.
