package antigravity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-byom/internal/config"
)

func TestComputeAntigravityRuntimeStatus(t *testing.T) {
	gwStart := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	before := gwStart.Add(-5 * time.Minute)
	after := gwStart.Add(5 * time.Minute)

	t.Run("not installed and not running", func(t *testing.T) {
		st := computeAntigravityRuntimeStatus("", 0, nil, gwStart, false)
		if st.Installed || st.Running || st.NeedsRestart || st.EarliestStart != nil || st.EnvActive {
			t.Fatalf("unexpected status: %+v", st)
		}
	})

	t.Run("running before gateway start needs restart", func(t *testing.T) {
		st := computeAntigravityRuntimeStatus(`C:\Antigravity.exe`, 3, []time.Time{after, before}, gwStart, true)
		if !st.Installed || !st.Running || st.ProcessCount != 3 || !st.NeedsRestart || !st.EnvActive {
			t.Fatalf("unexpected status: %+v", st)
		}
		if st.EarliestStart == nil || !st.EarliestStart.Equal(before) {
			t.Fatalf("earliestStart = %v, want %v", st.EarliestStart, before)
		}
	})

	t.Run("running after gateway start is fresh", func(t *testing.T) {
		st := computeAntigravityRuntimeStatus(`C:\Antigravity.exe`, 2, []time.Time{after, after.Add(time.Minute)}, gwStart, true)
		if st.NeedsRestart || !st.Running {
			t.Fatalf("expected fresh running status, got %+v", st)
		}
	})

	t.Run("zero gatewayStart never falsely flags NeedsRestart", func(t *testing.T) {
		st := computeAntigravityRuntimeStatus(`C:\Antigravity.exe`, 1, []time.Time{before}, time.Time{}, true)
		if st.NeedsRestart {
			t.Fatalf("expected NeedsRestart=false with zero gatewayStartedAt, got %+v", st)
		}
	})
}

func TestFindAntigravityExe(t *testing.T) {
	root := t.TempDir()
	local := filepath.Join(root, "Local")
	pf := filepath.Join(root, "PF")
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("ProgramFiles", pf)

	if got := FindAntigravityExe(); got != "" {
		t.Fatalf("expected empty when missing, got %q", got)
	}

	pfExe := filepath.Join(pf, "Antigravity", "Antigravity.exe")
	if err := os.MkdirAll(filepath.Dir(pfExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pfExe, []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindAntigravityExe(); got != pfExe {
		t.Fatalf("expected ProgramFiles exe %q, got %q", pfExe, got)
	}

	localExe := filepath.Join(local, "Programs", "Antigravity", "Antigravity.exe")
	if err := os.MkdirAll(filepath.Dir(localExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localExe, []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindAntigravityExe(); got != localExe {
		t.Fatalf("expected per-user exe %q to win, got %q", localExe, got)
	}
}

func TestBuildAntigravityLaunchEnv(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.Port = 24999
	base := EndpointBase(cfg)
	bundle := `C:\certs\ca-bundle.pem`

	env := buildAntigravityLaunchEnv([]string{
		"PATH=C:\\Windows",
		"cloud_code_url=http://old",
		"GOOGLE_API_KEY=real-user-key",
		"SSL_CERT_FILE=C:\\corp\\ca.pem",
	}, cfg, bundle)

	m := map[string]string{}
	for _, entry := range env {
		k, v, _ := strings.Cut(entry, "=")
		m[strings.ToUpper(k)] = v
	}
	if m["CLOUD_CODE_URL"] != base || m["GOOGLE_GEMINI_BASE_URL"] != base || m["AICODE_ENDPOINT_URL"] != base {
		t.Fatalf("URL vars not set to %s: %v", base, m)
	}
	if m["GOOGLE_API_KEY"] != "real-user-key" || m["GEMINI_API_KEY"] != "" {
		t.Fatalf("existing GOOGLE_API_KEY must be preserved without placeholder: %v", m)
	}
	if m["SSL_CERT_FILE"] != `C:\corp\ca.pem` {
		t.Fatalf("existing SSL_CERT_FILE must be preserved: %v", m)
	}

	env2 := buildAntigravityLaunchEnv([]string{"PATH=C:\\Windows"}, cfg, bundle)
	m2 := map[string]string{}
	for _, entry := range env2 {
		k, v, _ := strings.Cut(entry, "=")
		m2[strings.ToUpper(k)] = v
	}
	if m2["GEMINI_API_KEY"] != winEnvLocalKey || m2["SSL_CERT_FILE"] != bundle {
		t.Fatalf("expected local key and bundle injected when unset: %v", m2)
	}
}
