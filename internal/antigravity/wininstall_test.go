package antigravity

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func fakeWinInstallHooks(t *testing.T) (runVals map[string]string, uninstalled *uninstallEntry, deleteUninstallCalls *int, shortcutCalls *[]string, schTaskCalls *[]string) {
	t.Helper()
	runVals = map[string]string{}
	var uninst uninstallEntry
	delUninst := 0
	var shortcuts []string
	var tasks []string

	oldR, oldW, oldD := regReadRunValue, regWriteRunValue, regDeleteRunValue
	oldWU, oldDU := regWriteUninstall, regDeleteUninstall
	oldSC, oldST := createShortcutFn, deleteSchTaskFn
	t.Cleanup(func() {
		regReadRunValue, regWriteRunValue, regDeleteRunValue = oldR, oldW, oldD
		regWriteUninstall, regDeleteUninstall = oldWU, oldDU
		createShortcutFn, deleteSchTaskFn = oldSC, oldST
	})

	regReadRunValue = func(name string) (string, bool, error) {
		v, ok := runVals[name]
		return v, ok, nil
	}
	regWriteRunValue = func(name, value string) error {
		runVals[name] = value
		return nil
	}
	regDeleteRunValue = func(name string) error {
		delete(runVals, name)
		return nil
	}
	regWriteUninstall = func(e uninstallEntry) error {
		uninst = e
		return nil
	}
	regDeleteUninstall = func() error {
		delUninst++
		return nil
	}
	createShortcutFn = func(lnk, bin string) error {
		shortcuts = append(shortcuts, lnk+"->"+bin)
		return os.WriteFile(lnk, []byte("fake-lnk"), 0o644)
	}
	deleteSchTaskFn = func(task string) bool {
		tasks = append(tasks, task)
		return true
	}
	return runVals, &uninst, &delUninst, &shortcuts, &tasks
}

func TestCanonicalPaths(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)

	binDir, err := CanonicalBinDir()
	if err != nil {
		t.Fatalf("CanonicalBinDir: %v", err)
	}
	wantDir := filepath.Join(local, "agy-byom", "bin")
	if binDir != wantDir {
		t.Fatalf("CanonicalBinDir() = %q, want %q", binDir, wantDir)
	}

	exePath, err := CanonicalExePath()
	if err != nil {
		t.Fatalf("CanonicalExePath: %v", err)
	}
	wantExe := filepath.Join(wantDir, "agy-byom-lite.exe")
	if exePath != wantExe {
		t.Fatalf("CanonicalExePath() = %q, want %q", exePath, wantExe)
	}

	t.Setenv("LOCALAPPDATA", "")
	if _, err := CanonicalBinDir(); err == nil {
		t.Fatal("expected error when LOCALAPPDATA is empty")
	}
}

func TestFormatAutoStartCommand(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`C:\Users\me\AppData\Local\agy-byom\bin\agy-byom-lite.exe`, `"C:\Users\me\AppData\Local\agy-byom\bin\agy-byom-lite.exe" serve --supervise`},
		{`C:\Program Files\Agy Byom\agy-byom-lite.exe`, `"C:\Program Files\Agy Byom\agy-byom-lite.exe" serve --supervise`},
		{`"C:\app\agy-byom-lite.exe"`, `"C:\app\agy-byom-lite.exe" serve --supervise`},
	}
	for _, tc := range cases {
		if got := formatAutoStartCommand(tc.in); got != tc.want {
			t.Errorf("formatAutoStartCommand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAutoStartAndUninstallRegistryHooks(t *testing.T) {
	runVals, uninst, delUninst, _, _ := fakeWinInstallHooks(t)
	bin := `C:\Users\me\AppData\Local\agy-byom\bin\agy-byom-lite.exe`

	if IsAutoStartEnabled() {
		t.Fatal("expected auto-start initially disabled")
	}
	if err := InstallAutoStart(bin); err != nil {
		t.Fatalf("InstallAutoStart: %v", err)
	}
	if !IsAutoStartEnabled() {
		t.Fatal("expected auto-start enabled")
	}
	if got := runVals[autoStartValueName]; got != formatAutoStartCommand(bin) {
		t.Fatalf("Run value = %q, want %q", got, formatAutoStartCommand(bin))
	}
	if err := RemoveAutoStart(); err != nil {
		t.Fatalf("RemoveAutoStart: %v", err)
	}
	if IsAutoStartEnabled() {
		t.Fatal("expected auto-start disabled after remove")
	}

	if err := RegisterInstalledApp(bin, "1.5.0"); err != nil {
		t.Fatalf("RegisterInstalledApp: %v", err)
	}
	if uninst.DisplayName != "Antigravity BYOM Lite" ||
		uninst.DisplayVersion != "1.5.0" ||
		uninst.Publisher != "minhdevtry/agy-byom (fork by HaoNgo232)" ||
		uninst.DisplayIcon != `"`+bin+`",0` ||
		uninst.UninstallString != `"`+bin+`" uninstall --gui` ||
		uninst.InstallLocation != filepath.Dir(bin) ||
		uninst.NoModify != 1 ||
		uninst.NoRepair != 1 {
		t.Fatalf("unexpected uninstall entry: %+v", *uninst)
	}
	if err := UnregisterInstalledApp(); err != nil || *delUninst != 1 {
		t.Fatalf("UnregisterInstalledApp: calls=%d err=%v", *delUninst, err)
	}
}

func TestPlanPathAddAndRemove(t *testing.T) {
	addCases := []struct {
		name        string
		cur         string
		dir         string
		wantNext    string
		wantChanged bool
	}{
		{"empty path", "", `C:\Users\me\bin`, `C:\Users\me\bin`, true},
		{"only semicolons", ";;;", `C:\Users\me\bin`, `C:\Users\me\bin`, true},
		{"append to existing", `C:\a;C:\b`, `C:\Users\me\bin`, `C:\a;C:\b;C:\Users\me\bin`, true},
		{"no duplicate semicolon on trailing", `C:\a;C:\b;`, `C:\Users\me\bin`, `C:\a;C:\b;C:\Users\me\bin`, true},
		{"case-insensitive match", `C:\a;c:\users\me\bin`, `C:\Users\me\bin`, `C:\a;c:\users\me\bin`, false},
		{"trailing slash match", `C:\a;C:\Users\me\bin\`, `C:\Users\me\bin`, `C:\a;C:\Users\me\bin\`, false},
		{"empty dir is no-op", `C:\a`, "", `C:\a`, false},
	}
	for _, tc := range addCases {
		t.Run("add/"+tc.name, func(t *testing.T) {
			got, ch := planPathAdd(tc.cur, tc.dir)
			if ch != tc.wantChanged || got != tc.wantNext {
				t.Fatalf("planPathAdd(%q, %q) = (%q, %v), want (%q, %v)", tc.cur, tc.dir, got, ch, tc.wantNext, tc.wantChanged)
			}
		})
	}

	rmCases := []struct {
		name        string
		cur         string
		dir         string
		wantNext    string
		wantChanged bool
	}{
		{"absent is no-op", `C:\a;C:\b`, `C:\c`, `C:\a;C:\b`, false},
		{"removes middle entry case-insensitive", `C:\a;c:\USERS\me\bin\;C:\b`, `C:\Users\me\bin`, `C:\a;C:\b`, true},
		{"removes duplicates and empty segments", `;;C:\x;C:\a;c:\x\;;`, `C:\x`, `C:\a`, true},
		{"removes only entry", `C:\x`, `C:\x`, "", true},
		{"empty dir is no-op", `C:\a`, "", `C:\a`, false},
	}
	for _, tc := range rmCases {
		t.Run("remove/"+tc.name, func(t *testing.T) {
			got, ch := planPathRemove(tc.cur, tc.dir)
			if ch != tc.wantChanged || got != tc.wantNext {
				t.Fatalf("planPathRemove(%q, %q) = (%q, %v), want (%q, %v)", tc.cur, tc.dir, got, ch, tc.wantNext, tc.wantChanged)
			}
		})
	}
}

func TestAddAndRemoveDirUserPath(t *testing.T) {
	user := map[string]string{"Path": `C:\Windows\System32;%SystemRoot%`}
	writes := fakeWinEnv(t, user)

	dir := `C:\Users\me\AppData\Local\agy-byom\bin`
	if err := AddDirToUserPath(dir); err != nil {
		t.Fatal(err)
	}
	if *writes != 1 || user["Path"] != `C:\Windows\System32;%SystemRoot%;`+dir {
		t.Fatalf("after add: writes=%d Path=%q", *writes, user["Path"])
	}
	if err := AddDirToUserPath(strings.ToLower(dir) + `\`); err != nil || *writes != 1 {
		t.Fatalf("idempotent add wrote again: writes=%d err=%v", *writes, err)
	}
	if err := RemoveDirFromUserPath(dir); err != nil {
		t.Fatal(err)
	}
	if *writes != 2 || user["Path"] != `C:\Windows\System32;%SystemRoot%` {
		t.Fatalf("after remove: writes=%d Path=%q", *writes, user["Path"])
	}
	if err := RemoveDirFromUserPath(dir); err != nil || *writes != 2 {
		t.Fatalf("idempotent remove wrote again: writes=%d err=%v", *writes, err)
	}
}

func TestWriteCLIShimAndExitCodePropagation(t *testing.T) {
	dir := t.TempDir()
	if err := WriteCLIShim(dir, "agy-byom-lite.exe"); err != nil {
		t.Fatalf("WriteCLIShim: %v", err)
	}
	shimPath := filepath.Join(dir, "agy-byom.cmd")
	raw, err := os.ReadFile(shimPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "@echo off\r\nstart \"\" /B /WAIT \"%~dp0agy-byom-lite.exe\" %*\r\nexit /b %ERRORLEVEL%\r\n"
	if string(raw) != want {
		t.Fatalf("shim content = %q, want %q", string(raw), want)
	}

	if runtime.GOOS != "windows" {
		return
	}

	// Build a tiny helper binary with -H windowsgui that sleeps briefly, writes marker+args, and exits with argv[1].
	helperSrc := filepath.Join(dir, "helper.go")
	helperExe := filepath.Join(dir, "agy-byom-lite.exe")
	src := `package main
import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)
func main() {
	time.Sleep(150 * time.Millisecond)
	_ = os.WriteFile(os.Getenv("OUT_FILE"), []byte(strings.Join(os.Args[1:], "|")), 0o644)
	if len(os.Args) > 1 {
		if code, err := strconv.Atoi(os.Args[1]); err == nil {
			fmt.Println("code=", code)
			os.Exit(code)
		}
	}
}
`
	if err := os.WriteFile(helperSrc, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-ldflags=-H windowsgui", "-o", helperExe, helperSrc).CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}

	outFile := filepath.Join(dir, "ran.txt")
	cmd := exec.Command("cmd.exe", "/c", shimPath, "42", "hello")
	cmd.Env = append(os.Environ(), "OUT_FILE="+outFile)
	err = cmd.Run()
	if err == nil {
		t.Fatalf("expected non-zero exit code 42 from shim")
	}
	var exitErr *exec.ExitError
	if !strings.Contains(err.Error(), "42") {
		if ok := isExitError(err, &exitErr); !ok || exitErr.ExitCode() != 42 {
			t.Fatalf("expected exit code 42, got err=%v", err)
		}
	}
	gotData, rerr := os.ReadFile(outFile)
	if rerr != nil {
		t.Fatalf("shim returned before child finished writing marker: %v", rerr)
	}
	if string(gotData) != "42|hello" {
		t.Fatalf("args passed to child = %q, want %q", string(gotData), "42|hello")
	}
}

func isExitError(err error, target **exec.ExitError) bool {
	ee, ok := err.(*exec.ExitError)
	if ok {
		*target = ee
	}
	return ok
}

func TestStartMenuShortcutHooks(t *testing.T) {
	_, _, _, shortcuts, _ := fakeWinInstallHooks(t)
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	bin := `C:\Users\me\AppData\Local\agy-byom\bin\agy-byom-lite.exe`
	if err := CreateStartMenuShortcut(bin); err != nil {
		t.Fatalf("CreateStartMenuShortcut: %v", err)
	}
	wantLnk := filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Antigravity BYOM Lite.lnk")
	if len(*shortcuts) != 1 || (*shortcuts)[0] != wantLnk+"->"+bin {
		t.Fatalf("unexpected shortcut calls: %v", *shortcuts)
	}
	if _, err := os.Stat(wantLnk); err != nil {
		t.Fatalf("expected shortcut file created: %v", err)
	}
	if err := RemoveStartMenuShortcut(); err != nil {
		t.Fatalf("RemoveStartMenuShortcut: %v", err)
	}
	if _, err := os.Stat(wantLnk); !os.IsNotExist(err) {
		t.Fatalf("expected shortcut removed, err=%v", err)
	}
}

func TestCleanupLegacyInstallNeverTouchesConfig(t *testing.T) {
	_, _, _, _, tasks := fakeWinInstallHooks(t)
	root := t.TempDir()
	home := filepath.Join(root, "home")
	appData := filepath.Join(home, "AppData", "Roaming")
	localData := filepath.Join(home, "AppData", "Local")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", appData)
	t.Setenv("LOCALAPPDATA", localData)
	t.Setenv("OneDrive", "")

	legacyFiles := []string{
		filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "agy-byom.vbs"),
		filepath.Join(home, "Desktop", "Antigravity (BYOM).lnk"),
		filepath.Join(appData, "agy-byom", "antigravity-byom.ico"),
		filepath.Join(appData, "agy-byom", "launch-antigravity.cmd"),
		filepath.Join(localData, "agy-byom", "bin", "agy-byom-tray.exe"),
		filepath.Join(localData, "agy-byom", "bin", "agy-byom.exe"),
	}
	for _, p := range legacyFiles {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	configFile := filepath.Join(appData, "agy-byom", "config.json")
	if err := os.WriteFile(configFile, []byte(`{"keep":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	newExe := filepath.Join(localData, "agy-byom", "bin", "agy-byom-lite.exe")
	if err := os.WriteFile(newExe, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}

	removed := CleanupLegacyInstall()
	if !slices.Contains(*tasks, "BYOM-Lite") {
		t.Fatalf("expected schtasks cleanup for BYOM-Lite, got %v", *tasks)
	}
	if len(removed) != len(legacyFiles)+1 {
		t.Fatalf("removed %d items (%v), want %d", len(removed), removed, len(legacyFiles)+1)
	}
	for _, p := range legacyFiles {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("legacy file still exists: %s", p)
		}
	}
	if raw, err := os.ReadFile(configFile); err != nil || string(raw) != `{"keep":true}` {
		t.Fatalf("config.json must never be touched: raw=%q err=%v", string(raw), err)
	}
	if _, err := os.Stat(newExe); err != nil {
		t.Fatalf("new agy-byom-lite.exe must not be touched: %v", err)
	}
}
