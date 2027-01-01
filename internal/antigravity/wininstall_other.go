//go:build !windows

package antigravity

import "errors"

var errWindowsOnly = errors.New("supported only on Windows")

func readRunValueRegistry(string) (string, bool, error) { return "", false, nil }
func writeRunValueRegistry(string, string) error        { return errWindowsOnly }
func deleteRunValueRegistry(string) error               { return nil }
func writeUninstallRegistry(uninstallEntry) error       { return errWindowsOnly }
func deleteUninstallRegistry() error                    { return nil }
func createStartMenuShortcutWindows(string, string) error {
	return errWindowsOnly
}
func deleteLegacySchTaskWindows(string) bool { return false }
