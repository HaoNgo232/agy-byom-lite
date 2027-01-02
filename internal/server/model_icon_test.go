package server

import (
	"encoding/base64"
	"encoding/xml"
	"regexp"
	"strings"
	"testing"

	"agy-byom/internal/config"
)

var iconMimeTokenRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]*$`)

func validateCatalogIconURI(t *testing.T, key, uri string) string {
	t.Helper()
	const prefix = "data:image/"
	if !strings.HasPrefix(uri, prefix) {
		t.Fatalf("%s = %q, want data:image/ URI", key, uri)
	}
	comma := strings.Index(uri, ",")
	if comma <= len(prefix) || comma == len(uri)-1 {
		t.Fatalf("%s = %q, malformed data URI", key, uri)
	}
	meta := strings.TrimPrefix(uri[:comma], prefix)
	if strings.ContainsAny(meta, " \t\r\n") {
		t.Fatalf("%s = %q, whitespace in data URI metadata", key, uri)
	}
	parts := strings.Split(meta, ";")
	if !iconMimeTokenRE.MatchString(parts[0]) {
		t.Fatalf("%s = %q, invalid MIME token %q", key, uri, parts[0])
	}
	isBase64 := false
	for _, p := range parts[1:] {
		if strings.EqualFold(p, "base64") {
			isBase64 = true
		}
	}
	payload := uri[comma+1:]
	if isBase64 && strings.ContainsAny(payload, " \t\r\n") {
		t.Fatalf("%s base64 payload contains whitespace", key)
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatalf("%s base64 decode: %v", key, err)
	}
	var doc struct {
		XMLName xml.Name
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%s decoded SVG is invalid XML: %v", key, err)
	}
	if doc.XMLName.Local != "svg" {
		t.Fatalf("%s decoded SVG root = %q, want svg", key, doc.XMLName.Local)
	}
	if !strings.Contains(string(raw), "<path") && !strings.Contains(string(raw), "<rect") &&
		!strings.Contains(string(raw), "<circle") && !strings.Contains(string(raw), "<polygon") &&
		!strings.Contains(string(raw), "<ellipse") {
		t.Fatalf("%s decoded SVG has no vector shape: %s", key, raw)
	}
	if !strings.Contains(string(raw), `width="24"`) || !strings.Contains(string(raw), `height="24"`) {
		t.Fatalf("%s decoded SVG has no intrinsic 24x24 size: %s", key, raw)
	}
	return string(raw)
}

func TestDetectModelBrand(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.ModelConfig
		want string
	}{
		{"deepseek", config.ModelConfig{ID: "opencode-go/deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash"}, "deepseek"},
		{"claude", config.ModelConfig{ID: "anthropic/claude-opus-5.5", Name: "Claude Opus 5.5"}, "claude"},
		{"gemini", config.ModelConfig{ID: "gemini-3.8-flash", Name: "Gemini 3.8 Flash"}, "gemini"},
		{"qwen", config.ModelConfig{ID: "qwen4-max", Name: "Qwen 4 Max"}, "qwen"},
		{"nemotron", config.ModelConfig{ID: "opencode-go/nemotron-3.5-super-vl-free", Name: "Nemotron 3.5 Super VL Free"}, "nvidia"},
		{"openai", config.ModelConfig{ID: "gpt-4o", Name: "GPT-4o"}, "openai"},
		{"o-series", config.ModelConfig{ID: "o3-mini", Name: "o3 mini"}, "openai"},
		{"xai", config.ModelConfig{ID: "x-ai/grok-4", Name: "Grok 4"}, "xai"},
		{"free-max-group", config.ModelConfig{ID: "group/free-max", Name: "Free max"}, "opencode"},
		{"hy4", config.ModelConfig{ID: "opencode-go/hy4-flash", Name: "Hy4.1 flash"}, "hunyuan"},
		{"hy3", config.ModelConfig{ID: "hy3", Name: "Hy3"}, "hunyuan"},
		{"hunyuan", config.ModelConfig{ID: "tencent/hunyuan-t1", Name: "Hunyuan T1"}, "hunyuan"},
		{"muse", config.ModelConfig{ID: "opencode-go/muse-ember-1.1", Name: "Muse Ember 1.1"}, "meta"},
		{"glm", config.ModelConfig{ID: "opencode-go/glm-5.4", Name: "GLM-5.4"}, "zhipu"},
		{"step", config.ModelConfig{ID: "opencode-go/step-5", Name: "Step 5"}, "stepfun"},
		{"longcat", config.ModelConfig{ID: "opencode-go/longcat-2.5", Name: "LongCat-2.5"}, "longcat"},
		{"mimo", config.ModelConfig{ID: "opencode-go/mimo-v2.5", Name: "MiMo V2.5"}, "xiaomi"},
		{"subq", config.ModelConfig{ID: "opencode-go/subq-savant-1.5", Name: "SubQ Savant 1.5"}, "subq"},
		{"stealth-opencode", config.ModelConfig{ID: "opencode-go/big-pickle", Name: "Big Pickle"}, "opencode"},
		{"stealth-opencode-free", config.ModelConfig{ID: "opencode-go/crux-alpha-free", Name: "Crux Alpha Free"}, "opencode"},
		{"cohere", config.ModelConfig{ID: "cohere/command-r-plus", Name: "Command R Plus"}, "cohere"},
		{"phi", config.ModelConfig{ID: "microsoft/phi-4", Name: "Phi 4"}, "microsoft"},
		{"nova", config.ModelConfig{ID: "amazon/nova-pro", Name: "Nova Pro"}, "amazon"},
		{"granite", config.ModelConfig{ID: "ibm/granite-3", Name: "Granite 3"}, "ibm"},
		{"provider-prefixed-meta", config.ModelConfig{ID: "nvidia/meta-llama-3.1-70b", Name: "Meta Llama 3.1"}, "meta"},
		{"provider-named-in-name", config.ModelConfig{ID: "nvidia/meta-llama-3", Name: "NVIDIA Meta Llama 3"}, "meta"},
		{"nemotron-over-llama", config.ModelConfig{ID: "nvidia/llama-3.1-nemotron-70b", Name: "NVIDIA Llama 3.1 Nemotron"}, "nvidia"},
		{"provider-only-nvidia", config.ModelConfig{ID: "nvidia", Name: "NVIDIA"}, "nvidia"},
		{"meta-llama", config.ModelConfig{ID: "meta-llama/Llama-3.3-70B", Name: "Llama 3.3"}, "meta"},
		{"nemotron-with-llama", config.ModelConfig{ID: "nvidia/llama-3.1-nemotron-70b", Name: "Llama 3.1 Nemotron"}, "nvidia"},
		{"not-gpt-token", config.ModelConfig{ID: "my-notgpt-helper", Name: "Helper"}, "generic"},
		{"not-gptx-token", config.ModelConfig{ID: "gptx-helper", Name: "Helper"}, "generic"},
		{"not-codex-substring", config.ModelConfig{ID: "mycodex-helper", Name: "Helper"}, "generic"},
		{"gpt-numbered", config.ModelConfig{ID: "openai/gpt4o-mini", Name: "GPT-4o mini"}, "openai"},
		{"o-series", config.ModelConfig{ID: "o3-mini", Name: "o3 mini"}, "openai"},
		{"codex-token", config.ModelConfig{ID: "openai/codex-mini", Name: "Codex Mini"}, "openai"},
	}
	for _, tc := range cases {
		if got := detectModelBrand(tc.cfg); got != tc.want {
			t.Errorf("%s: detectModelBrand = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCatalogIconDetails(t *testing.T) {
	entry := buildCatalogModelEntry("slot-1", config.ModelConfig{
		ID:   "opencode-go/deepseek-v4.1-flash",
		Name: "DeepSeek V4.1 Flash",
	}, config.Config{}, "DeepSeek V4.1 Flash", "medium", 2)

	icon, ok := entry["iconDetails"].(map[string]any)
	if !ok {
		t.Fatalf("iconDetails missing or wrong type: %#v", entry["iconDetails"])
	}
	validateCatalogIconURI(t, "uri", icon["uri"].(string))
	if _, ok := icon["darkUri"]; ok {
		t.Fatalf("DeepSeek light and dark fills match; darkUri should be omitted to avoid duplicate payload")
	}
}

func TestCatalogIconDetailsDarkVariantForBlackLogo(t *testing.T) {
	entry := buildCatalogModelEntry("slot-1", config.ModelConfig{
		ID:   "kimi-k2",
		Name: "Kimi K2",
	}, config.Config{}, "Kimi K2", "medium", 2)

	icon := entry["iconDetails"].(map[string]any)
	uri := icon["uri"].(string)
	darkURI := icon["darkUri"].(string)
	if uri == darkURI {
		t.Fatalf("expected Kimi light and dark icons to differ")
	}
	lightSVG := validateCatalogIconURI(t, "uri", uri)
	darkSVG := validateCatalogIconURI(t, "darkUri", darkURI)
	if !strings.Contains(darkSVG, "#FFFFFF") {
		t.Fatalf("expected Kimi dark icon to use white fill, got %s", darkSVG)
	}
	if lightSVG == darkSVG {
		t.Fatalf("expected different light/dark SVG fills")
	}
}

func TestOrchestratorGetsGenericIcon(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Antigravity.UnlockOrchestrator = true
	cfg.Providers = []config.ProviderConfig{{
		ID:      "openai-1",
		Name:    "OpenAI Provider",
		Enabled: true,
		API:     "openai-compatible",
		BaseURL: "http://127.0.0.1:3425/v1",
		Models: []config.ModelConfig{{
			ID:      "deepseek-v4-flash",
			Name:    "DeepSeek V4 Flash",
			Enabled: true,
		}},
	}}
	doc := map[string]any{
		"models":        map[string]any{},
		"groupedModels": map[string]any{},
	}
	InjectBYOMModelsIntoCatalog(doc, cfg)
	models := doc["models"].(map[string]any)
	orch, ok := models["gemini-pro-orchestrator"].(map[string]any)
	if !ok {
		t.Fatalf("orchestrator entry missing: %#v", models)
	}
	icon, ok := orch["iconDetails"].(map[string]any)
	if !ok {
		t.Fatalf("orchestrator iconDetails missing: %#v", orch)
	}
	got := icon["uri"].(string)
	want := brandIconDataURIs["generic"][0]
	if got != want {
		t.Fatalf("orchestrator should use the generic icon, got a different URI")
	}
}

func TestCatalogIconDetailsFallback(t *testing.T) {
	entry := buildCatalogModelEntry("slot-1", config.ModelConfig{
		ID:   "custom/unknown-model",
		Name: "Unknown Model",
	}, config.Config{}, "Unknown Model", "medium", 2)

	icon, ok := entry["iconDetails"].(map[string]any)
	if !ok {
		t.Fatalf("fallback iconDetails missing: %#v", entry["iconDetails"])
	}
	validateCatalogIconURI(t, "uri", icon["uri"].(string))
	validateCatalogIconURI(t, "darkUri", icon["darkUri"].(string))
}

func TestAllModelBrandIconsAreValid(t *testing.T) {
	for brand, icon := range modelBrandIcons {
		if icon.viewBox == "" || (strings.TrimSpace(icon.raw) == "" && (icon.path == "" || icon.light == "" || icon.dark == "")) {
			t.Errorf("%s: incomplete icon definition: %+v", brand, icon)
			continue
		}
		validateCatalogIconURI(t, brand+".uri", modelIconDataURI(icon, false))
		if dark := modelIconDataURI(icon, true); dark != modelIconDataURI(icon, false) {
			validateCatalogIconURI(t, brand+".darkUri", dark)
		}
	}
}

func TestOpenCodeGoCatalogModelsUseVendorMarks(t *testing.T) {
	cases := []struct {
		id   string
		name string
		want string
	}{
		{"group/free-max", "Free max", "opencode"},
		{"opencode-go/deepseek-v4.1-flash", "DeepSeek V4.1 Flash", "deepseek"},
		{"opencode-go/beam-contributor", "Beam Contributor", "opencode"},
		{"opencode-go/big-pickle", "Big Pickle", "opencode"},
		{"opencode-go/crux-alpha-free", "Crux Alpha Free", "opencode"},
		{"opencode-go/flint-v1.1-free", "Flint 1.1 Free", "opencode"},
		{"opencode-go/iceman-contributor-free", "Iceman Contributor Free", "opencode"},
		{"opencode-go/iceman-free", "Iceman Free", "opencode"},
		{"opencode-go/nemotron-3.5-super-vl-free", "Nemotron 3.5 Super VL Free", "nvidia"},
		{"opencode-go/nemotron-3.5-lightning-free", "Nemotron 3.5 Lightning Free", "nvidia"},
		{"opencode-go/hy4-flash-free", "Hy4.1 Flash Free", "hunyuan"},
		{"opencode-go/hy4-flash", "Hy4.1 Flash", "hunyuan"},
		{"opencode-go/muse-ember-1.1", "Muse Ember 1.1", "meta"},
		{"opencode-go/subq-savant-1.5", "SubQ Savant 1.5", "subq"},
		{"opencode-go/subq-savant-1.4", "SubQ Savant 1.4", "subq"},
	}
	for _, tc := range cases {
		entry := buildCatalogModelEntry("slot-1", config.ModelConfig{ID: tc.id, Name: tc.name}, config.Config{}, tc.name, "medium", 2)
		icon := entry["iconDetails"].(map[string]any)
		got := icon["uri"].(string)
		want := brandIconDataURIs[tc.want][0]
		if got != want {
			t.Errorf("%s: icon URI does not match %s brand mark", tc.id, tc.want)
		}
	}
}

func TestCategorizedModelsAllGetIconDetails(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID:      "openai-1",
		Name:    "OpenAI Provider",
		Enabled: true,
		API:     "openai-compatible",
		BaseURL: "http://127.0.0.1:3425/v1",
		Models: []config.ModelConfig{{
			ID:        "qwen4-max",
			Alias:     "qwen4-max",
			Name:      "Qwen 4 Max",
			Enabled:   true,
			Reasoning: true,
			Thinking: config.ThinkingConfig{
				Mode:         "enabled",
				Efforts:      []string{"low", "medium", "high"},
				DefaultLevel: "medium",
			},
		}},
	}}

	doc := map[string]any{
		"models": map[string]any{},
		"groupedModels": map[string]any{
			"gemini-4-neon": map[string]any{"displayName": "Gemini 4 Neon"},
		},
	}
	InjectBYOMModelsIntoCatalog(doc, cfg)

	models := doc["models"].(map[string]any)
	if len(models) != 3 {
		t.Fatalf("expected 3 effort variants, got %d: %#v", len(models), models)
	}
	for key, raw := range models {
		entry, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("%s: entry has wrong type %#v", key, raw)
		}
		icon, ok := entry["iconDetails"].(map[string]any)
		if !ok {
			t.Fatalf("%s: missing iconDetails", key)
		}
		validateCatalogIconURI(t, key+".uri", icon["uri"].(string))
		validateCatalogIconURI(t, key+".darkUri", icon["darkUri"].(string))
	}
}
