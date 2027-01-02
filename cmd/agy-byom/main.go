package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agy-byom/internal/antigravity"
	"agy-byom/internal/config"
	byomplugin "agy-byom/internal/plugin"
	"agy-byom/internal/server"
	"agy-byom/internal/telemetry"
	"agy-byom/internal/version"
)

func hasFlag(args []string, target string) bool {
	for _, a := range args {
		if a == target || strings.HasPrefix(a, target+"=") {
			return true
		}
	}
	return false
}

func main() {
	if exe, err := os.Executable(); err == nil {
		version.CleanupOldBinary(exe)
	}

	if len(os.Args) < 2 {
		if err := runDoubleClickEntry(); err != nil {
			os.Exit(1)
		}
		return
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	if cmd != "serve" && !(cmd == "uninstall" && hasFlag(args, "--gui")) {
		attachParentConsoleIfNeeded()
	}

	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args)
	case "lite":
		err = cmdLite(args)
	case "sync-antigravity":
		err = cmdSyncAntigravity(args)
	case "status":
		err = cmdStatus(args)
	case "doctor":
		err = cmdDoctor(args)
	case "install":
		err = cmdInstall(args)
	case "uninstall":
		err = cmdUninstall(args)
	case "install-plugin":
		err = cmdInstallPlugin(args)
	case "agy":
		err = cmdLaunchAgy(args)
	case "mcp":
		err = cmdMCP(args)
	case "hook":
		err = cmdHook(args)
	case "version", "-v", "--version":
		fmt.Printf("agy-byom v%s\n", version.Version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`agy-byom v%s — Local BYOM / BYOK Gateway & Studio for Google Antigravity

Usage:
  agy-byom serve [--port 24180] [--config path] [--supervise] [--no-tray] [--open-studio]  Start loopback gateway (UI: BYOM Studio plugin)
  agy-byom lite <status|setup|models>                Quickly manage single-provider BYOM Lite config
  agy-byom agy [--model <alias>] [agy args...]       Launch an isolated agy CLI session routed via agy-byom
  agy-byom sync-antigravity [--remove] [--unlock-orchestrator]  Sync models; optionally enable BYOM Orchestrator mode
  agy-byom status                                               Show live gateway status & metrics (JSON)
  agy-byom doctor [--json]                                      Verify vault security, Antigravity sync & live upstreams
  agy-byom install [--sync] [--unlock-orchestrator] [--open-studio]  Install background service and optionally enable Orchestrator mode
  agy-byom install-plugin [--source ./plugin]        Install BYOM Studio plugin (Sidecar UI, MCP, Rules, Skill)
  agy-byom uninstall [--keep-settings] [--purge] [--gui]  Remove service (--purge also deletes vault, metrics & plugin)
  agy-byom mcp                                       Run stdio MCP telemetry server for Antigravity
`, version.Version)
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	portFlag := fs.Int("port", 0, "Override listen port on 127.0.0.1")
	noTray := fs.Bool("no-tray", false, "Disable system tray icon on Windows")
	supervise := fs.Bool("supervise", false, "Run crash-recovery supervisor loop for the gateway")
	openStudio := fs.Bool("open-studio", false, "Open BYOM Studio in the default browser once ready")
	_ = fs.Parse(args)

	if *supervise {
		return cmdServeSupervise(*cfgPath, *portFlag, *noTray, *openStudio)
	}

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}

	cfg := store.Get()
	if *portFlag > 0 {
		cfg.Server.Port = *portFlag
		if err := store.Save(cfg); err != nil {
			return fmt.Errorf("apply --port %d: %w", *portFlag, err)
		}
	}

	dataDir, err := config.DefaultDataDir()
	if err != nil {
		return err
	}
	tel := telemetry.NewStore(dataDir)
	srv := server.New(store, tel)
	addr := srv.ListenAddr()

	mutexHandle, alreadyRunning := acquireSingleInstanceMutex(`Local\AgyByomLiteGateway`)
	if alreadyRunning {
		if *openStudio {
			openURL("http://" + addr + "/studio")
			return nil
		}
		return fmt.Errorf("agy-byom gateway is already running")
	}
	defer releaseMutex(mutexHandle)

	tlsCfg, _, tlsErr := server.LoadDualTLSConfig(filepath.Dir(store.Path()))
	if tlsErr != nil {
		fmt.Fprintf(os.Stderr, "! Warning: local TLS setup skipped (%v); HTTP-only mode\n", tlsErr)
	}

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       time.Duration(max(30, cfg.Server.ReadTimeoutSec)) * time.Second,
		// WriteTimeout=0 so long SSE streams (/api/v1/events & :streamGenerateContent) are never cut off.
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}

	startedAt := time.Now()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	dualLn := server.WrapDualListener(ln, tlsCfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv.SetShutdownFunc(stop)

	envRes, envErr := antigravity.ClaimWindowsUserEnv(cfg)
	if envErr != nil {
		fmt.Fprintf(os.Stderr, "! Warning: claim Windows user env failed (%v)\n", envErr)
	}
	defer func() {
		_ = antigravity.ReleaseWindowsUserEnv(store.Get())
	}()

	stopTray := func() {}
	if !*noTray {
		stopTray = startTray(addr, store.Get, stop)
	}
	defer stopTray()

	if *openStudio {
		envActive := envErr == nil && envRes.Active
		go func() {
			openURL("http://" + addr + "/studio")
			st := antigravity.GetAntigravityRuntimeStatus(startedAt, envActive)
			if st.NeedsRestart {
				ans := messageBox(
					"Antigravity BYOM Lite",
					"Antigravity đang mở phiên cũ (chưa nhận BYOM).\n\nBạn có muốn khởi động lại Antigravity ngay bây giờ không?",
					mbYesNo|mbIconQuestion,
				)
				if ans == idYes {
					if err := antigravity.RestartAntigravity(store.Get()); err != nil {
						messageBox("Antigravity BYOM Lite", fmt.Sprintf("Không thể khởi động lại Antigravity:\n%v", err), mbOK|mbIconError)
					}
				}
			}
		}()
	}

	go func() {
		<-ctx.Done()
		stopTray()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
		tel.Flush()
	}()

	fmt.Printf("agy-byom v%s listening on http://%s\n", version.Version, addr)
	fmt.Printf("  BYOM Studio   : Open the BYOM Studio panel in Antigravity\n")
	fmt.Printf("  Gemini Proxy  : http://%s/v1beta/models\n", addr)
	fmt.Printf("  Config Vault  : %s\n", store.Path())

	if err := httpServer.Serve(dualLn); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

const (
	supervisorMinBackoff   = 500 * time.Millisecond
	supervisorMaxBackoff   = 5 * time.Second
	supervisorHealthyReset = 30 * time.Second
)

func supervisorShouldRestart(exitCode int, ctxDone bool) bool {
	return !ctxDone && exitCode != 0
}

func cmdServeSupervise(cfgPath string, port int, noTray, openStudio bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	baseChildArgs := []string{"serve"}
	if strings.TrimSpace(cfgPath) != "" {
		baseChildArgs = append(baseChildArgs, "--config", cfgPath)
	}
	if port > 0 {
		baseChildArgs = append(baseChildArgs, "--port", strconv.Itoa(port))
	}
	if noTray {
		baseChildArgs = append(baseChildArgs, "--no-tray")
	}

	backoff := supervisorMinBackoff
	firstRun := true
	for {
		if ctx.Err() != nil {
			return nil
		}
		childArgs := append([]string{}, baseChildArgs...)
		if firstRun && openStudio {
			childArgs = append(childArgs, "--open-studio")
		}
		firstRun = false

		started := time.Now()
		cmd := exec.CommandContext(ctx, exe, childArgs...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		err := cmd.Run()
		exitCode := 0
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = 1
			}
		}
		if !supervisorShouldRestart(exitCode, ctx.Err() != nil) {
			return nil
		}
		ran := time.Since(started)
		if ran >= supervisorHealthyReset {
			backoff = supervisorMinBackoff
		}
		fmt.Fprintf(os.Stderr, "[supervisor] gateway exited with code %d after %s: %v (restarting in %s)\n", exitCode, ran.Truncate(time.Millisecond), err, backoff)
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
		backoff = min(backoff*2, supervisorMaxBackoff)
	}
}

func cmdSyncAntigravity(args []string) error {
	fs := flag.NewFlagSet("sync-antigravity", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	remove := fs.Bool("remove", false, "Remove agy-byom entries from settings.json")
	unlock := fs.Bool("unlock-orchestrator", false, "Unlock Orchestrator/Executor mode for tiers whose catalog lacks it (persists to config; =false to disable)")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	cfg := store.Get()
	if *remove {
		if flagWasSet(fs, "unlock-orchestrator") {
			fmt.Fprintln(os.Stderr, "! Ignoring --unlock-orchestrator because --remove was specified; the setting is unchanged.")
		}
		st, err := antigravity.RemoveSync(cfg)
		if err != nil {
			return err
		}
		fmt.Printf("Removed agy-byom models from %s and %s (Google OAuth untouched).\n", st.SettingsPath, st.Hub.SettingsPath)
		return nil
	}
	if flagWasSet(fs, "unlock-orchestrator") {
		if err := saveUnlockOrchestratorSetting(store, *unlock); err != nil {
			return err
		}
	}
	st, err := antigravity.ApplySync(store.Get())
	if err != nil {
		return err
	}
	fmt.Printf("Synced %d models into %s (backup saved, Google OAuth untouched):\n", len(st.SyncedKeys), st.SettingsPath)
	for _, k := range st.SyncedKeys {
		fmt.Printf("  - %s\n", k)
	}
	if st.Hub.SettingsExists {
		fmt.Printf("Antigravity IDE hub: %d models in %s\n", len(st.Hub.SyncedKeys), st.Hub.SettingsPath)
	}
	return nil
}

func flagWasSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

func persistUnlockOrchestratorSetting(store *config.Store, enabled bool) error {
	cfg := store.Get()
	cfg.Antigravity.UnlockOrchestrator = enabled
	if err := store.Save(cfg); err != nil {
		return fmt.Errorf("persist unlock-orchestrator setting: %w", err)
	}
	return nil
}

func saveUnlockOrchestratorSetting(store *config.Store, enabled bool) error {
	if err := persistUnlockOrchestratorSetting(store, enabled); err != nil {
		return err
	}
	cfg := store.Get()
	if err := pushUnlockToRunningGateway(cfg, enabled); err != nil {
		fmt.Fprintf(os.Stderr, "! Unlock setting saved locally, but the running gateway could not be updated: %v. It will take effect after the gateway restarts.\n", err)
		return nil
	}
	state := map[bool]string{true: "enabled", false: "disabled"}[enabled]
	fmt.Printf("✓ Orchestrator unlock %s (saved and applied to the running gateway; restart Antigravity to apply).\n", state)
	return nil
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	base := antigravity.EndpointBase(store.Get())
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(base + "/api/v1/overview")
	if err != nil {
		return fmt.Errorf("gateway offline at %s (start with `agy-byom serve`): %w", base, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var ov map[string]any
	if err := json.Unmarshal(body, &ov); err != nil {
		return err
	}
	pretty, _ := json.MarshalIndent(map[string]any{
		"endpoint":    ov["endpoint"],
		"ui":          "BYOM Studio plugin",
		"uptimeSec":   ov["uptimeSec"],
		"inFlight":    ov["inFlight"],
		"health":      ov["health"],
		"antigravity": ov["antigravity"],
	}, "", "  ")
	fmt.Println(string(pretty))
	return nil
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	jsonOut := fs.Bool("json", false, "Emit machine-readable JSON diagnostics")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	cfg := store.Get()
	base := antigravity.EndpointBase(cfg)
	valErr := config.ValidateConfig(&cfg)
	st := antigravity.GetSyncStatus(cfg)

	var warnings []string
	if !cfg.Routing.FallbackEnabled && len(cfg.Routing.FallbackOrder) > 0 {
		warnings = append(warnings, fmt.Sprintf("routing.fallbackOrder has %d entry(ies) while routing.fallbackEnabled is false; fallbacks will not be attempted until enabled", len(cfg.Routing.FallbackOrder)))
	}

	client := &http.Client{Timeout: 3 * time.Second}
	gatewayOnline := false
	if resp, err := client.Get(base + "/healthz"); err == nil {
		resp.Body.Close()
		gatewayOnline = true
	}

	var probes []map[string]any
	if gatewayOnline {
		for _, p := range cfg.Providers {
			if !p.Enabled || len(p.Models) == 0 {
				continue
			}
			payload := fmt.Sprintf(`{"providerId":%q,"modelId":%q}`, p.ID, p.Models[0].ID)
			tClient := &http.Client{Timeout: 25 * time.Second}
			tResp, terr := tClient.Post(base+"/api/v1/providers/test", "application/json", strings.NewReader(payload))
			if terr != nil {
				probes = append(probes, map[string]any{"providerId": p.ID, "modelId": p.Models[0].ID, "ok": false, "error": terr.Error()})
				continue
			}
			var res map[string]any
			_ = json.NewDecoder(tResp.Body).Decode(&res)
			tResp.Body.Close()
			probes = append(probes, res)
		}
	}

	if *jsonOut {
		out := map[string]any{
			"version":       version.Version,
			"configPath":    store.Path(),
			"configExists":  store.Exists(),
			"providers":     len(cfg.Providers),
			"validationOk":  valErr == nil,
			"antigravity":   st,
			"gatewayOnline": gatewayOnline,
			"endpoint":      base,
			"probes":        probes,
			"warnings":      warnings,
		}
		if valErr != nil {
			out["validationError"] = valErr.Error()
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	fmt.Println("agy-byom Doctor Diagnostics")
	fmt.Println("===========================")
	fmt.Printf("[Config Vault]     %s (exists=%v, providers=%d)\n", store.Path(), store.Exists(), len(cfg.Providers))
	if valErr != nil {
		fmt.Printf("  ✗ Validation error: %v\n", valErr)
	} else {
		fmt.Println("  ✓ Security & SSRF validation passed")
	}
	for _, w := range warnings {
		fmt.Printf("  ! Warning: %s\n", w)
	}
	fmt.Printf("[Antigravity App]  %s (inSync=%v, synced=%d, pending=%d)\n", st.SettingsPath, st.InSync, len(st.SyncedKeys), len(st.PendingKeys))
	fmt.Printf("[Antigravity Hub]  %s (inSync=%v, synced=%d, pending=%d)\n", st.Hub.SettingsPath, st.Hub.InSync, len(st.Hub.SyncedKeys), len(st.Hub.PendingKeys))
	if st.IDE.Installed {
		fmt.Printf("[Antigravity IDE]  %s (inSync=%v)\n", st.IDE.SettingsPath, st.IDE.InSync)
		if st.IDE.Note != "" {
			fmt.Printf("  ! %s\n", st.IDE.Note)
		}
	} else {
		fmt.Println("[Antigravity IDE]  - Not detected (App 2.0 / CLI integration only)")
	}

	if gatewayOnline {
		fmt.Printf("[Gateway]          ✓ Running at %s (UI: BYOM Studio plugin)\n", base)
		for _, res := range probes {
			if ok, _ := res["ok"].(bool); ok {
				fmt.Printf("  ✓ Probe %v/%v OK (%vms)\n", res["providerId"], res["modelId"], res["latencyMs"])
			} else {
				fmt.Printf("  ✗ Probe %v/%v FAILED: %v\n", res["providerId"], res["modelId"], res["error"])
			}
		}
	} else {
		fmt.Printf("[Gateway]          - Offline at %s (start with `agy-byom serve` or `agy-byom install`)\n", base)
	}
	return nil
}

func cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	syncAgy := fs.Bool("sync", true, "Also install Antigravity desktop hook & sync customModelsConfig")
	openStudio := fs.Bool("open-studio", false, "Open BYOM Studio after installation")
	unlock := fs.Bool("unlock-orchestrator", false, "Unlock Orchestrator/Executor mode for tiers whose catalog lacks it (persists to config)")
	_ = fs.Parse(args)

	store, storeErr := config.NewStore("")
	unlockRequested := flagWasSet(fs, "unlock-orchestrator")
	if unlockRequested && storeErr != nil {
		return fmt.Errorf("load config vault for --unlock-orchestrator: %w", storeErr)
	}
	if storeErr == nil && !store.Exists() {
		if serr := store.Save(store.Get()); serr != nil {
			if unlockRequested {
				return fmt.Errorf("initialize config vault for --unlock-orchestrator: %w", serr)
			}
		} else {
			fmt.Printf("✓ Initialized 0600 config vault: %s\n", store.Path())
		}
	}
	if unlockRequested {
		if err := persistUnlockOrchestratorSetting(store, *unlock); err != nil {
			return err
		}
		state := map[bool]string{true: "enabled", false: "disabled"}[*unlock]
		fmt.Printf("✓ Orchestrator unlock %s saved locally before service installation.\n", state)
	}

	return runSelfInstall(*openStudio, *syncAgy, false)
}

func cmdUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	keep := fs.Bool("keep-settings", false, "Keep customModelsConfig in Antigravity settings.json")
	purge := fs.Bool("purge", false, "Delete vault config, telemetry data, and installed Antigravity plugin")
	gui := fs.Bool("gui", false, "Run interactive GUI uninstaller dialog")
	_ = fs.Parse(args)

	if *gui {
		return cmdUninstallGUI()
	}

	store, storeErr := config.NewStore("")
	cfg := config.DefaultConfig()
	if storeErr == nil {
		cfg = store.Get()
	}

	_ = antigravity.ReleaseWindowsUserEnv(cfg)
	msg, err := antigravity.UninstallService()
	if err != nil {
		return err
	}
	fmt.Println("✓", msg)
	_ = antigravity.UnregisterInstalledApp()
	if binDir, berr := antigravity.CanonicalBinDir(); berr == nil {
		_ = antigravity.RemoveDirFromUserPath(binDir)
	}
	_ = antigravity.RemoveStartMenuShortcut()
	antigravity.CleanupLegacyInstall()

	if !*keep && storeErr == nil {
		if st, rerr := antigravity.RemoveSync(cfg); rerr == nil {
			fmt.Printf("✓ Cleaned agy-byom entries from %s\n", st.SettingsPath)
		}
	}

	if *purge {
		if cfgDir, err := config.DefaultConfigDir(); err == nil && cfgDir != "" {
			clean := filepath.Clean(cfgDir)
			if filepath.Base(clean) == "agy-byom" {
				_ = os.RemoveAll(clean)
				fmt.Printf("✓ Purged config & telemetry vault: %s\n", clean)
			} else {
				fmt.Fprintf(os.Stderr, "! Skipped unsafe --purge on non-agy-byom dir %q; remove files manually\n", clean)
			}
		}
		if home, err := os.UserHomeDir(); err == nil {
			plugDir := filepath.Join(home, ".gemini", "config", "plugins", "agy-byom")
			_ = os.RemoveAll(plugDir)
			fmt.Printf("✓ Removed Antigravity plugin: %s\n", plugDir)
		}
	}
	return nil
}

// cmdLaunchAgy launches an isolated `agy` CLI session routed through our local
// gateway without modifying global OAuth settings.
func cmdLaunchAgy(args []string) error {
	store, err := config.NewStore("")
	if err != nil {
		return err
	}
	base := antigravity.EndpointBase(store.Get())

	// Quick liveness check
	client := &http.Client{Timeout: 2 * time.Second}
	if resp, err := client.Get(base + "/healthz"); err != nil {
		return fmt.Errorf("agy-byom gateway is not running at %s — start it with `agy-byom serve` or `agy-byom install`", base)
	} else {
		resp.Body.Close()
	}

	agyBin, err := exec.LookPath("agy")
	if err != nil {
		return fmt.Errorf("`agy` CLI not found in PATH: %w", err)
	}

	hasModelFlag := false
	for _, a := range args {
		if a == "--model" || strings.HasPrefix(a, "--model=") {
			hasModelFlag = true
			break
		}
	}
	finalArgs := append([]string{}, args...)
	if !hasModelFlag {
		defModel := store.Get().Routing.DefaultModel
		if idx := strings.IndexByte(defModel, '/'); idx >= 0 {
			defModel = defModel[idx+1:]
		}
		if defModel != "" {
			finalArgs = append([]string{"--model", defModel}, finalArgs...)
		}
	}

	cmd := exec.Command(agyBin, finalArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	bundlePath := ""
	if certPaths, err := antigravity.EnsureLocalCerts(antigravity.DefaultCertsDir(filepath.Dir(store.Path()))); err == nil {
		bundlePath = certPaths.BundlePath
	}
	cmd.Env = mergeChildEnv(os.Environ(), agyChildEnv(base, bundlePath))
	return cmd.Run()
}

// mergeChildEnv removes inherited variables that the gateway overrides. This
// also drops a stale inherited GEMINI_API_KEY so older host env values never
// reach the child agy process.
func mergeChildEnv(parent, overrides []string) []string {
	overridden := make(map[string]bool, len(overrides))
	for _, entry := range overrides {
		if key, _, ok := strings.Cut(entry, "="); ok {
			overridden[envKey(key)] = true
		}
	}
	out := make([]string, 0, len(parent)+len(overrides))
	for _, entry := range parent {
		if key, _, ok := strings.Cut(entry, "="); ok && (overridden[envKey(key)] || strings.EqualFold(key, "GEMINI_API_KEY")) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, overrides...)
}

func envKey(key string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(key)
	}
	return key
}

// agyChildEnv builds the gateway environment for a child `agy` process without
// forcing GEMINI_API_KEY=agy-byom-local (which disables native Orchestrator mode
// on newer agy CLI builds).
func agyChildEnv(base, bundlePath string) []string {
	env := []string{
		"CLOUD_CODE_URL=" + base,
		"GOOGLE_API_KEY=agy-byom-local",
		"GOOGLE_GEMINI_BASE_URL=" + base,
		"GEMINI_API_BASE_URL=" + base,
		"AICODE_ENDPOINT_URL=" + base,
		"AGY_BYOM_ACTIVE=1",
	}
	if bundlePath != "" {
		env = append(env, "SSL_CERT_FILE="+bundlePath)
	}
	return env
}

func cmdInstallPlugin(args []string) error {
	fset := flag.NewFlagSet("install-plugin", flag.ExitOnError)
	srcDir := fset.String("source", "", "Path to agy-byom plugin directory (default: ./plugin if present, else the copy embedded in this binary)")
	_ = fset.Parse(args)

	return installPluginWithBinary(*srcDir, canonicalExeIfExists())
}

func canonicalExeIfExists() string {
	if canon, err := antigravity.CanonicalExePath(); err == nil && canon != "" {
		if info, serr := os.Stat(canon); serr == nil && !info.IsDir() {
			return canon
		}
	}
	return ""
}

func installPluginWithBinary(srcDir, binPath string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dstDir := filepath.Join(home, ".gemini", "config", "plugins", "agy-byom")

	// Source resolution: explicit --source > ./plugin (repo checkout) > embedded copy.
	src := srcDir
	useEmbedded := false
	if src == "" {
		if _, err := os.Stat(filepath.Join("plugin", "plugin.json")); err == nil {
			src = "plugin"
		} else {
			useEmbedded = true
		}
	} else if _, err := os.Stat(filepath.Join(src, "plugin.json")); err != nil {
		return fmt.Errorf("plugin.json not found in %s", src)
	}

	if useEmbedded {
		if err := clearDirContents(dstDir); err != nil {
			return err
		}
		if err := extractEmbeddedPlugin(dstDir); err != nil {
			return err
		}
	} else {
		absSrc, err := filepath.Abs(src)
		if err != nil {
			return err
		}
		absDst, err := filepath.Abs(dstDir)
		if err != nil {
			return err
		}
		if absSrc == absDst {
			fmt.Printf("✓ Antigravity plugin already in place at:\n  %s\n", absDst)
			return nil
		}
		if err := clearDirContents(dstDir); err != nil {
			return err
		}
		if err := copyDir(src, dstDir); err != nil {
			return err
		}
	}
	// Migration: plugin <= 1.0.0 shipped a SessionStart hooks.json whose
	// injectSteps payload crashes the Antigravity IDE language server (2.5.x
	// proto scrubber panic). Remove any stale copy so old installs are safe.
	staleHooks := filepath.Join(dstDir, "hooks.json")
	if _, err := os.Stat(staleHooks); err == nil {
		if err := os.Remove(staleHooks); err == nil {
			fmt.Println("✓ Removed legacy SessionStart hook (crashes Antigravity IDE LS 2.5.x); status now lives in the Studio UI + MCP tools")
		}
	}
	patchInstalledPluginBinaryPaths(dstDir, binPath)
	fmt.Printf("✓ Installed Antigravity plugin (Sidecar UI, MCP, Rules, Skill) to:\n  %s\n", dstDir)
	return nil
}

func resolveInstalledBinaryPath(home string) string {
	candidates := []string{
		filepath.Join(home, ".local", "bin", "agy-byom"),
		filepath.Join(home, ".local", "bin", "agy-byom.exe"),
	}
	if canon, err := antigravity.CanonicalExePath(); err == nil && canon != "" {
		candidates = append([]string{canon}, candidates...)
	}
	if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		candidates = append([]string{filepath.Join(localApp, "agy-byom", "bin", "agy-byom.exe")}, candidates...)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, exe)
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

func rewriteMCPCommand(data []byte, exePath string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	servers, ok := doc["mcpServers"].(map[string]any)
	if !ok {
		return data, nil
	}
	srv, ok := servers["agy-byom-telemetry"].(map[string]any)
	if !ok {
		return data, nil
	}
	srv["command"] = exePath
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func patchInstalledPluginBinaryPaths(dstDir, preferredBinPath string) {
	binPath := strings.TrimSpace(preferredBinPath)
	if binPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		binPath = resolveInstalledBinaryPath(home)
	}
	if binPath == "" {
		return
	}

	mcpPath := filepath.Join(dstDir, "mcp_config.json")
	if raw, err := os.ReadFile(mcpPath); err == nil {
		if updated, rerr := rewriteMCPCommand(raw, binPath); rerr == nil {
			_ = os.WriteFile(mcpPath, updated, 0o644)
		}
	}

	// hooks.json is intentionally no longer shipped (IDE LS 2.5.x panics on
	// SessionStart injectSteps payloads). Nothing to patch here.
}

// clearDirContents empties dir without deleting it: a running MCP child holds
// dir as its CWD, which makes RemoveAll(dir) fail on Windows.
func clearDirContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// extractEmbeddedPlugin writes the plugin copy embedded in this binary
// (internal/plugin/dist) to dstDir, so release-binary users get the full
// BYOM Studio plugin without cloning the repository.
func extractEmbeddedPlugin(dstDir string) error {
	return fs.WalkDir(byomplugin.Assets, "dist", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("dist", path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := byomplugin.Assets.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	return antigravity.RunMCPServer(antigravity.EndpointBase(store.Get()))
}

func cmdHook(args []string) error {
	if len(args) == 0 {
		fmt.Println("{}")
		return nil
	}
	switch args[0] {
	case "session-start":
		store, err := config.NewStore("")
		if err != nil {
			fmt.Println("{}")
			return nil
		}
		antigravity.RunSessionStartHook(antigravity.EndpointBase(store.Get()))
	case "pre-tool-use":
		antigravity.RunPreToolUseHook()
	default:
		fmt.Println("{}")
	}
	return nil
}

// pushUnlockToRunningGateway applies the unlock flag to a running gateway so it
// takes effect without a service restart (CLI and gateway are separate processes
// sharing the vault). It round-trips the gateway's own config (masked secrets are
// preserved by UpdateFromAPI) with only the flag flipped. Errors are returned so
// callers can distinguish a live update from a setting saved only to the local vault.
func pushUnlockToRunningGateway(cfg config.Config, unlock bool) error {
	base := antigravity.EndpointBase(cfg)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(base + "/api/v1/config")
	if err != nil {
		return fmt.Errorf("read running gateway config: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return gatewayConfigHTTPError("GET", resp)
	}

	var wrap struct {
		Config *config.Config `json:"config"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&wrap); err != nil {
		return fmt.Errorf("decode running gateway config: %w", err)
	}
	if wrap.Config == nil || wrap.Config.SchemaVersion == 0 || wrap.Config.Server.Host == "" || wrap.Config.Server.Port == 0 {
		return fmt.Errorf("GET /api/v1/config returned an incomplete config object")
	}
	wrap.Config.Antigravity.UnlockOrchestrator = unlock
	body, err := json.Marshal(wrap.Config)
	if err != nil {
		return fmt.Errorf("encode updated gateway config: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/api/v1/config", strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("create gateway config update: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	r2, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("update running gateway config: %w", err)
	}
	defer r2.Body.Close()
	if r2.StatusCode < http.StatusOK || r2.StatusCode >= http.StatusMultipleChoices {
		return gatewayConfigHTTPError("POST", r2)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(r2.Body, 1<<20))
	return nil
}

func gatewayConfigHTTPError(method string, resp *http.Response) error {
	var payload struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&payload)
	detail := strings.Join(strings.Fields(payload.Error), " ")
	if runes := []rune(detail); len(runes) > 256 {
		detail = string(runes[:256])
	}
	if detail == "" {
		return fmt.Errorf("%s /api/v1/config returned HTTP %d", method, resp.StatusCode)
	}
	return fmt.Errorf("%s /api/v1/config returned HTTP %d: %s", method, resp.StatusCode, detail)
}
