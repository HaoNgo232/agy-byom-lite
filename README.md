# agy-byom-lite

Local loopback gateway (`127.0.0.1:24180`) and minimal Studio UI for connecting a single OpenAI-compatible provider (such as **9Router**, Ollama, LM Studio, or vLLM) into Google Antigravity (Desktop App 2.0, IDE, and CLI).

## Features

- **Minimal Single-Provider UI (`/studio` & Sidecar):** Enter **Base URL**, **API Key**, click **Fetch Models**, tick the models you want to expose in Antigravity, and **Save & Sync**.
- **Native Models Untouched:** Requests to native Gemini / Claude models pass through directly using your Antigravity session. Selected BYOM models appear alongside them via CloudCode catalog injection.
- **Windows System Tray & Desktop Shortcut:** Custom tray icon (`cmd/agy-byom/tray_windows.go`) with **Open BYOM Studio**, **Launch Antigravity**, and **Quit**; `install` also creates a tinted **Antigravity (BYOM)** shortcut on the Desktop.
- **Agent-Friendly CLI (`agy-byom lite`):** Manage URL, key, enabled models, and `contextWindow` / `maxTokens` directly from the terminal.

## Installation (Windows)

### Quick Install (One-Liner)

Requires [Git](https://git-scm.com/) and [Go](https://go.dev/dl/) 1.22+:

```powershell
irm https://raw.githubusercontent.com/HaoNgo232/agy-byom-lite/main/install.ps1 | iex
```

### Manual Install

#### Prerequisites
- [Go](https://go.dev/dl/) 1.22+
- Google Antigravity installed

### 1. Clone & Build

```powershell
git clone git@github.com:HaoNgo232/agy-byom-lite.git
cd agy-byom-lite

# Sync embedded plugin assets
Remove-Item -Recurse -Force internal\plugin\dist -ErrorAction SilentlyContinue
Copy-Item -Recurse -Force plugin internal\plugin\dist

# Build Windows binary
go build -trimpath -ldflags="-s -w" -o agy-byom.exe .\cmd\agy-byom
```

### 2. Install Binary, Startup Service, Plugin & Desktop Shortcut

```powershell
# Copy binary to User bin directory & add to PATH (optional if running from repo)
$binDir = "$env:LOCALAPPDATA\agy-byom\bin"
New-Item -ItemType Directory -Force -Path $binDir | Out-Null
Copy-Item -Force .\agy-byom.exe "$binDir\agy-byom.exe"

# Install background startup launcher, start gateway, and create Desktop shortcut "Antigravity (BYOM)"
& "$binDir\agy-byom.exe" install

# Install BYOM Studio plugin into ~/.gemini/config/plugins/agy-byom
& "$binDir\agy-byom.exe" install-plugin
```

*(Optional)* To keep the System Tray gateway running independently of terminal sessions and auto-start on Windows logon via Task Scheduler:

```powershell
Copy-Item -Force "$binDir\agy-byom.exe" "$binDir\agy-byom-tray.exe"
$vbs = "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Startup\agy-byom.vbs"
@"
Set WshShell = CreateObject("WScript.Shell")
WshShell.Run """$binDir\agy-byom-tray.exe"" serve", 0, False
"@ | Set-Content -Path $vbs -Encoding ASCII

$action = New-ScheduledTaskAction -Execute "wscript.exe" -Argument "`"$vbs`""
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType Interactive -RunLevel Limited
Register-ScheduledTask -TaskName "BYOM-Lite" -Action $action -Trigger $trigger -Principal $principal -Force | Out-Null
Start-ScheduledTask -TaskName "BYOM-Lite"
```

### 3. Configure Provider & Models

**Option A — Via UI:**
1. Open **http://127.0.0.1:24180/studio** (or click **Open BYOM Studio** from the System Tray icon, or open **BYOM Studio** inside Antigravity).
2. Enter your **Base URL** (e.g. `http://localhost:20128/v1`) and **API Key** → click **Fetch Models**.
3. Tick the models you want shown in Antigravity → click **Save & Sync**.

**Option B — Via CLI:**
```powershell
agy-byom lite setup --url http://localhost:20128/v1 --key sk-... --models model-a,model-b --context 128000 --max-tokens 16384
```

### 4. Launch Antigravity

- Fully quit any running Antigravity instance (including from the System Tray).
- Double-click the **`Antigravity (BYOM)`** shortcut on your Desktop (tinted purple icon) — or click **Launch Antigravity** from the **BYOM Lite** tray icon.

## CLI Quick Reference

```powershell
# Inspect current provider, enabled models, context window, and sync status
agy-byom lite status [--json]

# Configure provider, fetch /v1/models, enable selected models, and sync
agy-byom lite setup --url http://localhost:20128/v1 --key sk-... --models model-a,model-b --context 128000 --max-tokens 16384

# Enable/disable models or update contextWindow / maxTokens
agy-byom lite models --enable model-c --disable model-a
agy-byom lite models --model model-c --context 200000 --max-tokens 32768

# Run gateway manually (Windows shows System Tray unless --no-tray is passed)
agy-byom serve [--no-tray]

# Uninstall service, Desktop shortcut, and settings (--purge also deletes config vault & plugin)
agy-byom uninstall [--purge]
```
