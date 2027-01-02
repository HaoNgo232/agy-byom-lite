package antigravity

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"agy-byom/internal/config"
)

func TestApplyAndRemoveSyncPreservesUserSettings(t *testing.T) {
	_, cfg := isolateSyncEnv(t)
	t.Setenv("ZDOTDIR", "")
	settingsPath := cfg.Antigravity.SettingsPath

	initial := `{
  "allowNonWorkspaceAccess": true,
  "model": "Gemini 4 Neon (High)",
  "trustedWorkspaces": ["/home/lucas/Documents/agy-byom"]
}`
	if err := os.WriteFile(settingsPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("write initial settings: %v", err)
	}
	cfg.Providers = []config.ProviderConfig{
		{
			ID:      "minimax",
			Name:    "Minimax",
			Enabled: true,
			API:     "openai-compatible",
			BaseURL: "https://api.minimax.example.com",
			APIKey:  config.NewSecret("sk-mm"),
			Models: []config.ModelConfig{{
				ID:            "MiniMax-M3.1-Flash",
				Alias:         "minimax-m3.1-flash",
				Name:          "MiniMax M3.1 Flash",
				Enabled:       true,
				ContextWindow: 1000000,
				MaxTokens:     512000,
			}},
		},
		{
			ID:      "qwen",
			Name:    "Qwen",
			Enabled: true,
			API:     "openai-compatible",
			BaseURL: "https://api.qwen.example.com",
			APIKey:  config.NewSecret("sk-qw"),
			Models: []config.ModelConfig{{
				ID:            "qwen4-max",
				Alias:         "qwen4-max",
				Name:          "Qwen 4 Max",
				Enabled:       true,
				Inputs:        []string{"text", "image", "video"},
				ContextWindow: 1000000,
				MaxTokens:     393216,
			}},
		},
	}
	config.AutoConfigureSmartRouting(&cfg)

	if err := applyCLISettings(cfg); err != nil {
		t.Fatalf("applyCLISettings: %v", err)
	}
	st := GetSyncStatus(cfg)
	if !st.BackupExists || len(st.SyncedKeys) != 2 || len(st.PendingKeys) != 0 {
		t.Fatalf("expected 2 synced models (MiniMax & Qwen) and backup, got %+v", st)
	}

	// Ensure original user settings were untouched AND customModelsConfig is a
	// keyed map (agy CLI rejects the legacy customModels array).
	raw, _ := os.ReadFile(settingsPath)
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	if doc["model"] != "Gemini 4 Neon (High)" {
		t.Fatalf("user model setting was clobbered: %+v", doc)
	}
	cmc := doc["customModelsConfig"].(map[string]any)
	if _, legacy := cmc["customModels"]; legacy {
		t.Fatalf("legacy customModels array still present: %#v", cmc)
	}
	if len(cmc) != 2 {
		t.Fatalf("expected 2 keyed custom models, got %#v", cmc)
	}
	for _, key := range []string{"MiniMax-M3.1-Flash", "qwen4-max"} {
		if _, ok := cmc[key].(map[string]any); !ok {
			t.Fatalf("missing custom model key %q in %#v", key, cmc)
		}
	}

	// Remove sync and verify cleanup
	st2, err := RemoveSync(cfg)
	if err != nil {
		t.Fatalf("RemoveSync: %v", err)
	}
	if len(st2.SyncedKeys) != 0 {
		t.Fatalf("expected 0 synced keys after remove, got %+v", st2)
	}
	raw2, _ := os.ReadFile(settingsPath)
	var doc2 map[string]any
	_ = json.Unmarshal(raw2, &doc2)
	if doc2["allowNonWorkspaceAccess"] != true {
		t.Fatalf("user setting lost after remove")
	}
}

func TestInteractiveHangRiskDetector(t *testing.T) {
	if r := detectInteractiveHangRisk("vim main.go"); r == "" {
		t.Fatalf("expected vim to be flagged")
	}
	if r := detectInteractiveHangRisk("git commit"); r == "" {
		t.Fatalf("expected bare git commit to be flagged")
	}
	if r := detectInteractiveHangRisk(`git commit -m "fix bug"`); r != "" {
		t.Fatalf("expected git commit -m to be allowed, got: %s", r)
	}
	if r := detectInteractiveHangRisk("go test ./..."); r != "" {
		t.Fatalf("expected go test to be allowed, got: %s", r)
	}
}

func TestApplyAndRemoveSyncSettingsChanged(t *testing.T) {
	_, cfg := isolateSyncEnv(t)
	t.Setenv("ZDOTDIR", "")

	if err := os.WriteFile(cfg.Antigravity.SettingsPath, []byte(`{"model":"Gemini 4 Neon (High)"}`), 0o600); err != nil {
		t.Fatalf("write CLI settings: %v", err)
	}
	if err := os.WriteFile(cfg.Antigravity.IDESettingsPath, []byte(`{"editor.fontSize":14}`), 0o600); err != nil {
		t.Fatalf("write IDE settings: %v", err)
	}

	addModel(&cfg, "alpha")

	// 1. First apply must report SettingsChanged=true across fresh surfaces.
	st, err := ApplySync(cfg)
	if err != nil {
		t.Fatalf("first ApplySync: %v", err)
	}
	if !st.InSync || !st.SettingsChanged {
		t.Fatalf("expected first apply inSync=true settingsChanged=true, got %+v", st)
	}
	rawJSON, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal SyncStatus: %v", err)
	}
	if !strings.Contains(string(rawJSON), `"settingsChanged":true`) {
		t.Fatalf("expected settingsChanged:true in JSON, got %s", rawJSON)
	}

	// Rewind mtimes on CLI and IDE settings to verify idempotent apply does not rewrite them.
	past := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(cfg.Antigravity.SettingsPath, past, past); err != nil {
		t.Fatalf("chtimes CLI settings: %v", err)
	}
	if err := os.Chtimes(cfg.Antigravity.IDESettingsPath, past, past); err != nil {
		t.Fatalf("chtimes IDE settings: %v", err)
	}

	// 2. Idempotent second apply must report SettingsChanged=false and leave JSON files untouched.
	st2, err := ApplySync(cfg)
	if err != nil {
		t.Fatalf("second ApplySync: %v", err)
	}
	if !st2.InSync || st2.SettingsChanged {
		t.Fatalf("expected idempotent apply inSync=true settingsChanged=false, got %+v", st2)
	}
	rawJSON2, err := json.Marshal(st2)
	if err != nil {
		t.Fatalf("marshal idempotent SyncStatus: %v", err)
	}
	if strings.Contains(string(rawJSON2), "settingsChanged") {
		t.Fatalf("expected settingsChanged omitted when false, got %s", rawJSON2)
	}
	if info, err := os.Stat(cfg.Antigravity.SettingsPath); err != nil || !info.ModTime().Equal(past) {
		t.Fatalf("CLI settings.json rewritten on idempotent apply: mtime=%v want %v (err=%v)", info.ModTime(), past, err)
	}
	if info, err := os.Stat(cfg.Antigravity.IDESettingsPath); err != nil || !info.ModTime().Equal(past) {
		t.Fatalf("IDE settings.json rewritten on idempotent apply: mtime=%v want %v (err=%v)", info.ModTime(), past, err)
	}

	// 3. Config change that does not affect Antigravity files stays SettingsChanged=false.
	cfg.Providers[0].APIKey = config.NewSecret("sk-rotated-key")
	cfg.Guardrails.MaxConcurrent = 7
	stNoop, err := ApplySync(cfg)
	if err != nil {
		t.Fatalf("non-sync config ApplySync: %v", err)
	}
	if stNoop.SettingsChanged {
		t.Fatalf("expected settingsChanged=false when only API key/guardrails changed, got %+v", stNoop)
	}

	// 4. Adding a model changes CLI settings.json -> SettingsChanged=true, then false on re-apply.
	addModel(&cfg, "beta")
	stAdd, err := ApplySync(cfg)
	if err != nil {
		t.Fatalf("add model ApplySync: %v", err)
	}
	if !stAdd.SettingsChanged || len(stAdd.SyncedKeys) != 2 {
		t.Fatalf("expected settingsChanged=true with 2 synced models, got %+v", stAdd)
	}
	if stAddAgain, err := ApplySync(cfg); err != nil || stAddAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after re-apply, got st=%+v err=%v", stAddAgain, err)
	}

	// 5. Renaming a model label changes CLI settings.json -> SettingsChanged=true.
	cfg.Providers[1].Models[0].Name = "Beta Renamed"
	if stRename, err := ApplySync(cfg); err != nil || !stRename.SettingsChanged {
		t.Fatalf("expected settingsChanged=true on model label rename, got st=%+v err=%v", stRename, err)
	}
	if stRenameAgain, err := ApplySync(cfg); err != nil || stRenameAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after rename re-apply, got st=%+v err=%v", stRenameAgain, err)
	}

	// 6. Disabling a model changes CLI settings.json -> SettingsChanged=true.
	cfg.Providers[1].Models[0].Enabled = false
	if stDisable, err := ApplySync(cfg); err != nil || !stDisable.SettingsChanged || len(stDisable.SyncedKeys) != 1 {
		t.Fatalf("expected settingsChanged=true with 1 model after disable, got st=%+v err=%v", stDisable, err)
	}
	if stDisableAgain, err := ApplySync(cfg); err != nil || stDisableAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after disable re-apply, got st=%+v err=%v", stDisableAgain, err)
	}

	// 7. IDE-only drift is detected -> SettingsChanged=true, then false.
	if err := os.WriteFile(cfg.Antigravity.IDESettingsPath, []byte(`{"editor.fontSize":14}`), 0o600); err != nil {
		t.Fatalf("reset IDE settings: %v", err)
	}
	if stIDE, err := ApplySync(cfg); err != nil || !stIDE.SettingsChanged {
		t.Fatalf("expected settingsChanged=true on IDE-only change, got st=%+v err=%v", stIDE, err)
	}
	if stIDEAgain, err := ApplySync(cfg); err != nil || stIDEAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after IDE re-apply, got st=%+v err=%v", stIDEAgain, err)
	}

	// 8. Desktop-hook-only (HKCU\Environment) drift is detected -> SettingsChanged=true, then false.
	userEnv := map[string]string{}
	fakeWinEnv(t, userEnv)
	fakeCertsForWinEnv(t, `C:\temp\ca-bundle.pem`)
	if stHook, err := ApplySync(cfg); err != nil || !stHook.SettingsChanged {
		t.Fatalf("expected settingsChanged=true on desktop-hook-only change, got st=%+v err=%v", stHook, err)
	}
	if stHookAgain, err := ApplySync(cfg); err != nil || stHookAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after desktop-hook re-apply, got st=%+v err=%v", stHookAgain, err)
	}

	// 9. RemoveSync reports true on first cleanup and false when already clean.
	stRem, err := RemoveSync(cfg)
	if err != nil {
		t.Fatalf("first RemoveSync: %v", err)
	}
	if !stRem.SettingsChanged {
		t.Fatalf("expected first RemoveSync settingsChanged=true, got %+v", stRem)
	}
	stRemAgain, err := RemoveSync(cfg)
	if err != nil {
		t.Fatalf("second RemoveSync: %v", err)
	}
	if stRemAgain.SettingsChanged {
		t.Fatalf("expected second RemoveSync settingsChanged=false, got %+v", stRemAgain)
	}
}

func TestApplySyncMigratesStaleSelectedModelLabel(t *testing.T) {
	_, cfg := isolateSyncEnv(t)
	t.Setenv("ZDOTDIR", "")
	cfg.Providers = []config.ProviderConfig{{
		ID:      "openai-1",
		Name:    "OpenAI Provider",
		Enabled: true,
		API:     "openai-compatible",
		BaseURL: "https://api.example.com/v1",
		APIKey:  config.NewSecret("sk-test"),
		Models: []config.ModelConfig{{
			ID:      "opencode-go/deepseek-v4.1-flash",
			Alias:   "opencode-go/deepseek-v4.1-flash",
			Name:    "DeepSeek V4.1 Flash",
			Enabled: true,
		}},
	}}
	path := cfg.Antigravity.SettingsPath

	// Migrate both the legacy customModels array and a stale selected model
	// alias whose label still carries the old "1017" suffix.
	legacy := `{
  "model": "DeepSeek V4.1 Flash 1017 (High)",
  "customModelsConfig": {
    "customModels": [
      {"label": "DeepSeek V4.1 Flash 1017", "modelName": "gemini-api://http://127.0.0.1:24180/models/deepseek-v4.1-flash"}
    ]
  }
}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}
	changed, err := applyCLISettingsWithChange(cfg)
	if err != nil || !changed {
		t.Fatalf("migrating apply: changed=%v err=%v", changed, err)
	}
	raw, _ := os.ReadFile(path)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal migrated settings: %v", err)
	}
	if doc["model"] != "DeepSeek V4.1 Flash (High)" {
		t.Fatalf("stale selected model not migrated: %v", doc["model"])
	}
	cmc := doc["customModelsConfig"].(map[string]any)
	if _, legacyPresent := cmc["customModels"]; legacyPresent {
		t.Fatalf("legacy customModels array still present")
	}
	entry, ok := cmc["opencode-go/deepseek-v4.1-flash"].(map[string]any)
	if !ok || entry["label"] != "DeepSeek V4.1 Flash" {
		t.Fatalf("expected keyed DeepSeek model, got %#v", cmc)
	}
	if changed, err := applyCLISettingsWithChange(cfg); err != nil || changed {
		t.Fatalf("idempotent apply after migration: changed=%v err=%v", changed, err)
	}

	// Already-migrated files no longer have the legacy array, so the version
	// suffix fallback must still rewrite the stale alias.
	if err := os.WriteFile(path, []byte(`{"model":"DeepSeek V4.1 Flash 1017 (High)","customModelsConfig":{}}`), 0o600); err != nil {
		t.Fatalf("write stale settings: %v", err)
	}
	if err := applyCLISettings(cfg); err != nil {
		t.Fatalf("apply stale settings: %v", err)
	}
	raw, _ = os.ReadFile(path)
	doc = nil
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal stale settings: %v", err)
	}
	if doc["model"] != "DeepSeek V4.1 Flash (High)" {
		t.Fatalf("version-suffixed stale model not migrated: %v", doc["model"])
	}

	// An unrelated native model selection must be left alone.
	if err := os.WriteFile(path, []byte(`{"model":"Gemini 4 Neon (High)","customModelsConfig":{}}`), 0o600); err != nil {
		t.Fatalf("write native settings: %v", err)
	}
	if err := applyCLISettings(cfg); err != nil {
		t.Fatalf("apply native settings: %v", err)
	}
	raw, _ = os.ReadFile(path)
	doc = nil
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal native settings: %v", err)
	}
	if doc["model"] != "Gemini 4 Neon (High)" {
		t.Fatalf("native model selection was rewritten: %v", doc["model"])
	}
}

func TestApplySyncCleansUpWhenNoEnabledModels(t *testing.T) {
	_, cfg := isolateSyncEnv(t)
	t.Setenv("ZDOTDIR", "")

	if err := os.WriteFile(cfg.Antigravity.SettingsPath, []byte(`{"model":"Gemini 4 Neon (High)"}`), 0o600); err != nil {
		t.Fatalf("write CLI settings: %v", err)
	}
	if err := os.WriteFile(cfg.Antigravity.IDESettingsPath, []byte(`{"editor.fontSize":14}`), 0o600); err != nil {
		t.Fatalf("write IDE settings: %v", err)
	}

	addModel(&cfg, "alpha")
	stOn, err := ApplySync(cfg)
	if err != nil || !stOn.InSync {
		t.Fatalf("ApplySync with enabled model: st=%+v err=%v", stOn, err)
	}

	// Disabling all models/providers and re-syncing must strip Gemini proxy env overrides
	// so native Antigravity models are not routed into a disabled BYOM gateway.
	cfg.Providers[0].Models[0].Enabled = false
	stOff, err := ApplySync(cfg)
	if err != nil {
		t.Fatalf("ApplySync after disabling all models: %v", err)
	}
	if !stOff.SettingsChanged {
		t.Fatalf("expected SettingsChanged=true when cleaning up overrides after disabling all models")
	}
	rawIDE, err := os.ReadFile(cfg.Antigravity.IDESettingsPath)
	if err != nil {
		t.Fatalf("read IDE settings: %v", err)
	}
	var ideDoc map[string]any
	if err := json.Unmarshal(rawIDE, &ideDoc); err != nil {
		t.Fatalf("unmarshal IDE settings: %v", err)
	}
	if _, hasURL := ideDoc[ideCloudCodeURLKey]; hasURL {
		t.Fatalf("expected %s removed when no BYOM models are enabled", ideCloudCodeURLKey)
	}
	if _, hasEnv := ideDoc[ideLSEnvKey]; hasEnv {
		t.Fatalf("expected %s removed when no BYOM models are enabled, got %+v", ideLSEnvKey, ideDoc[ideLSEnvKey])
	}
	if stOff.DesktopHook.Installed {
		t.Fatalf("expected desktop hook uninstalled when no BYOM models or orchestrator overrides are active")
	}
}
