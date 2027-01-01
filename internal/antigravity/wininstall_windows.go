//go:build windows

package antigravity

import (
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

func readRunValueRegistry(name string) (string, bool, error) {
	return readRegStringValue(syscall.HKEY_CURRENT_USER, autoStartRunKey, name)
}

func readRegStringValue(root syscall.Handle, subkey, name string) (string, bool, error) {
	kp, err := syscall.UTF16PtrFromString(subkey)
	if err != nil {
		return "", false, err
	}
	var k syscall.Handle
	if err := syscall.RegOpenKeyEx(root, kp, 0, syscall.KEY_READ, &k); err != nil {
		if err == syscall.ERROR_FILE_NOT_FOUND {
			return "", false, nil
		}
		return "", false, err
	}
	defer syscall.RegCloseKey(k)

	np, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false, err
	}
	var typ, size uint32
	if err := syscall.RegQueryValueEx(k, np, nil, &typ, nil, &size); err != nil {
		if err == syscall.ERROR_FILE_NOT_FOUND {
			return "", false, nil
		}
		return "", false, err
	}
	if typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ || size < 2 {
		return "", false, nil
	}
	buf := make([]uint16, size/2+1)
	if err := syscall.RegQueryValueEx(k, np, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size); err != nil {
		return "", false, err
	}
	return syscall.UTF16ToString(buf), true, nil
}

func writeRunValueRegistry(name, value string) error {
	return writeRegKeyValues(syscall.HKEY_CURRENT_USER, autoStartRunKey, []regValue{{name: name, str: value, isStr: true}})
}

func deleteRunValueRegistry(name string) error {
	kp, err := syscall.UTF16PtrFromString(autoStartRunKey)
	if err != nil {
		return err
	}
	var k syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, kp, 0, syscall.KEY_SET_VALUE, &k); err != nil {
		if err == syscall.ERROR_FILE_NOT_FOUND {
			return nil
		}
		return err
	}
	defer syscall.RegCloseKey(k)

	np, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r1, _, _ := procRegDeleteValueW.Call(uintptr(k), uintptr(unsafe.Pointer(np)))
	if r1 != 0 && syscall.Errno(r1) != syscall.ERROR_FILE_NOT_FOUND {
		return fmt.Errorf("RegDeleteValueW %s: %w", name, syscall.Errno(r1))
	}
	return nil
}

type regValue struct {
	name  string
	str   string
	dword uint32
	isStr bool
}

func writeRegKeyValues(root syscall.Handle, subkey string, values []regValue) error {
	kp, err := syscall.UTF16PtrFromString(subkey)
	if err != nil {
		return err
	}
	var k syscall.Handle
	var disp uint32
	r1, _, _ := procRegCreateKeyExW.Call(
		uintptr(root),
		uintptr(unsafe.Pointer(kp)),
		0,
		0,
		0,
		uintptr(syscall.KEY_SET_VALUE|syscall.KEY_READ),
		0,
		uintptr(unsafe.Pointer(&k)),
		uintptr(unsafe.Pointer(&disp)),
	)
	if r1 != 0 {
		return fmt.Errorf("RegCreateKeyExW %s: %w", subkey, syscall.Errno(r1))
	}
	defer syscall.RegCloseKey(k)

	for _, v := range values {
		np, err := syscall.UTF16PtrFromString(v.name)
		if err != nil {
			return fmt.Errorf("encode value name %q: %w", v.name, err)
		}
		if v.isStr {
			u16, err := syscall.UTF16FromString(v.str)
			if err != nil {
				return fmt.Errorf("encode value %q: %w", v.name, err)
			}
			r1, _, _ := procRegSetValueExW.Call(
				uintptr(k),
				uintptr(unsafe.Pointer(np)),
				0,
				uintptr(syscall.REG_SZ),
				uintptr(unsafe.Pointer(&u16[0])),
				uintptr(len(u16)*2),
			)
			if r1 != 0 {
				return fmt.Errorf("RegSetValueExW %s: %w", v.name, syscall.Errno(r1))
			}
		} else {
			d := v.dword
			r1, _, _ := procRegSetValueExW.Call(
				uintptr(k),
				uintptr(unsafe.Pointer(np)),
				0,
				uintptr(syscall.REG_DWORD),
				uintptr(unsafe.Pointer(&d)),
				uintptr(4),
			)
			if r1 != 0 {
				return fmt.Errorf("RegSetValueExW %s: %w", v.name, syscall.Errno(r1))
			}
		}
	}
	return nil
}

func writeUninstallRegistry(e uninstallEntry) error {
	return writeUninstallRegistryKey(syscall.HKEY_CURRENT_USER, uninstallSubKey, e)
}

func writeUninstallRegistryKey(root syscall.Handle, subkey string, e uninstallEntry) error {
	return writeRegKeyValues(root, subkey, []regValue{
		{name: "DisplayName", str: e.DisplayName, isStr: true},
		{name: "DisplayVersion", str: e.DisplayVersion, isStr: true},
		{name: "Publisher", str: e.Publisher, isStr: true},
		{name: "DisplayIcon", str: e.DisplayIcon, isStr: true},
		{name: "UninstallString", str: e.UninstallString, isStr: true},
		{name: "InstallLocation", str: e.InstallLocation, isStr: true},
		{name: "NoModify", dword: e.NoModify, isStr: false},
		{name: "NoRepair", dword: e.NoRepair, isStr: false},
	})
}

func deleteUninstallRegistry() error {
	kp, err := syscall.UTF16PtrFromString(uninstallSubKey)
	if err != nil {
		return err
	}
	r1, _, _ := procRegDeleteKeyW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(kp)))
	if r1 != 0 && syscall.Errno(r1) != syscall.ERROR_FILE_NOT_FOUND {
		return fmt.Errorf("RegDeleteKeyW %s: %w", uninstallSubKey, syscall.Errno(r1))
	}
	return nil
}

func psSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func createStartMenuShortcutWindows(lnkPath, binPath string) error {
	workDir := filepath.Dir(binPath)
	script := fmt.Sprintf(
		"$ws = New-Object -ComObject WScript.Shell; "+
			"$sc = $ws.CreateShortcut(%s); "+
			"$sc.TargetPath = %s; "+
			"$sc.WorkingDirectory = %s; "+
			"$sc.IconLocation = %s; "+
			"$sc.Description = %s; "+
			"$sc.Save()",
		psSingleQuote(lnkPath),
		psSingleQuote(binPath),
		psSingleQuote(workDir),
		psSingleQuote(binPath+",0"),
		psSingleQuote(installedDisplay),
	)
	out, err := runHiddenCmd("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	if err != nil {
		return fmt.Errorf("create Start Menu shortcut: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func deleteLegacySchTaskWindows(taskName string) bool {
	_, err := runHiddenCmd("schtasks", "/Delete", "/TN", taskName, "/F")
	return err == nil
}
