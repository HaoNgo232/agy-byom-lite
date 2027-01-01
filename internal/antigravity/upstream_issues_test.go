package antigravity

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agy-byom/internal/config"
)

// TestUpstreamIssue_24_MCPReadOnlyToolsIncludesByomModels verifies upstream #24 (ADR 0001):
// The strictly read-only MCP server must expose byom_status, byom_stats, byom_routes, AND
// byom_models, while rejecting byom_delegate.
func TestUpstreamIssue_24_MCPReadOnlyToolsIncludesByomModels(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"health":"ok","models":[{"id":"m1"}],"summary":{},"routing":{},"guardrails":{}}`))
	}))
	defer ts.Close()

	if _, isErr := handleMCPTool(ts.Client(), ts.URL, "byom_delegate"); !isErr {
		t.Fatalf("upstream #24 confirmed: byom_delegate must NOT be exposed (ADR 0001)")
	}
	for _, name := range []string{"byom_status", "byom_stats", "byom_routes"} {
		if text, isErr := handleMCPTool(ts.Client(), ts.URL, name); isErr {
			t.Fatalf("expected %s to succeed, got error: %s", name, text)
		}
	}
	if text, isErr := handleMCPTool(ts.Client(), ts.URL, "byom_models"); isErr {
		t.Fatalf("upstream #24 confirmed: read-only MCP tool byom_models is missing: %s", text)
	}
}

// TestUpstreamIssue_97_WindowsLocalCATrustAndSSLCertFile verifies upstream #97:
// On Windows, EnsureLocalCerts must produce a CA bundle (BundlePath != "") using the OS root
// store (without requiring a pre-set SSL_CERT_FILE), AND planWinEnvInstallWithBundle must wire
// SSL_CERT_FILE + AGY_BYOM_USER_SSL_CERT_FILE so voice-rap gRPC trusts the local loopback CA.
func TestUpstreamIssue_97_WindowsLocalCATrustAndSSLCertFile(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-specific CA bundle / SSL_CERT_FILE test")
	}
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	t.Setenv("SSL_CERT_FILE", "")

	certs, err := EnsureLocalCerts(DefaultCertsDir(filepath.Join(appData, "agy-byom")))
	if err != nil {
		t.Fatalf("EnsureLocalCerts: %v", err)
	}
	if certs.BundlePath == "" {
		t.Fatalf("upstream #97 confirmed: EnsureLocalCerts returned empty BundlePath on Windows")
	}
	changes, kept := planWinEnvInstallWithBundle(map[string]string{}, map[string]string{}, testBase, certs.BundlePath)
	foundSSL, foundOwner := false, false
	for _, c := range changes {
		if c.Name == winEnvSSLVar && c.Value == certs.BundlePath {
			foundSSL = true
		}
		if c.Name == winEnvSSLOwnerVar && c.Value == certs.BundlePath {
			foundOwner = true
		}
	}
	if !foundSSL || !foundOwner || len(kept) != 0 {
		t.Fatalf("upstream #97 confirmed: planWinEnvInstallWithBundle missing SSL_CERT_FILE/owner: changes=%v kept=%v", changes, kept)
	}
}

// TestUpstreamIssue_101_WindowsStartupUsesSupervisor verifies upstream #101:
// The Windows auto-start Run command must invoke `serve --supervise` for crash recovery
// rather than bare `serve`.
func TestUpstreamIssue_101_WindowsStartupUsesSupervisor(t *testing.T) {
	cmd := formatAutoStartCommand(`C:\app\agy-byom-lite.exe`)
	if !strings.Contains(cmd, "serve --supervise") {
		t.Fatalf("upstream #101 confirmed: formatAutoStartCommand lacks serve --supervise: %q", cmd)
	}
}

// TestUpstreamIssue_137_PreExistingSSLCertFileMergedWithLocalCA verifies upstream #137:
// When a user already has SSL_CERT_FILE set (e.g., corporate CA bundle), EnsureLocalCerts
// must produce a combined bundle containing BOTH the corporate CA and agy-byom's local CA,
// and planWinEnvInstallWithBundle must preserve an explicit user HKCU SSL_CERT_FILE override
// while wiring the combined bundle when HKCU SSL_CERT_FILE is unset.
func TestUpstreamIssue_137_PreExistingSSLCertFileMergedWithLocalCA(t *testing.T) {
	appData := t.TempDir()
	corpCA := filepath.Join(appData, "corp-ca.pem")
	corpMarker := "# CORP-CA-MARKER"
	if err := os.WriteFile(corpCA, []byte(corpMarker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", corpCA)
	t.Setenv("APPDATA", appData)
	t.Setenv("HOME", appData)

	certs, err := EnsureLocalCerts(DefaultCertsDir(filepath.Join(appData, "agy-byom")))
	if err != nil {
		t.Fatalf("EnsureLocalCerts: %v", err)
	}
	if certs.BundlePath == "" {
		t.Fatalf("upstream #137 confirmed: EnsureLocalCerts returned empty BundlePath with pre-existing SSL_CERT_FILE")
	}
	bundle, err := os.ReadFile(certs.BundlePath)
	if err != nil {
		t.Fatalf("expected merged bundle at %s: %v", certs.BundlePath, err)
	}
	if !strings.Contains(string(bundle), corpMarker) || !strings.Contains(string(bundle), "BEGIN CERTIFICATE") {
		t.Fatalf("merged bundle missing either corporate CA or local CA certificate")
	}
	// When user HKCU does not override SSL_CERT_FILE, plan sets it to the merged bundle.
	changes, _ := planWinEnvInstallWithBundle(map[string]string{}, map[string]string{}, testBase, certs.BundlePath)
	var setsBundle bool
	for _, c := range changes {
		if c.Name == winEnvSSLVar && c.Value == certs.BundlePath {
			setsBundle = true
		}
	}
	if !setsBundle {
		t.Fatalf("expected planWinEnvInstallWithBundle to set %s=%s, got %v", winEnvSSLVar, certs.BundlePath, changes)
	}
}

// TestUpstreamIssue_149_CollidingModelIDsUseDistinctURLs verifies upstream #149:
// When two enabled providers expose the same model.id with distinct aliases,
// BuildCustomModelsList must emit distinct modelName URLs.
func TestUpstreamIssue_149_CollidingModelIDsUseDistinctURLs(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{
		{
			ID:       "pool-free",
			Enabled:  true,
			API:      "openai-compatible",
			BaseURL:  "https://free.example.com/v1",
			AuthType: "bearer",
			APIKey:   config.NewSecret("sk-1"),
			Models: []config.ModelConfig{
				{ID: "gemini-4-helium", Alias: "helium-free", Name: "Gemini 4 Helium (Pool Free)", Enabled: true},
			},
		},
		{
			ID:       "web",
			Enabled:  true,
			API:      "openai-compatible",
			BaseURL:  "https://web.example.com/v1",
			AuthType: "bearer",
			APIKey:   config.NewSecret("sk-2"),
			Models: []config.ModelConfig{
				{ID: "gemini-4-helium", Alias: "helium-web", Name: "Gemini 4 Helium (Web)", Enabled: true},
			},
		},
	}
	entries := BuildCustomModelsList(cfg)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].ModelName == entries[1].ModelName {
		t.Fatalf("upstream #149 confirmed: colliding modelName emitted for distinct providers/aliases: %q (labels: %q vs %q)",
			entries[0].ModelName, entries[0].Label, entries[1].Label)
	}
}
