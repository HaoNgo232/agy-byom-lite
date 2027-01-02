package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"agy-byom/internal/config"
)

// TestUpstreamIssue_62_LaunchAgySetsCloudCodeAndGoogleAPIKey verifies upstream #62:
// `agy-byom agy` should export CLOUD_CODE_URL and GOOGLE_API_KEY and avoid forcing
// GEMINI_API_KEY=agy-byom-local (which removes native Orchestrator mode on newer agy CLI).
func TestUpstreamIssue_62_LaunchAgySetsCloudCodeAndGoogleAPIKey(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("AGY_BYOM_CONFIG_DIR", cfgDir)
	// Keep the test hermetic on developer machines where the installed gateway
	// wrote GEMINI_API_KEY/GOOGLE_API_KEY into the user environment.
	t.Setenv("GEMINI_API_KEY", "stale-host-key")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("CLOUD_CODE_URL", "")
	t.Setenv("GOOGLE_GEMINI_BASE_URL", "")
	t.Setenv("GEMINI_API_BASE_URL", "")
	t.Setenv("AICODE_ENDPOINT_URL", "")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()
	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())

	cfg := config.DefaultConfig()
	cfg.Server.Host = "127.0.0.1"
	cfg.Server.Port = port
	store, err := config.NewStore(filepath.Join(cfgDir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	envDump := filepath.Join(t.TempDir(), "env.txt")
	if runtime.GOOS == "windows" {
		script := "@echo off\r\necho CLOUD_CODE_URL=%CLOUD_CODE_URL%> \"" + envDump + "\"\r\necho GOOGLE_API_KEY=%GOOGLE_API_KEY%>> \"" + envDump + "\"\r\necho GEMINI_API_KEY=%GEMINI_API_KEY%>> \"" + envDump + "\"\r\n"
		if err := os.WriteFile(filepath.Join(binDir, "agy.cmd"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	} else {
		script := "#!/bin/sh\n{\n  echo \"CLOUD_CODE_URL=$CLOUD_CODE_URL\"\n  echo \"GOOGLE_API_KEY=$GOOGLE_API_KEY\"\n  echo \"GEMINI_API_KEY=$GEMINI_API_KEY\"\n} > \"" + envDump + "\"\n"
		if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if err := cmdLaunchAgy(nil); err != nil {
		t.Fatalf("cmdLaunchAgy: %v", err)
	}
	raw, err := os.ReadFile(envDump)
	if err != nil {
		t.Fatalf("read env dump: %v", err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			got[k] = v
		}
	}
	var errs []string
	if got["CLOUD_CODE_URL"] == "" {
		errs = append(errs, "CLOUD_CODE_URL not set")
	}
	if got["GOOGLE_API_KEY"] == "" {
		errs = append(errs, "GOOGLE_API_KEY not set")
	}
	if got["GEMINI_API_KEY"] == "agy-byom-local" {
		errs = append(errs, "GEMINI_API_KEY forced to agy-byom-local")
	}
	if got["GEMINI_API_KEY"] == "stale-host-key" {
		errs = append(errs, "inherited GEMINI_API_KEY leaked into child env")
	}
	if len(errs) > 0 {
		t.Fatalf("upstream #62 confirmed: cmdLaunchAgy env gaps: %s (got=%v)", strings.Join(errs, "; "), got)
	}
}

// TestUpstreamIssue_141_NewModelDefaultsToTextAndImage verifies upstream #141:
// `agy-byom lite setup` should default new models to inputs ["text", "image"]
// instead of ["text"] only.
func TestUpstreamIssue_141_NewModelDefaultsToTextAndImage(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	_, _ = captureSyncCommandOutput(t, func() error {
		return cmdLiteSetup([]string{"--config", cfgPath, "--url", "https://api.example.com/v1", "--key", "sk-dummy", "--models", "gpt-4.1", "--sync=false"})
	})
	store, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Get()
	if len(cfg.Providers) != 1 || len(cfg.Providers[0].Models) != 1 {
		t.Fatalf("unexpected saved config: %+v", cfg.Providers)
	}
	inputs := cfg.Providers[0].Models[0].Inputs
	hasText, hasImg := false, false
	for _, in := range inputs {
		if in == "text" {
			hasText = true
		}
		if in == "image" {
			hasImg = true
		}
	}
	if !hasText || !hasImg {
		t.Fatalf("upstream #141 confirmed: lite setup defaulted model inputs to %v, want [text image]", inputs)
	}
}

// TestUpstreamIssue_150_DoctorWarnsFallbackDisabledWithOrder verifies part (1) of upstream #150:
// `agy-byom doctor --json` should warn when fallbackOrder is configured while fallbackEnabled=false.
func TestUpstreamIssue_150_DoctorWarnsFallbackDisabledWithOrder(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.json")
	store, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Get()
	cfg.Server.Port = 59997 // unused loopback port so doctor does not touch live gateway
	cfg.Providers = []config.ProviderConfig{{
		ID:       "p1",
		Name:     "P1",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  "https://api.example.com/v1",
		AuthType: "bearer",
		APIKey:   config.NewSecret("sk-1"),
		Models: []config.ModelConfig{
			{ID: "m1", Alias: "m1", Enabled: true, Inputs: []string{"text"}},
			{ID: "m2", Alias: "m2", Enabled: true, Inputs: []string{"text"}},
		},
	}}
	cfg.Routing.FallbackEnabled = false
	cfg.Routing.FallbackOrder = []string{"p1/m1", "p1/m2"}
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}

	stdout, _ := captureSyncCommandOutput(t, func() error {
		return cmdDoctor([]string{"--config", cfgPath, "--json"})
	})
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("invalid doctor JSON: %v\nraw: %s", err, stdout)
	}
	warnings, _ := doc["warnings"].([]any)
	found := false
	for _, w := range warnings {
		if s, ok := w.(string); ok && strings.Contains(strings.ToLower(s), "fallback") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("upstream #150 part (1) confirmed: doctor --json emitted no fallback warning when fallbackOrder is set with fallbackEnabled=false (warnings=%v)", doc["warnings"])
	}
}
