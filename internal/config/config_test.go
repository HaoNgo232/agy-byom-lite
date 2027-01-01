package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func sampleProviders() []ProviderConfig {
	return []ProviderConfig{
		{
			ID:       "main",
			Name:     "Main OpenAI-Compatible",
			Enabled:  true,
			API:      "openai-compatible",
			BaseURL:  "https://api.example.com/v1",
			AuthType: "bearer",
			APIKey:   NewSecret("sk-test-minimax-secret-123456"),
			Source:   "manual",
			Models: []ModelConfig{
				{
					ID:        "MiniMax-M3.1-Flash",
					Alias:     "minimax-m3.1-flash",
					Name:      "MiniMax M3.1 Flash",
					Enabled:   true,
					Inputs:    []string{"text"},
					Reasoning: true,
					Thinking: ThinkingConfig{
						Mode:         "enabled",
						Efforts:      []string{"minimal", "low", "medium", "high", "xhigh", "max"},
						DefaultLevel: "high",
					},
					ContextWindow: 1000000,
					MaxTokens:     512000,
					SupportsTools: true,
				},
				{
					ID:        "qwen4-max",
					Alias:     "qwen4-max",
					Name:      "Qwen 4 Max",
					Enabled:   true,
					Inputs:    []string{"text", "image", "video"},
					Reasoning: true,
					Thinking: ThinkingConfig{
						Mode:         "enabled",
						Efforts:      []string{"low", "high", "xhigh"},
						DefaultLevel: "high",
					},
					ContextWindow: 1000000,
					MaxTokens:     393216,
					SupportsTools: true,
				},
			},
		},
	}
}

func TestAutoConfigureSmartRouting(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers = sampleProviders()
	AutoConfigureSmartRouting(&cfg)
	if cfg.Routing.TierMap["flash"] != "main/MiniMax-M3.1-Flash" {
		t.Fatalf("expected flash tier -> main/MiniMax-M3.1-Flash, got %q", cfg.Routing.TierMap["flash"])
	}
	if cfg.Routing.TierMap["pro"] != "main/qwen4-max" {
		t.Fatalf("expected pro tier -> main/qwen4-max, got %q", cfg.Routing.TierMap["pro"])
	}
	if cfg.Routing.MultimodalModel != "main/qwen4-max" {
		t.Fatalf("expected multimodal -> main/qwen4-max, got %q", cfg.Routing.MultimodalModel)
	}
	if cfg.Routing.BackgroundModel != "main/MiniMax-M3.1-Flash" {
		t.Fatalf("expected background -> main/MiniMax-M3.1-Flash, got %q", cfg.Routing.BackgroundModel)
	}
}

func TestSecretRedactionAndVaultRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	cfg := store.Get()
	cfg.Providers = sampleProviders()
	AutoConfigureSmartRouting(&cfg)
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Verify standard JSON marshaling never leaks raw secrets
	publicJSON, err := json.Marshal(store.Get())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(publicJSON), "sk-test-minimax-secret-123456") {
		t.Fatalf("raw secret leaked in public JSON: %s", string(publicJSON))
	}

	// Verify UpdateFromAPI preserves stored secret when UI sends masked placeholder
	incoming := store.Get()
	incoming.Providers[0].APIKey = NewSecret(incoming.Providers[0].APIKey.Masked())
	updated, err := store.UpdateFromAPI(incoming)
	if err != nil {
		t.Fatalf("UpdateFromAPI: %v", err)
	}
	if updated.Providers[0].APIKey.Expose() != "sk-test-minimax-secret-123456" {
		t.Fatalf("secret was lost during masked UI update")
	}

	// Verify file permissions are 0600 on Unix (Windows has no POSIX mode bits;
	// vault protection there relies on the user-profile ACL).
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
}

func TestSSRFValidation(t *testing.T) {
	if err := ValidateUpstreamURL("https://api.minimax.example.com", false); err != nil {
		t.Fatalf("expected valid https url: %v", err)
	}
	if err := ValidateUpstreamURL("http://127.0.0.1:8080", false); err != nil {
		t.Fatalf("expected valid localhost url: %v", err)
	}
	if err := ValidateUpstreamURL("http://192.168.1.50:8080", false); err == nil {
		t.Fatalf("expected LAN http url to be rejected when allowInsecureLan=false")
	}
	if err := ValidateUpstreamURL("http://192.168.1.50:8080", true); err != nil {
		t.Fatalf("expected LAN http url allowed when opt-in enabled: %v", err)
	}
	if err := ValidateUpstreamURL("https://169.254.169.254/latest/meta-data", true); err == nil {
		t.Fatalf("expected metadata endpoint to be blocked")
	}
	if err := ValidateListenHost("0.0.0.0"); err == nil {
		t.Fatalf("expected 0.0.0.0 bind to be rejected")
	}
}

func TestStoreLoadValidatesAndCustomHeadersMasked(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	// Hand-edited 0.0.0.0 host must be rejected on Store.Load()
	badJSON := `{"schemaVersion":1,"server":{"host":"0.0.0.0","port":24180}}`
	if err := os.WriteFile(path, []byte(badJSON), 0o600); err != nil {
		t.Fatalf("write bad config: %v", err)
	}
	if _, err := NewStore(path); err == nil {
		t.Fatalf("expected NewStore to reject hand-edited 0.0.0.0 host")
	}

	// CustomHeaders masked on JSON marshal and preserved across UpdateFromAPI
	path2 := filepath.Join(dir, "config2.json")
	store, err := NewStore(path2)
	if err != nil {
		t.Fatalf("NewStore2: %v", err)
	}
	cfg := store.Get()
	cfg.Providers = []ProviderConfig{{
		ID:            "p1",
		Name:          "P1",
		Enabled:       true,
		API:           "openai-compatible",
		BaseURL:       "https://api.example.com/v1",
		AuthType:      "bearer",
		APIKey:        NewSecret("sk-real-secret-9999"),
		CustomHeaders: map[string]string{"X-Gateway": "gw-secret-value-8888"},
		Models:        []ModelConfig{{ID: "m1", Alias: "m1", Enabled: true}},
	}}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	pub, _ := json.Marshal(store.Get())
	if strings.Contains(string(pub), "gw-secret-value-8888") {
		t.Fatalf("CustomHeaders raw value leaked in public JSON: %s", string(pub))
	}

	incoming := store.Get()
	incoming.Providers[0].APIKey = NewSecret(incoming.Providers[0].APIKey.Masked())
	incoming.Providers[0].CustomHeaders["X-Gateway"] = NewSecret("gw-secret-value-8888").Masked()
	updated, err := store.UpdateFromAPI(incoming)
	if err != nil {
		t.Fatalf("UpdateFromAPI: %v", err)
	}
	if updated.Providers[0].CustomHeaders["X-Gateway"] != "gw-secret-value-8888" {
		t.Fatalf("expected CustomHeaders secret preserved, got %q", updated.Providers[0].CustomHeaders["X-Gateway"])
	}

	// Lite enforces at most 1 provider
	multi := store.Get()
	multi.Providers = append(multi.Providers, ProviderConfig{
		ID:       "p2",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  "https://api.example.com/v1",
		AuthType: "bearer",
		APIKey:   NewSecret("sk-second-real-key"),
		Models:   []ModelConfig{{ID: "m2", Alias: "m2", Enabled: true}},
	})
	if err := ValidateConfig(&multi); err == nil || !strings.Contains(err.Error(), "at most 1 provider") {
		t.Fatalf("expected multi-provider config to be rejected, got %v", err)
	}

	// New provider cannot persist masked placeholder as key
	path3 := filepath.Join(dir, "config3.json")
	store3, err := NewStore(path3)
	if err != nil {
		t.Fatalf("NewStore3: %v", err)
	}
	fresh := store3.Get()
	fresh.Providers = []ProviderConfig{{
		ID:       "p2",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  "https://api.example.com/v1",
		AuthType: "bearer",
		APIKey:   NewSecret("sk-a••••9f2e"),
		Models:   []ModelConfig{{ID: "m2", Alias: "m2", Enabled: true}},
	}}
	if _, err := store3.UpdateFromAPI(fresh); err == nil {
		t.Fatalf("expected masked placeholder for new provider to be rejected")
	}

	// OpenAI-compatible dialect aliases normalize to openai-compatible; others are rejected by ValidateConfig
	for _, alias := range []string{"", "openai", "openai-compatible", "openai-completions", "chat-completions"} {
		if got := NormalizeAPIType(alias); got != "openai-compatible" {
			t.Fatalf("expected %q -> openai-compatible, got %q", alias, got)
		}
	}
	for _, rejected := range []string{"anthropic", "anthropic-messages", "responses", "openai-responses", "gemini-native", "kiro"} {
		cfgBad := DefaultConfig()
		cfgBad.Providers = []ProviderConfig{{
			ID:       "p-bad",
			Enabled:  true,
			API:      NormalizeAPIType(rejected),
			BaseURL:  "https://api.example.com/v1",
			AuthType: "bearer",
			APIKey:   NewSecret("sk-test"),
			Models:   []ModelConfig{{ID: "m1", Alias: "m1", Enabled: true}},
		}}
		if err := ValidateConfig(&cfgBad); err == nil {
			t.Fatalf("expected dialect %q to be rejected by ValidateConfig", rejected)
		}
	}
}

func TestLegacySourceAndTagSanitizedOnLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	legacyJSON := `{
  "schemaVersion": 1,
  "server": {"host": "127.0.0.1", "port": 24180},
  "providers": [
    {
      "id": "main",
      "name": "Main",
      "enabled": true,
      "api": "openai-compatible",
      "baseUrl": "https://api.example.com/v1",
      "auth": "bearer",
      "apiKey": "sk-legacy-secret-123456",
      "source": "omp",
      "models": [
        {
          "id": "MiniMax-M3.1-Flash",
          "alias": "minimax-m3.1-flash",
          "name": "MiniMax M3.1 Flash",
          "enabled": true,
          "tags": ["omp", "unlimited", "fast"]
        },
        {
          "id": "MiniMax-Only-Legacy-Tag",
          "alias": "minimax-only-legacy-tag",
          "name": "MiniMax Only Legacy Tag",
          "enabled": true,
          "tags": ["OMP"]
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := store.Get()
	if len(cfg.Providers) != 1 {
		t.Fatalf("expected 1 provider preserved, got %d", len(cfg.Providers))
	}

	mm := cfg.Providers[0]
	if mm.Source != "manual" {
		t.Fatalf("expected legacy source converted to manual, got %q", mm.Source)
	}
	if mm.APIKey.Expose() != "sk-legacy-secret-123456" {
		t.Fatalf("expected API key preserved verbatim")
	}
	if len(mm.Models) != 2 {
		t.Fatalf("expected 2 models preserved, got %d", len(mm.Models))
	}
	if got := strings.Join(mm.Models[0].Tags, ","); got != "unlimited,fast" {
		t.Fatalf("expected legacy tag stripped from model 0, got %v", mm.Models[0].Tags)
	}
	if len(mm.Models[1].Tags) != 0 {
		t.Fatalf("expected model 1 tags empty after stripping legacy tag, got %v", mm.Models[1].Tags)
	}

	// Saving persists the cleaned metadata while preserving secrets.
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	savedRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(strings.ToLower(string(savedRaw)), `"omp"`) {
		t.Fatalf("legacy source or tag persisted to disk:\n%s", string(savedRaw))
	}
	if !strings.Contains(string(savedRaw), "sk-legacy-secret-123456") {
		t.Fatalf("API key lost on save")
	}
}
