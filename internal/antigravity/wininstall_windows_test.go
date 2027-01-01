//go:build windows

package antigravity

import (
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestWriteUninstallRegistryKey(t *testing.T) {
	subkey := fmt.Sprintf(`Software\agy-byom-uninstall-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		if p, err := syscall.UTF16PtrFromString(subkey); err == nil {
			_, _, _ = procRegDeleteKeyW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(p)))
		}
	})

	entry := uninstallEntry{
		DisplayName:     "Antigravity BYOM Lite",
		DisplayVersion:  "1.5.0",
		Publisher:       "HaoNgo232",
		DisplayIcon:     `"C:\test\agy-byom-lite.exe",0`,
		UninstallString: `"C:\test\agy-byom-lite.exe" uninstall --gui`,
		InstallLocation: `C:\test`,
		NoModify:        1,
		NoRepair:        1,
	}
	if err := writeUninstallRegistryKey(syscall.HKEY_CURRENT_USER, subkey, entry); err != nil {
		t.Fatalf("writeUninstallRegistryKey: %v", err)
	}
	for name, want := range map[string]string{
		"DisplayName":     entry.DisplayName,
		"DisplayVersion":  entry.DisplayVersion,
		"Publisher":       entry.Publisher,
		"DisplayIcon":     entry.DisplayIcon,
		"UninstallString": entry.UninstallString,
		"InstallLocation": entry.InstallLocation,
	} {
		got, ok, err := readRegStringValue(syscall.HKEY_CURRENT_USER, subkey, name)
		if err != nil || !ok || got != want {
			t.Fatalf("%s = (%q, %v, %v), want %q", name, got, ok, err, want)
		}
	}
}
