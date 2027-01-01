//go:build windows

package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"agy-byom/internal/antigravity"
	"agy-byom/internal/config"
	"agy-byom/internal/version"
)

const (
	th32csSnapProcess = 0x00000002
	processTerminate  = 0x0001
	processStaleAgy    = "agy-byom-lite.exe"
	processStaleTray   = "agy-byom-tray.exe"
	processStaleLegacy = "agy-byom.exe"
)

func normalizeWindowsPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, "/", `\`)
	p = filepath.Clean(p)
	for len(p) > 3 && strings.HasSuffix(p, `\`) {
		p = p[:len(p)-1]
	}
	return strings.ToLower(p)
}

func isSameWindowsPath(a, b string) bool {
	na, nb := normalizeWindowsPath(a), normalizeWindowsPath(b)
	return na != "" && na == nb
}

func runDoubleClickEntry() error {
	exe, err := os.Executable()
	if err == nil {
		version.CleanupOldBinary(exe)
	}
	canonicalExe, canonErr := antigravity.CanonicalExePath()
	if canonErr == nil && exe != "" && isSameWindowsPath(exe, canonicalExe) {
		cfg := config.DefaultConfig()
		if store, serr := config.NewStore(""); serr == nil {
			cfg = store.Get()
		}
		base := antigravity.EndpointBase(cfg)
		if isGatewayHealthy(base, 1500*time.Millisecond) {
			openURL(base + "/studio")
			return nil
		}
		return cmdServe([]string{"--supervise", "--open-studio"})
	}
	return runSelfInstall(true, true, true)
}

func runSelfInstall(openStudio, syncAgy, guiMode bool) error {
	fail := func(err error) error {
		if guiMode {
			messageBox("Antigravity BYOM Lite", fmt.Sprintf("Cài đặt thất bại:\n%v", err), mbOK|mbIconError)
		}
		return err
	}

	srcExe, err := os.Executable()
	if err != nil {
		return fail(fmt.Errorf("resolve current executable: %w", err))
	}
	canonicalExe, err := antigravity.CanonicalExePath()
	if err != nil {
		return fail(fmt.Errorf("resolve install path: %w", err))
	}
	binDir := filepath.Dir(canonicalExe)

	store, storeErr := config.NewStore("")
	cfg := config.DefaultConfig()
	if storeErr == nil {
		cfg = store.Get()
	}
	base := antigravity.EndpointBase(cfg)

	// 1. Stop any running gateway gracefully, with safe exact-name fallback.
	stopRunningGateway(base)

	// 2. Clean legacy artifacts (keeps config.json intact).
	antigravity.CleanupLegacyInstall()

	// 3. Copy executable to canonical path (if different).
	if err := copyExeToCanonical(srcExe, canonicalExe); err != nil {
		return fail(fmt.Errorf("install binary to %s: %w", canonicalExe, err))
	}

	// 4. Write CLI shim and add binDir to user Path.
	if err := antigravity.WriteCLIShim(binDir, "agy-byom-lite.exe"); err != nil {
		return fail(fmt.Errorf("write CLI shim: %w", err))
	}
	if err := antigravity.AddDirToUserPath(binDir); err != nil {
		fmt.Fprintf(os.Stderr, "! Warning: update user PATH: %v\n", err)
	}

	// 5. Install embedded plugin and rewrite mcp_config.json command to canonicalExe.
	if err := installPluginWithBinary("", canonicalExe); err != nil {
		return fail(fmt.Errorf("install plugin: %w", err))
	}

	// 6. Auto-start, Windows Installed Apps registration, Start Menu shortcut.
	if err := antigravity.InstallAutoStart(canonicalExe); err != nil {
		return fail(fmt.Errorf("enable auto-start: %w", err))
	}
	if err := antigravity.RegisterInstalledApp(canonicalExe, version.Version); err != nil {
		fmt.Fprintf(os.Stderr, "! Warning: register installed app: %v\n", err)
	}
	if err := antigravity.CreateStartMenuShortcut(canonicalExe); err != nil {
		fmt.Fprintf(os.Stderr, "! Warning: create Start Menu shortcut: %v\n", err)
	}

	// 7. Initialize config.json if missing and optionally sync Antigravity.
	if storeErr == nil && !store.Exists() {
		if err := store.Save(store.Get()); err != nil {
			fmt.Fprintf(os.Stderr, "! Warning: initialize config vault: %v\n", err)
		} else {
			fmt.Printf("✓ Initialized 0600 config vault: %s\n", store.Path())
		}
	}
	if syncAgy && storeErr == nil {
		if st, serr := antigravity.ApplySync(store.Get()); serr == nil {
			fmt.Printf("✓ Antigravity integration active (%d models synced, %s)\n", len(st.SyncedKeys), st.SettingsPath)
		} else {
			fmt.Fprintf(os.Stderr, "! Antigravity sync note: %v\n", serr)
		}
	}

	// 8. Launch gateway supervisor detached and wait briefly for /healthz.
	serveArgs := []string{"serve", "--supervise"}
	if openStudio {
		serveArgs = append(serveArgs, "--open-studio")
	}
	if err := spawnDetached(canonicalExe, serveArgs...); err != nil {
		return fail(fmt.Errorf("start gateway: %w", err))
	}
	waitForGatewayOnline(base, 5*time.Second)

	fmt.Printf("✓ Installed Antigravity BYOM Lite v%s to %s\n", version.Version, canonicalExe)
	return nil
}

func cmdUninstallGUI() error {
	ans := messageBox(
		"Antigravity BYOM Lite",
		"Bạn có chắc muốn gỡ cài đặt Antigravity BYOM Lite?",
		mbYesNo|mbIconQuestion,
	)
	if ans != idYes {
		return nil
	}
	ansPurge := messageBox(
		"Antigravity BYOM Lite",
		"Xoá luôn cấu hình đã lưu (Base URL, API key, danh sách model)?\n\nChọn 'No' để giữ lại cấu hình nếu bạn muốn cài lại sau.",
		mbYesNoCancel|mbIconQuestion,
	)
	if ansPurge == idCancel {
		return nil
	}
	purge := ansPurge == idYes

	store, storeErr := config.NewStore("")
	cfg := config.DefaultConfig()
	if storeErr == nil {
		cfg = store.Get()
	}
	stopRunningGateway(antigravity.EndpointBase(cfg))

	_ = antigravity.ReleaseWindowsUserEnv(cfg)
	_ = antigravity.RemoveAutoStart()
	_ = antigravity.UnregisterInstalledApp()
	binDir, binErr := antigravity.CanonicalBinDir()
	if binErr == nil {
		_ = antigravity.RemoveDirFromUserPath(binDir)
	}
	_ = antigravity.RemoveStartMenuShortcut()
	if storeErr == nil {
		_, _ = antigravity.RemoveSync(cfg)
	}
	antigravity.CleanupLegacyInstall()

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		_ = os.RemoveAll(filepath.Join(home, ".gemini", "config", "plugins", "agy-byom"))
	}
	if purge {
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			cfgDir := filepath.Clean(filepath.Join(appData, "agy-byom"))
			if filepath.Base(cfgDir) == "agy-byom" {
				_ = os.RemoveAll(cfgDir)
			}
		}
	}

	if binErr == nil {
		scheduleSelfDeleteDir(binDir, purge)
	}

	messageBox("Antigravity BYOM Lite", "Đã gỡ cài đặt Antigravity BYOM Lite thành công.", mbOK|mbIconInfo)
	return nil
}

func scheduleSelfDeleteDir(binDir string, purgeParent bool) {
	local := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if local == "" {
		return
	}
	expectedBin := normalizeWindowsPath(filepath.Join(local, "agy-byom", "bin"))
	if normalizeWindowsPath(binDir) != expectedBin {
		return
	}
	target := filepath.Clean(binDir)
	if purgeParent {
		parent := filepath.Dir(target)
		if strings.EqualFold(filepath.Base(parent), "agy-byom") {
			target = parent
		}
	}
	cmdLine := fmt.Sprintf(`cmd.exe /c ping -n 3 127.0.0.1 >nul & rmdir /s /q "%s"`, target)
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow | detachedProcess,
		HideWindow:    true,
		CmdLine:       cmdLine,
	}
	if err := cmd.Start(); err == nil && cmd.Process != nil {
		_ = cmd.Process.Release()
	}
}

func scheduleRestartAfterUpdate(exe string) {
	cmdLine := fmt.Sprintf(`cmd.exe /c ping -n 3 127.0.0.1 >nul & start "" "%s" serve --supervise`, exe)
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow | detachedProcess,
		HideWindow:    true,
		CmdLine:       cmdLine,
	}
	if err := cmd.Start(); err == nil && cmd.Process != nil {
		_ = cmd.Process.Release()
	}
}

func isGatewayHealthy(base string, timeout time.Duration) bool {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(base + "/healthz")
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func waitForGatewayOnline(base string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if isGatewayHealthy(base, 500*time.Millisecond) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func stopRunningGateway(base string) {
	client := &http.Client{Timeout: 2 * time.Second}
	if req, err := http.NewRequest(http.MethodPost, base+"/api/v1/shutdown", nil); err == nil {
		if resp, err := client.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !isGatewayHealthy(base, 400*time.Millisecond) {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	// Fallback: stop legacy agy-byom.exe / agy-byom-tray.exe always, and only
	// stop agy-byom-lite.exe if /healthz is still alive (so active MCP children
	// are not killed when shutdown succeeded). NEVER touches node.exe.
	if isGatewayHealthy(base, 400*time.Millisecond) {
		stopOtherProcessesByExactName(processStaleAgy, processStaleTray, processStaleLegacy)
		return
	}
	stopOtherProcessesByExactName(processStaleTray, processStaleLegacy)
}

func stopOtherProcessesByExactName(names ...string) {
	snap, err := syscall.CreateToolhelp32Snapshot(th32csSnapProcess, 0)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(snap)

	selfPID := uint32(os.Getpid())
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[strings.ToLower(n)] = true
	}

	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := syscall.Process32First(snap, &entry); err != nil {
		return
	}
	for {
		if entry.ProcessID != selfPID {
			name := strings.ToLower(syscall.UTF16ToString(entry.ExeFile[:]))
			if want[name] {
				if h, err := syscall.OpenProcess(processTerminate, false, entry.ProcessID); err == nil {
					_ = syscall.TerminateProcess(h, 0)
					_ = syscall.CloseHandle(h)
				} else {
					cmd := exec.Command("taskkill", "/F", "/PID", strconv.FormatUint(uint64(entry.ProcessID), 10))
					cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
					_ = cmd.Run()
				}
			}
		}
		if err := syscall.Process32Next(snap, &entry); err != nil {
			break
		}
	}
}

func copyExeToCanonical(srcExe, dstExe string) error {
	if isSameWindowsPath(srcExe, dstExe) {
		return nil
	}
	dir := filepath.Dir(dstExe)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	src, err := os.Open(srcExe)
	if err != nil {
		return err
	}
	defer src.Close()
	srcInfo, err := src.Stat()
	if err != nil {
		return err
	}

	tmpPath := dstExe + ".tmp"
	_ = os.Remove(tmpPath)
	dst, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(dst, src)
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return copyErr
	}
	if syncErr != nil {
		_ = os.Remove(tmpPath)
		return syncErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	if written != srcInfo.Size() {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("short copy: wrote %d of %d bytes", written, srcInfo.Size())
	}

	if err := os.Rename(tmpPath, dstExe); err == nil {
		return nil
	}

	// Destination may exist or be briefly locked: move existing aside to .old.
	oldPath := dstExe + ".old"
	_ = os.Remove(oldPath)
	movedOld := false
	for i := 0; i < 6; i++ {
		if err := os.Rename(dstExe, oldPath); err == nil {
			movedOld = true
			break
		} else if os.IsNotExist(err) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err := os.Rename(tmpPath, dstExe); err != nil {
		if movedOld {
			_ = os.Rename(oldPath, dstExe)
		}
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
