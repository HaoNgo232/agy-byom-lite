package antigravity

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// InstallService registers agy-byom-lite to start automatically at Windows
// sign-in using HKCU\Software\Microsoft\Windows\CurrentVersion\Run.
func InstallService(binaryPath string) (string, error) {
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("unsupported OS %q for automatic service installation", runtime.GOOS)
	}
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
	if err := InstallAutoStart(absBin); err != nil {
		return "", err
	}
	return fmt.Sprintf("Enabled Windows sign-in auto-start (%s): %s", autoStartValueName, formatAutoStartCommand(absBin)), nil
}

// UninstallService removes the Windows sign-in auto-start Registry entry.
func UninstallService() (string, error) {
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("unsupported OS %q", runtime.GOOS)
	}
	if err := RemoveAutoStart(); err != nil {
		return "", err
	}
	return fmt.Sprintf("Removed Windows sign-in auto-start entry (%s)", autoStartValueName), nil
}
