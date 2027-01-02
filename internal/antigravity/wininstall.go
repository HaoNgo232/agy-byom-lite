package antigravity

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	autoStartRunKey     = `Software\Microsoft\Windows\CurrentVersion\Run`
	autoStartValueName  = "AgyByomLite"
	uninstallSubKey     = `Software\Microsoft\Windows\CurrentVersion\Uninstall\AgyByomLite`
	installedDisplay    = "Antigravity BYOM Lite"
	installedPublisher  = "minhdevtry/agy-byom (fork by HaoNgo232)"
	canonicalExeName    = "agy-byom-lite.exe"
	cliShimName         = "agy-byom.cmd"
	startMenuLnkName    = "Antigravity BYOM Lite.lnk"
	legacyTaskName      = "BYOM-Lite"
	legacyStartupVBS    = "agy-byom.vbs"
	legacyDesktopLnk    = "Antigravity (BYOM).lnk"
	legacyIconName      = "antigravity-byom.ico"
	legacyLaunchCmdName = "launch-antigravity.cmd"
	legacyTrayExeName   = "agy-byom-tray.exe"
	legacyExeName       = "agy-byom.exe"
)

// Injectable hooks so unit tests never mutate the real Windows Registry or Start Menu.
var (
	regReadRunValue    = readRunValueRegistry
	regWriteRunValue   = writeRunValueRegistry
	regDeleteRunValue  = deleteRunValueRegistry
	regWriteUninstall  = writeUninstallRegistry
	regDeleteUninstall = deleteUninstallRegistry
	createShortcutFn   = createStartMenuShortcutWindows
	deleteSchTaskFn    = deleteLegacySchTaskWindows
)

func init() {
	if testing.Testing() {
		regReadRunValue = func(string) (string, bool, error) { return "", false, nil }
		regWriteRunValue = func(string, string) error { return nil }
		regDeleteRunValue = func(string) error { return nil }
		regWriteUninstall = func(uninstallEntry) error { return nil }
		regDeleteUninstall = func() error { return nil }
		createShortcutFn = func(string, string) error { return nil }
		deleteSchTaskFn = func(string) bool { return false }
	}
}

type uninstallEntry struct {
	DisplayName     string
	DisplayVersion  string
	Publisher       string
	DisplayIcon     string
	UninstallString string
	InstallLocation string
	NoModify        uint32
	NoRepair        uint32
}

// CanonicalBinDir returns %LOCALAPPDATA%\agy-byom\bin.
func CanonicalBinDir() (string, error) {
	local := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if local == "" {
		return "", errors.New("LOCALAPPDATA environment variable not set")
	}
	return filepath.Join(local, "agy-byom", "bin"), nil
}

// CanonicalExePath returns %LOCALAPPDATA%\agy-byom\bin\agy-byom-lite.exe.
func CanonicalExePath() (string, error) {
	binDir, err := CanonicalBinDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(binDir, canonicalExeName), nil
}

func formatAutoStartCommand(binPath string) string {
	clean := strings.Trim(strings.TrimSpace(binPath), `"`)
	return fmt.Sprintf(`"%s" serve --supervise`, clean)
}

// InstallAutoStart writes HKCU\...\Run\AgyByomLite = "<binPath>" serve --supervise.
func InstallAutoStart(binPath string) error {
	clean := strings.TrimSpace(binPath)
	if clean == "" {
		return errors.New("binary path is empty")
	}
	return regWriteRunValue(autoStartValueName, formatAutoStartCommand(clean))
}

// RemoveAutoStart deletes HKCU\...\Run\AgyByomLite if present.
func RemoveAutoStart() error {
	return regDeleteRunValue(autoStartValueName)
}

// IsAutoStartEnabled reports whether HKCU\...\Run\AgyByomLite is present.
func IsAutoStartEnabled() bool {
	val, ok, err := regReadRunValue(autoStartValueName)
	return err == nil && ok && strings.TrimSpace(val) != ""
}

// RegisterInstalledApp registers agy-byom-lite under HKCU Uninstall so it
// appears in Windows Installed Apps / Add or Remove Programs.
func RegisterInstalledApp(binPath, appVersion string) error {
	clean := strings.Trim(strings.TrimSpace(binPath), `"`)
	if clean == "" {
		return errors.New("binary path is empty")
	}
	return regWriteUninstall(uninstallEntry{
		DisplayName:     installedDisplay,
		DisplayVersion:  strings.TrimSpace(appVersion),
		Publisher:       installedPublisher,
		DisplayIcon:     fmt.Sprintf(`"%s",0`, clean),
		UninstallString: fmt.Sprintf(`"%s" uninstall --gui`, clean),
		InstallLocation: filepath.Dir(clean),
		NoModify:        1,
		NoRepair:        1,
	})
}

// UnregisterInstalledApp deletes HKCU\...\Uninstall\AgyByomLite if present.
func UnregisterInstalledApp() error {
	return regDeleteUninstall()
}

// normalizeWinPathEntry trims whitespace and trailing path separators (except
// drive roots like "C:\") so case-insensitive PATH membership checks work.
func normalizeWinPathEntry(p string) string {
	p = strings.TrimSpace(p)
	for len(p) > 3 && (strings.HasSuffix(p, `\`) || strings.HasSuffix(p, "/")) {
		p = p[:len(p)-1]
	}
	return p
}

// planPathAdd returns cur with dir appended (if not already present,
// case-insensitively). Empty segments are dropped so no duplicate semicolons
// are introduced.
func planPathAdd(cur, dir string) (next string, changed bool) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return cur, false
	}
	normDir := normalizeWinPathEntry(trimmed)
	var parts []string
	for _, seg := range strings.Split(cur, ";") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if strings.EqualFold(normalizeWinPathEntry(seg), normDir) {
			return cur, false
		}
		parts = append(parts, seg)
	}
	parts = append(parts, trimmed)
	return strings.Join(parts, ";"), true
}

// planPathRemove returns cur with every segment matching dir removed
// (case-insensitively, ignoring trailing separators).
func planPathRemove(cur, dir string) (next string, changed bool) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return cur, false
	}
	normDir := normalizeWinPathEntry(trimmed)
	var parts []string
	removed := false
	for _, seg := range strings.Split(cur, ";") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if strings.EqualFold(normalizeWinPathEntry(seg), normDir) {
			removed = true
			continue
		}
		parts = append(parts, seg)
	}
	if !removed {
		return cur, false
	}
	return strings.Join(parts, ";"), true
}

// AddDirToUserPath adds dir to HKCU\Environment\Path preserving REG_EXPAND_SZ
// and broadcasts WM_SETTINGCHANGE.
func AddDirToUserPath(dir string) error {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return nil
	}
	user, err := readWinEnv(false, []string{"Path"})
	if err != nil {
		return fmt.Errorf("read user Path: %w", err)
	}
	next, changed := planPathAdd(user["Path"], trimmed)
	if !changed {
		return nil
	}
	if err := writeWinEnv([]winEnvChange{{Name: "Path", Value: next}}); err != nil {
		return fmt.Errorf("write user Path: %w", err)
	}
	return nil
}

// RemoveDirFromUserPath removes dir from HKCU\Environment\Path preserving
// REG_EXPAND_SZ and broadcasts WM_SETTINGCHANGE.
func RemoveDirFromUserPath(dir string) error {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return nil
	}
	user, err := readWinEnv(false, []string{"Path"})
	if err != nil {
		return fmt.Errorf("read user Path: %w", err)
	}
	next, changed := planPathRemove(user["Path"], trimmed)
	if !changed {
		return nil
	}
	if err := writeWinEnv([]winEnvChange{{Name: "Path", Value: next}}); err != nil {
		return fmt.Errorf("write user Path: %w", err)
	}
	return nil
}

// WriteCLIShim writes agy-byom.cmd in binDir forwarding CLI invocations to
// exeName in the same directory, waiting for completion and preserving exit code.
func WriteCLIShim(binDir, exeName string) error {
	if strings.TrimSpace(binDir) == "" {
		return errors.New("binDir is empty")
	}
	if strings.TrimSpace(exeName) == "" {
		return errors.New("exeName is empty")
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	shimPath := filepath.Join(binDir, cliShimName)
	content := fmt.Sprintf("@echo off\r\nstart \"\" /B /WAIT \"%%~dp0%s\" %%*\r\nexit /b %%ERRORLEVEL%%\r\n", exeName)
	return os.WriteFile(shimPath, []byte(content), 0o644)
}

func startMenuShortcutPath() (string, error) {
	appData := strings.TrimSpace(os.Getenv("APPDATA"))
	if appData == "" {
		return "", errors.New("APPDATA environment variable not set")
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", startMenuLnkName), nil
}

// CreateStartMenuShortcut creates %APPDATA%\Microsoft\Windows\Start Menu\Programs\Antigravity BYOM Lite.lnk.
func CreateStartMenuShortcut(binPath string) error {
	clean := strings.Trim(strings.TrimSpace(binPath), `"`)
	if clean == "" {
		return errors.New("binary path is empty")
	}
	lnkPath, err := startMenuShortcutPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(lnkPath), 0o755); err != nil {
		return err
	}
	return createShortcutFn(lnkPath, clean)
}

// RemoveStartMenuShortcut removes the Start Menu shortcut if present.
func RemoveStartMenuShortcut() error {
	lnkPath, err := startMenuShortcutPath()
	if err != nil {
		return err
	}
	if err := os.Remove(lnkPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func legacyArtifactPaths() []string {
	var paths []string
	seen := make(map[string]bool)
	add := func(p string) {
		if p == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(p))
		if seen[key] {
			return
		}
		seen[key] = true
		paths = append(paths, p)
	}

	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		add(filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup", legacyStartupVBS))
		add(filepath.Join(appData, "agy-byom", legacyIconName))
		add(filepath.Join(appData, "agy-byom", legacyLaunchCmdName))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, "Desktop", legacyDesktopLnk))
	}
	if oneDrive := strings.TrimSpace(os.Getenv("OneDrive")); oneDrive != "" {
		add(filepath.Join(oneDrive, "Desktop", legacyDesktopLnk))
	}
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		binDir := filepath.Join(local, "agy-byom", "bin")
		add(filepath.Join(binDir, legacyTrayExeName))
		add(filepath.Join(binDir, legacyExeName))
	}
	return paths
}

// CleanupLegacyInstall removes artifacts from older agy-byom / BYOM-Lite
// installs (Scheduled Task, VBS startup, Desktop shortcut, icon, .cmd launcher,
// old binaries) and NEVER touches config.json.
func CleanupLegacyInstall() []string {
	var removed []string
	if deleteSchTaskFn(legacyTaskName) {
		removed = append(removed, "Scheduled Task: "+legacyTaskName)
	}
	for _, p := range legacyArtifactPaths() {
		if err := os.Remove(p); err == nil {
			removed = append(removed, p)
		}
	}
	return removed
}
