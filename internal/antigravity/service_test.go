package antigravity

import (
	"runtime"
	"strings"
	"testing"
)

func TestInstallAndUninstallService(t *testing.T) {
	if runtime.GOOS != "windows" {
		if _, err := InstallService(`C:\app\agy-byom-lite.exe`); err == nil {
			t.Fatal("expected error on non-Windows")
		}
		return
	}
	runVals, _, _, _, _ := fakeWinInstallHooks(t)
	bin := `C:\Users\me\AppData\Local\agy-byom\bin\agy-byom-lite.exe`

	msg, err := InstallService(bin)
	if err != nil {
		t.Fatalf("InstallService: %v", err)
	}
	if !strings.Contains(msg, autoStartValueName) || !strings.Contains(msg, "--supervise") {
		t.Fatalf("unexpected InstallService message: %q", msg)
	}
	if runVals[autoStartValueName] != formatAutoStartCommand(bin) {
		t.Fatalf("Run value = %q, want %q", runVals[autoStartValueName], formatAutoStartCommand(bin))
	}

	umsg, err := UninstallService()
	if err != nil {
		t.Fatalf("UninstallService: %v", err)
	}
	if !strings.Contains(umsg, autoStartValueName) || len(runVals) != 0 {
		t.Fatalf("unexpected UninstallService result: msg=%q runVals=%v", umsg, runVals)
	}
}
