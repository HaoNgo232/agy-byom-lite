package antigravity

import (
	"maps"

	"agy-byom/internal/config"
)

// DesktopHookStatus reports whether the Windows user environment hook
// (HKCU\Environment) currently points Antigravity at the local gateway.
type DesktopHookStatus struct {
	Installed bool   `json:"installed"`
	EnvFile   string `json:"envFile"`
	RCFile    string `json:"rcFile"`
}

func GetDesktopHookStatus() DesktopHookStatus {
	return DesktopHookStatus{
		Installed: windowsUserEnvActive(),
		EnvFile:   winEnvRegDisplay,
		RCFile:    winEnvRegDisplay,
	}
}

// InstallDesktopHook claims HKCU\Environment so normal Antigravity launches
// route through the local gateway without a wrapper script or shortcut.
func InstallDesktopHook(cfg config.Config) (DesktopHookStatus, error) {
	st, _, err := installDesktopHookChanged(cfg)
	return st, err
}

func installDesktopHookChanged(cfg config.Config) (DesktopHookStatus, bool, error) {
	before, berr := readWinEnv(false, winEnvNames())
	_, err := ClaimWindowsUserEnv(cfg)
	after, aerr := readWinEnv(false, winEnvNames())
	changed := berr == nil && aerr == nil && !maps.Equal(before, after)
	return GetDesktopHookStatus(), changed, err
}

// RemoveDesktopHook unconditionally removes agy-byom-lite's owned variables
// from HKCU\Environment and broadcasts WM_SETTINGCHANGE.
func RemoveDesktopHook() (DesktopHookStatus, error) {
	st, _, err := removeDesktopHookChanged()
	return st, err
}

func removeDesktopHookChanged() (DesktopHookStatus, bool, error) {
	if !isWindowsUserEnvPlatform() {
		return GetDesktopHookStatus(), false, nil
	}
	before, berr := readWinEnv(false, winEnvNames())
	_, _, err := syncWindowsUserEnvWithBundle("", "", false)
	after, aerr := readWinEnv(false, winEnvNames())
	changed := berr == nil && aerr == nil && !maps.Equal(before, after)
	return GetDesktopHookStatus(), changed, err
}
