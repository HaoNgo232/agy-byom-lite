//go:build windows

package antigravity

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"agy-byom/internal/config"
)

const (
	th32csSnapProcess              = 0x00000002
	processQueryLimitedInformation = 0x1000
)

// GetAntigravityRuntimeStatus inspects running Antigravity.exe processes via
// Win32 CreateToolhelp32Snapshot + GetProcessTimes (zero PowerShell spawn).
func GetAntigravityRuntimeStatus(gatewayStartedAt time.Time, envActive bool) AntigravityRuntimeStatus {
	exePath := FindAntigravityExe()
	count, startTimes := listAntigravityProcesses()
	return computeAntigravityRuntimeStatus(exePath, count, startTimes, gatewayStartedAt, envActive)
}

func listAntigravityProcesses() (count int, startTimes []time.Time) {
	snap, err := syscall.CreateToolhelp32Snapshot(th32csSnapProcess, 0)
	if err != nil {
		return 0, nil
	}
	defer syscall.CloseHandle(snap)

	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := syscall.Process32First(snap, &entry); err != nil {
		return 0, nil
	}
	for {
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, antigravityExeName) {
			count++
			if t, ok := queryProcessStartTime(entry.ProcessID); ok {
				startTimes = append(startTimes, t)
			}
		}
		if err := syscall.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return count, startTimes
}

func queryProcessStartTime(pid uint32) (time.Time, bool) {
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil {
		return time.Time{}, false
	}
	defer syscall.CloseHandle(h)

	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, false
	}
	return time.Unix(0, creation.Nanoseconds()).UTC(), true
}

func waitForAntigravityExit(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		count, _ := listAntigravityProcesses()
		if count == 0 {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func startAntigravityDetached(exePath string, cfg config.Config, bundlePath string) error {
	cmd := exec.Command(exePath, "--remote-debugging-port=0")
	cmd.Dir = filepath.Dir(exePath)
	cmd.Env = buildAntigravityLaunchEnv(os.Environ(), cfg, bundlePath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", exePath, err)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

// LaunchAntigravity launches Antigravity.exe --remote-debugging-port=0 with
// fresh BYOM env, or restarts it if already running.
func LaunchAntigravity(cfg config.Config) error {
	exePath := FindAntigravityExe()
	if exePath == "" {
		return errors.New("Antigravity.exe not found in standard install directories")
	}
	if count, _ := listAntigravityProcesses(); count > 0 {
		return RestartAntigravity(cfg)
	}
	res, err := ClaimWindowsUserEnv(cfg)
	if err != nil {
		return fmt.Errorf("claim Windows user env: %w", err)
	}
	return startAntigravityDetached(exePath, cfg, res.BundlePath)
}

// RestartAntigravity gracefully closes ONLY exact image name Antigravity.exe
// (with a /F fallback after 2s), ensures HKCU\Environment is claimed, and
// relaunches Antigravity.exe --remote-debugging-port=0 with fresh BYOM env.
// NEVER touches node.exe.
func RestartAntigravity(cfg config.Config) error {
	exePath := FindAntigravityExe()
	if exePath == "" {
		return errors.New("Antigravity.exe not found in standard install directories")
	}
	res, err := ClaimWindowsUserEnv(cfg)
	if err != nil {
		return fmt.Errorf("claim Windows user env: %w", err)
	}
	if count, _ := listAntigravityProcesses(); count > 0 {
		_, _ = runHiddenCmd("taskkill", "/IM", antigravityExeName)
		if !waitForAntigravityExit(2 * time.Second) {
			_, _ = runHiddenCmd("taskkill", "/F", "/IM", antigravityExeName)
			_ = waitForAntigravityExit(2 * time.Second)
		}
	}
	return startAntigravityDetached(exePath, cfg, res.BundlePath)
}
