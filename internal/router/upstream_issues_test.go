package router

import (
	"testing"

	"agy-byom/internal/config"
	"agy-byom/internal/protocol"
)

// TestUpstreamIssue_23_CompactionDecoupledFromBackgroundGuard verifies upstream #23:
// Compaction prompts ("summarize the conversation" / "compact summary") must NOT be
// hijacked by the background-guard into BackgroundModel with BackgroundEffort="minimal".
// Trigger: Resolve() with BackgroundGuard=true, BackgroundModel set, and compact prompt.
// PASS = request routes to the requested primary model ("direct"), not "background-guard".
// FAIL = request is hijacked to BackgroundModel with Reason="background-guard".
func TestUpstreamIssue_23_CompactionDecoupledFromBackgroundGuard(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID:       "p1",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  "https://api.example.com/v1",
		AuthType: "bearer",
		APIKey:   config.NewSecret("sk-test"),
		Models: []config.ModelConfig{
			{ID: "strong-model", Alias: "strong", Enabled: true, Inputs: []string{"text"}, ContextWindow: 200000, MaxTokens: 16384},
			{ID: "tiny-model", Alias: "tiny", Enabled: true, Inputs: []string{"text"}, ContextWindow: 32000, MaxTokens: 4096},
		},
	}}
	cfg.Routing.BackgroundGuard = true
	cfg.Routing.BackgroundModel = "p1/tiny-model"
	cfg.Routing.BackgroundEffort = "minimal"

	sig := protocol.RequestSignals{
		ApproxInputTokens: 800,
		SystemPreview:     "Please summarize the conversation into a compact summary for continuing later.",
		LastUserPreview:   "compact summary",
	}
	plan, err := Resolve(cfg, "strong-model", sig, nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if plan.Primary.Reason == "background-guard" || plan.Primary.Ref == "p1/tiny-model" {
		t.Fatalf("upstream #23 confirmed: compaction prompt was hijacked to %s (reason=%s, effort=%s)", plan.Primary.Ref, plan.Primary.Reason, plan.Primary.EffortOverride)
	}
}
