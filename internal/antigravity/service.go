package antigravity

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// InstallService installs agy-byom as a user-level background daemon for the
// current OS (Linux systemd --user, macOS LaunchAgent, Windows Startup script).
func InstallService(binaryPath string) (string, error) {
	if binaryPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		binaryPath = exe
	}
	absBin, err := filepath.Abs(binaryPath)
	if err != nil {
		return "", err
	}

	switch runtime.GOOS {
	case "linux":
		return installSystemdUser(absBin)
	case "darwin":
		return installLaunchAgent(absBin)
	case "windows":
		return installWindowsStartup(absBin)
	default:
		return "", fmt.Errorf("unsupported OS %q for automatic service installation", runtime.GOOS)
	}
}

func UninstallService() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "linux":
		_ = exec.Command("systemctl", "--user", "disable", "--now", "agy-byom.service").Run()
		unitPath := filepath.Join(home, ".config", "systemd", "user", "agy-byom.service")
		_ = os.Remove(unitPath)
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		return "Removed systemd --user unit: " + unitPath, nil
	case "darwin":
		plistPath := filepath.Join(home, "Library", "LaunchAgents", "io.agy.byom.plist")
		uid := strconv.Itoa(os.Getuid())
		_ = exec.Command("launchctl", "bootout", "gui/"+uid, plistPath).Run()
		_ = exec.Command("launchctl", "unload", plistPath).Run()
		_ = os.Remove(plistPath)
		return "Removed LaunchAgent: " + plistPath, nil
	case "windows":
		appData := os.Getenv("APPDATA")
		vbsPath := filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "agy-byom.vbs")
		_ = os.Remove(vbsPath)
		if home != "" {
			_ = os.Remove(filepath.Join(home, "Desktop", "Antigravity (BYOM).lnk"))
		}
		if appData != "" {
			_ = os.Remove(filepath.Join(appData, "agy-byom", "antigravity-byom.ico"))
		}
		_ = exec.Command("schtasks", "/Delete", "/TN", "BYOM-Lite", "/F").Run()
		return "Removed Windows Startup launcher: " + vbsPath + " (stop any running agy-byom.exe from Task Manager if needed)", nil
	default:
		return "", fmt.Errorf("unsupported OS %q", runtime.GOOS)
	}
}

var runServiceCmd = func(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

func formatServiceCmdOutput(out []byte) string {
	return strings.Join(strings.Fields(strings.TrimSpace(string(out))), " ")
}

func wrapServiceCmdErr(unitKind, path, cmdDesc string, out []byte, err error, hint string) error {
	if detail := formatServiceCmdOutput(out); detail != "" {
		return fmt.Errorf("wrote %s at %s, but %q failed (%w: %s); %s", unitKind, path, cmdDesc, err, detail, hint)
	}
	return fmt.Errorf("wrote %s at %s, but %q failed (%w); %s", unitKind, path, cmdDesc, err, hint)
}

func installSystemdUser(absBin string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		return "", err
	}
	unitPath := filepath.Join(unitDir, "agy-byom.service")
	content := fmt.Sprintf(`[Unit]
Description=Antigravity BYOM Local Gateway (agy-byom)
After=network-online.target

[Service]
Type=simple
ExecStart=%s serve
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=default.target
`, quoteSystemdArg(absBin))
	if err := os.WriteFile(unitPath, []byte(content), 0o644); err != nil {
		return "", err
	}
	if out, err := runServiceCmd("systemctl", "--user", "daemon-reload"); err != nil {
		return "", wrapServiceCmdErr(
			"systemd user unit",
			unitPath,
			"systemctl --user daemon-reload",
			out,
			err,
			`ensure a systemd --user session is active or start the gateway manually with "agy-byom serve"`,
		)
	}
	if out, err := runServiceCmd("systemctl", "--user", "enable", "agy-byom.service"); err != nil {
		return "", wrapServiceCmdErr(
			"systemd user unit",
			unitPath,
			"systemctl --user enable agy-byom.service",
			out,
			err,
			`check "systemctl --user status agy-byom.service" or start the gateway manually with "agy-byom serve"`,
		)
	}
	if out, err := runServiceCmd("systemctl", "--user", "restart", "agy-byom.service"); err != nil {
		return "", wrapServiceCmdErr(
			"systemd user unit",
			unitPath,
			"systemctl --user restart agy-byom.service",
			out,
			err,
			`check "systemctl --user status agy-byom.service" and "journalctl --user -u agy-byom.service", or start the gateway manually with "agy-byom serve"`,
		)
	}
	return fmt.Sprintf("Installed and enabled systemd user service at %s", unitPath), nil
}

func installLaunchAgent(absBin string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	logDir := filepath.Join(home, "Library", "Logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return "", err
	}
	logPath := filepath.Join(logDir, "agy-byom.log")
	plistPath := filepath.Join(dir, "io.agy.byom.plist")
	content := buildLaunchAgentPlist(absBin, logPath)
	if err := os.WriteFile(plistPath, []byte(content), 0o644); err != nil {
		return "", err
	}
	uid := strconv.Itoa(os.Getuid())
	// Best-effort teardown of any previously loaded agent before bootstrapping.
	_, _ = runServiceCmd("launchctl", "bootout", "gui/"+uid, plistPath)
	_, _ = runServiceCmd("launchctl", "unload", plistPath)
	if bootOut, bootErr := runServiceCmd("launchctl", "bootstrap", "gui/"+uid, plistPath); bootErr != nil {
		if loadOut, loadErr := runServiceCmd("launchctl", "load", plistPath); loadErr != nil {
			bootDesc := bootErr.Error()
			if d := formatServiceCmdOutput(bootOut); d != "" {
				bootDesc = fmt.Sprintf("%v: %s", bootErr, d)
			}
			if d := formatServiceCmdOutput(loadOut); d != "" {
				return "", fmt.Errorf(
					"wrote LaunchAgent plist at %s (logs: %s), but launchctl failed (bootstrap: %s; load fallback: %w: %s); run \"launchctl bootstrap gui/%s %s\" from a logged-in macOS GUI session or start the gateway manually with \"agy-byom serve\"",
					plistPath, logPath, bootDesc, loadErr, d, uid, plistPath,
				)
			}
			return "", fmt.Errorf(
				"wrote LaunchAgent plist at %s (logs: %s), but launchctl failed (bootstrap: %s; load fallback: %w); run \"launchctl bootstrap gui/%s %s\" from a logged-in macOS GUI session or start the gateway manually with \"agy-byom serve\"",
				plistPath, logPath, bootDesc, loadErr, uid, plistPath,
			)
		}
	}
	return fmt.Sprintf("Installed and loaded LaunchAgent at %s (logs: %s)", plistPath, logPath), nil
}

func buildLaunchAgentPlist(absBin, logPath string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>io.agy.byom</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>%s</string>
  <key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, xmlEscape(absBin), xmlEscape(logPath), xmlEscape(logPath))
}

func installWindowsStartup(absBin string) (string, error) {
	appData := os.Getenv("APPDATA")
	if strings.TrimSpace(appData) == "" {
		return "", fmt.Errorf("APPDATA environment variable not set")
	}
	dir := filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	vbsPath := filepath.Join(dir, "agy-byom.vbs")
	content := buildWindowsStartupVBS(absBin)
	if err := os.WriteFile(vbsPath, []byte(content), 0o644); err != nil {
		return "", err
	}
	// Start background gateway immediately so Windows users don't need to log out/in first.
	if err := exec.Command("wscript.exe", vbsPath).Start(); err != nil {
		_ = exec.Command(absBin, "serve").Start()
	}
	shortcutMsg := setupWindowsDesktopShortcut(appData)
	if shortcutMsg != "" {
		return fmt.Sprintf("Installed and started Windows Startup launcher at %s; %s", vbsPath, shortcutMsg), nil
	}
	return fmt.Sprintf("Installed and started Windows Startup launcher at %s", vbsPath), nil
}

func setupWindowsDesktopShortcut(appData string) string {
	psScript := `
$ErrorActionPreference = 'SilentlyContinue'
$appData = $env:APPDATA
$byomDir = Join-Path $appData 'agy-byom'
New-Item -ItemType Directory -Force -Path $byomDir | Out-Null
$icoOut = Join-Path $byomDir 'antigravity-byom.ico'
$agyCandidates = @(
  "$env:LOCALAPPDATA\Programs\Antigravity\Antigravity.exe",
  "$env:LOCALAPPDATA\Antigravity\Antigravity.exe",
  "$env:ProgramFiles\Antigravity\Antigravity.exe"
)
$agyExe = $agyCandidates | Where-Object { Test-Path $_ } | Select-Object -First 1
if ($agyExe) {
  Add-Type -AssemblyName System.Drawing
  $srcIcon = [System.Drawing.Icon]::ExtractAssociatedIcon($agyExe)
  $srcBmp = $srcIcon.ToBitmap()
  $size = 48
  $bmp = New-Object System.Drawing.Bitmap $size, $size
  $g = [System.Drawing.Graphics]::FromImage($bmp)
  $g.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
  $g.DrawImage($srcBmp, 0, 0, $size, $size)
  $g.Dispose()
  for ($y = 0; $y -lt $bmp.Height; $y++) {
    for ($x = 0; $x -lt $bmp.Width; $x++) {
      $c = $bmp.GetPixel($x, $y)
      if ($c.A -gt 10) {
        $r = [Math]::Min(255, [int]($c.R * 0.55 + $c.B * 0.55 + 50))
        $gVal = [Math]::Min(255, [int]($c.G * 0.35))
        $b = [Math]::Min(255, [int]($c.B * 0.85 + $c.R * 0.2 + 40))
        $bmp.SetPixel($x, $y, [System.Drawing.Color]::FromArgb($c.A, $r, $gVal, $b))
      }
    }
  }
  $g2 = [System.Drawing.Graphics]::FromImage($bmp)
  $g2.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
  $badgeBrush = New-Object System.Drawing.SolidBrush ([System.Drawing.Color]::FromArgb(255, 16, 185, 129))
  $borderPen = New-Object System.Drawing.Pen ([System.Drawing.Color]::White), 2
  $g2.FillEllipse($badgeBrush, $size - 16, $size - 16, 14, 14)
  $g2.DrawEllipse($borderPen, $size - 16, $size - 16, 14, 14)
  $g2.Dispose(); $badgeBrush.Dispose(); $borderPen.Dispose()
  $msPng = New-Object System.IO.MemoryStream
  $bmp.Save($msPng, [System.Drawing.Imaging.ImageFormat]::Png)
  $pngBytes = $msPng.ToArray()
  $msPng.Dispose(); $bmp.Dispose(); $srcBmp.Dispose(); $srcIcon.Dispose()
  $fs = [System.IO.File]::Create($icoOut)
  $bw = New-Object System.IO.BinaryWriter $fs
  $bw.Write([uint16]0); $bw.Write([uint16]1); $bw.Write([uint16]1)
  $bw.Write([byte]$size); $bw.Write([byte]$size); $bw.Write([byte]0); $bw.Write([byte]0)
  $bw.Write([uint16]1); $bw.Write([uint16]32)
  $bw.Write([uint32]$pngBytes.Length); $bw.Write([uint32]22)
  $bw.Write($pngBytes)
  $bw.Close(); $fs.Close()
}
$desktop = [Environment]::GetFolderPath('Desktop')
$lnkPath = Join-Path $desktop 'Antigravity (BYOM).lnk'
$ws = New-Object -ComObject WScript.Shell
$sc = $ws.CreateShortcut($lnkPath)
$sc.TargetPath = Join-Path $byomDir 'launch-antigravity.cmd'
$sc.WorkingDirectory = $byomDir
if (Test-Path $icoOut) { $sc.IconLocation = "$icoOut,0" }
$sc.WindowStyle = 7
$sc.Description = 'Launch Antigravity with BYOM Lite models'
$sc.Save()
`
	if err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", psScript).Run(); err != nil {
		return ""
	}
	return "created Desktop shortcut Antigravity (BYOM).lnk"
}

func buildWindowsStartupVBS(absBin string) string {
	escaped := strings.ReplaceAll(absBin, `"`, `""`)
	return fmt.Sprintf("Set WshShell = CreateObject(\"WScript.Shell\")\r\nWshShell.Run \"\"\"%s\"\" serve\", 0, False\r\n", escaped)
}

func quoteSystemdArg(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + replacer.Replace(s) + `"`
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}
