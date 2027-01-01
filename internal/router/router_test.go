package router

import (
	"testing"
	"time"

	"agy-byom/internal/config"
	"agy-byom/internal/protocol"
)

func testConfig() config.Config {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{
		{
			ID:       "main",
			Name:     "Main OpenAI-Compatible",
			Enabled:  true,
			API:      "openai-compatible",
			BaseURL:  "https://api.example.com/v1",
			AuthType: "bearer",
			APIKey:   config.NewSecret("sk-main"),
			Models: []config.ModelConfig{
				{
					ID:            "MiniMax-M3.1-Flash",
					Alias:         "minimax-m3.1-flash",
					Enabled:       true,
					Inputs:        []string{"text"},
					SupportsTools: true,
				},
				{
					ID:            "qwen4-max",
					Alias:         "qwen4-max",
					Enabled:       true,
					Inputs:        []string{"text", "image", "video"},
					SupportsTools: true,
				},
			},
		},
	}
	config.AutoConfigureSmartRouting(&cfg)
	return cfg
}

func TestIsExplicitlyConfiguredModelDoesNotTreatTierMatchesAsModelAliases(t *testing.T) {
	cfg := testConfig()
	cfg.Routing.TierMap["pro"] = "main/qwen4-max"

	if !IsConfiguredModel(cfg, "gemini-4-neon") {
		t.Fatal("expected legacy configured-model predicate to include pro tier matches")
	}
	if IsExplicitlyConfiguredModel(cfg, "gemini-4-neon") {
		t.Fatal("native Gemini tier name must not count as an explicit BYOM model")
	}
	if !IsExplicitlyConfiguredModel(cfg, "qwen4-max") {
		t.Fatal("configured model ID should be explicit")
	}
	if !IsExplicitlyConfiguredModel(cfg, "minimax-m3.1-flash") {
		t.Fatal("configured model alias should be explicit")
	}
}

func TestTierAndMultimodalAndBackgroundAndFallbackRouting(t *testing.T) {
	cfg := testConfig()
	guard := NewGuard(cfg.Guardrails)

	// 1. Flash tier -> MiniMax
	plan, err := Resolve(cfg, "flash", protocol.RequestSignals{}, guard)
	if err != nil {
		t.Fatalf("resolve flash: %v", err)
	}
	if plan.Primary.Ref != "main/MiniMax-M3.1-Flash" {
		t.Fatalf("expected main/MiniMax-M3.1-Flash for flash, got %s", plan.Primary.Ref)
	}

	// 2. Pro tier -> Qwen
	plan, err = Resolve(cfg, "pro", protocol.RequestSignals{}, guard)
	if err != nil {
		t.Fatalf("resolve pro: %v", err)
	}
	if plan.Primary.Ref != "main/qwen4-max" {
		t.Fatalf("expected main/qwen4-max for pro, got %s", plan.Primary.Ref)
	}

	// 3. Request targeting MiniMax with image -> auto-reroutes to Qwen
	plan, err = Resolve(cfg, "minimax-m3.1-flash", protocol.RequestSignals{HasImage: true}, guard)
	if err != nil {
		t.Fatalf("resolve multimodal: %v", err)
	}
	if plan.Primary.Ref != "main/qwen4-max" || plan.Primary.Reason != "multimodal-reroute" {
		t.Fatalf("expected multimodal reroute to main/qwen4-max, got %s (%s)", plan.Primary.Ref, plan.Primary.Reason)
	}

	// 4. Background title generation targeting Pro -> guarded to MiniMax minimal effort
	plan, err = Resolve(cfg, "qwen4-max", protocol.RequestSignals{
		SystemPreview: "Generate a short title for this conversation",
	}, guard)
	if err != nil {
		t.Fatalf("resolve background: %v", err)
	}
	if plan.Primary.Ref != "main/MiniMax-M3.1-Flash" || plan.Primary.Reason != "background-guard" || plan.Primary.EffortOverride != "minimal" {
		t.Fatalf("expected background guard -> minimax minimal, got %+v", plan.Primary)
	}

	// 4b. Normal interactive turn on chosen model must NOT be rerouted
	plan, err = Resolve(cfg, "qwen4-max", protocol.RequestSignals{
		SystemPreview:   "You are a helpful coding assistant.",
		LastUserPreview: "Please refactor this function and add tests.",
		HasTools:        true,
	}, guard)
	if err != nil {
		t.Fatalf("resolve interactive: %v", err)
	}
	if plan.Primary.Ref != "main/qwen4-max" || plan.Primary.Reason != "direct" {
		t.Fatalf("expected direct main/qwen4-max route for interactive turn, got %s (%s)", plan.Primary.Ref, plan.Primary.Reason)
	}

	// 5. Fallback chain includes the sibling model under the same single provider
	if len(plan.Fallbacks) != 1 || plan.Fallbacks[0].Ref != "main/MiniMax-M3.1-Flash" {
		t.Fatalf("expected fallback to sibling model main/MiniMax-M3.1-Flash, got %+v", plan.Fallbacks)
	}
}

func TestHiddenModelSkippedFromImplicitFallbackAndDefault(t *testing.T) {
	cfg := testConfig()
	cfg.Providers[0].Models = append(cfg.Providers[0].Models, config.ModelConfig{
		ID:      "hidden-model",
		Alias:   "hidden-model",
		Enabled: true,
		Hidden:  true,
		Inputs:  []string{"text"},
	})
	cfg.Routing.DefaultModel = ""
	cfg.Routing.FallbackOrder = nil

	plan, err := Resolve(cfg, "qwen4-max", protocol.RequestSignals{}, NewGuard(cfg.Guardrails))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	for _, fb := range plan.Fallbacks {
		if fb.Ref == "main/hidden-model" {
			t.Fatalf("expected hidden model skipped from implicit fallback list, got %+v", plan.Fallbacks)
		}
	}
}

func TestTierStrictMatchAndHalfOpenSingleProbe(t *testing.T) {
	cfg := testConfig()
	guard := NewGuard(cfg.Guardrails)

	// Substring false-positive regression: "prometheus" must NOT match "pro" tier
	plan, err := Resolve(cfg, "prometheus", protocol.RequestSignals{}, guard)
	if err != nil {
		t.Fatalf("resolve prometheus: %v", err)
	}
	if plan.Primary.Reason != "default" {
		t.Fatalf("expected prometheus to fall back to default route, got reason=%s", plan.Primary.Reason)
	}

	// Half-open single-probe gate: after cooldown expires, only 1 concurrent probe is allowed
	b := guard.getOrCreate("main")
	b.consecutiveFailures = cfg.Guardrails.BreakerFailureLimit
	b.openUntil = time.Now().Add(-time.Millisecond)
	if !guard.AllowProvider("main") {
		t.Fatalf("expected first half-open probe to be allowed")
	}
	if guard.AllowProvider("main") {
		t.Fatalf("expected second concurrent half-open probe to be blocked until first completes")
	}
	guard.RecordSuccess("main")
	if !guard.AllowProvider("main") {
		t.Fatalf("expected provider allowed again after RecordSuccess")
	}
}

func TestResolveOrchestratorPlaceholder(t *testing.T) {
	cfg := testConfig()
	guard := NewGuard(cfg.Guardrails)

	cfg.Antigravity.UnlockOrchestrator = true
	plan, err := Resolve(cfg, "gemini-pro-orchestrator", protocol.RequestSignals{}, guard)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if plan.Primary.Reason != "orchestrator-placeholder" {
		t.Fatalf("expected orchestrator-placeholder route, got %q (%s)", plan.Primary.Reason, plan.Primary.Ref)
	}
	if plan.Primary.Ref != "main/MiniMax-M3.1-Flash" {
		t.Fatalf("expected first orchestrator-role BYOM model, got %s", plan.Primary.Ref)
	}

	cfg.Antigravity.UnlockOrchestrator = false
	plan, err = Resolve(cfg, "gemini-pro-orchestrator", protocol.RequestSignals{}, guard)
	if err == nil && plan.Primary.Reason == "orchestrator-placeholder" {
		t.Fatalf("placeholder route active while unlock disabled")
	}
}

func TestBuildCatalogMatchesModelsPrefixID(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID:       "gemini-api-1",
		Name:     "Google AI Studio 1",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  "https://generativelanguage.googleapis.com/v1beta/openai",
		AuthType: "bearer",
		APIKey:   config.NewSecret("sk-gem"),
		Models: []config.ModelConfig{
			{
				ID:      "models/gemini-3.8-flash",
				Alias:   "models-gemini-3.8-flash",
				Name:    "Gemini 3.8 Flash",
				Enabled: true,
			},
			{
				ID:      "backup-model",
				Alias:   "backup-model",
				Enabled: true,
			},
		},
	}}
	cfg.Routing.DefaultModel = "gemini-api-1/backup-model"
	guard := NewGuard(cfg.Guardrails)

	plan, err := Resolve(cfg, "models/gemini-3.8-flash", protocol.RequestSignals{}, guard)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if plan.Primary.Ref != "gemini-api-1/models/gemini-3.8-flash" || plan.Primary.Reason != "direct" {
		t.Fatalf("expected direct route to models/gemini-3.8-flash, got %s (%s)", plan.Primary.Ref, plan.Primary.Reason)
	}
}
