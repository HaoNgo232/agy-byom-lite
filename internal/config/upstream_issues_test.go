package config

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestUpstreamIssue_22_PreserveReasoningConfigField verifies upstream #22:
// ModelConfig must support an opt-in preserveReasoning JSON field.
// Trigger: JSON unmarshal + marshal round-trip of ModelConfig containing "preserveReasoning": true.
// PASS = "preserveReasoning" is retained on round-trip.
// FAIL = field is silently dropped because ModelConfig lacks PreserveReasoning (bug exists in lite).
func TestUpstreamIssue_22_PreserveReasoningConfigField(t *testing.T) {
	raw := `{"id":"qwen4-max","alias":"qwen4-max","name":"Qwen 4 Max","enabled":true,"preserveReasoning":true}`
	var m ModelConfig
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(out), `"preserveReasoning":true`) {
		t.Fatalf("upstream #22 confirmed: ModelConfig dropped preserveReasoning field on round-trip: %s", out)
	}
}

// TestUpstreamIssue_25_AccountIDTemplateURLAndPricingFields verifies upstream #25:
// Provider URLs containing {accountId} templates must remain valid without mutation,
// and ModelConfig should preserve cacheCreatePerM pricing fields.
// Trigger: ValidateConfig with Cloudflare-style {accountId} URL + JSON round-trip of cacheCreatePerM.
// PASS = {accountId} URL validates intact AND cacheCreatePerM round-trips.
// FAIL = either {accountId} template URL is rejected/mutated OR cacheCreatePerM is dropped.
func TestUpstreamIssue_25_AccountIDTemplateURLAndPricingFields(t *testing.T) {
	tmplURL := "https://api.cloudflare.com/client/v4/accounts/{accountId}/ai/v1"
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{{
		ID:       "workers-ai",
		Name:     "Workers AI",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  tmplURL,
		AuthType: "bearer",
		APIKey:   NewSecret("cf-test-key"),
		Models: []ModelConfig{{
			ID:      "llama-3",
			Alias:   "llama-3",
			Enabled: true,
		}},
	}}
	if err := ValidateConfig(&cfg); err != nil {
		t.Fatalf("upstream #25 confirmed: ValidateConfig rejected {accountId} template URL %q: %v", tmplURL, err)
	}
	if cfg.Providers[0].BaseURL != tmplURL {
		t.Fatalf("upstream #25 confirmed: ValidateConfig mutated {accountId} URL from %q to %q", tmplURL, cfg.Providers[0].BaseURL)
	}

	raw := `{"id":"m1","alias":"m1","enabled":true,"cacheCreatePerM":3.75}`
	var m ModelConfig
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, _ := json.Marshal(m)
	if !strings.Contains(string(out), `"cacheCreatePerM":3.75`) {
		t.Fatalf("upstream #25 confirmed: ModelConfig dropped cacheCreatePerM pricing field: %s", out)
	}
}

// TestUpstreamIssue_36_HiddenAndFallbackOnStatusesConfig verifies upstream #36 config fields:
// ModelConfig.hidden (for quota-pool/alias targets) and RoutingConfig.fallbackOnStatuses.
// Trigger: JSON round-trip of hidden=true and fallbackOnStatuses=["429","503"].
// PASS = both fields round-trip intact.
// FAIL = one or both fields are dropped (absent in lite).
func TestUpstreamIssue_36_HiddenAndFallbackOnStatusesConfig(t *testing.T) {
	mRaw := `{"id":"pool-1","alias":"pool-1","enabled":true,"hidden":true}`
	var m ModelConfig
	if err := json.Unmarshal([]byte(mRaw), &m); err != nil {
		t.Fatalf("unmarshal model: %v", err)
	}
	mOut, _ := json.Marshal(m)

	rRaw := `{"fallbackEnabled":true,"fallbackOnStatuses":["429","503"]}`
	var r RoutingConfig
	if err := json.Unmarshal([]byte(rRaw), &r); err != nil {
		t.Fatalf("unmarshal routing: %v", err)
	}
	rOut, _ := json.Marshal(r)

	var errs []string
	if !strings.Contains(string(mOut), `"hidden":true`) {
		errs = append(errs, "ModelConfig dropped hidden field: "+string(mOut))
	}
	if !strings.Contains(string(rOut), `"fallbackOnStatuses"`) {
		errs = append(errs, "RoutingConfig dropped fallbackOnStatuses field: "+string(rOut))
	}
	if len(errs) > 0 {
		t.Fatalf("upstream #36 confirmed: %s", strings.Join(errs, "; "))
	}
}

// TestUpstreamIssue_141_ValidateConfigDefaultInputsIncludesImage verifies upstream #141:
// New models with omitted Inputs should default to ["text", "image"] rather than ["text"].
// Trigger: ValidateConfig on a ModelConfig with empty Inputs.
// PASS = Inputs defaults to contain both "text" and "image".
// FAIL = Inputs defaults to ["text"] only (bug exists in lite).
func TestUpstreamIssue_141_ValidateConfigDefaultInputsIncludesImage(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{{
		ID:       "p1",
		Name:     "Provider 1",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  "https://api.example.com/v1",
		AuthType: "bearer",
		APIKey:   NewSecret("sk-test"),
		Models: []ModelConfig{{
			ID:      "vision-model",
			Alias:   "vision-model",
			Enabled: true,
			Inputs:  nil,
		}},
	}}
	if err := ValidateConfig(&cfg); err != nil {
		t.Fatalf("ValidateConfig: %v", err)
	}
	got := cfg.Providers[0].Models[0].Inputs
	if !slices.Contains(got, "text") || !slices.Contains(got, "image") {
		t.Fatalf("upstream #141 confirmed: omitted ModelConfig.Inputs defaulted to %v, want [text image]", got)
	}
}
