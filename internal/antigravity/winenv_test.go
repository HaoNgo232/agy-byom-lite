package antigravity

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agy-byom/internal/config"
)

const testBase = "http://127.0.0.1:24180"

func fakeWinEnv(t *testing.T, user map[string]string) *int {
	t.Helper()
	writes := 0
	oldR, oldW, oldPlat := readWinEnv, writeWinEnv, isWindowsUserEnvPlatform
	t.Cleanup(func() {
		readWinEnv, writeWinEnv, isWindowsUserEnvPlatform = oldR, oldW, oldPlat
	})
	isWindowsUserEnvPlatform = func() bool { return true }
	readWinEnv = func(machine bool, names []string) (map[string]string, error) {
		out := map[string]string{}
		if !machine {
			for _, n := range names {
				if v, ok := user[n]; ok {
					out[n] = v
				}
			}
		}
		return out, nil
	}
	writeWinEnv = func(changes []winEnvChange) error {
		writes++
		for _, c := range changes {
			if c.Value == "" {
				delete(user, c.Name)
			} else {
				user[c.Name] = c.Value
			}
		}
		return nil
	}
	return &writes
}

func fakeCertsForWinEnv(t *testing.T, bundlePath string) {
	t.Helper()
	old := ensureLocalCertsForEnv
	t.Cleanup(func() { ensureLocalCertsForEnv = old })
	ensureLocalCertsForEnv = func(dir string) (LocalCertPaths, error) {
		return LocalCertPaths{Dir: dir, BundlePath: bundlePath}, nil
	}
}

func TestPlanWinEnvInstall(t *testing.T) {
	t.Run("fresh machine gets every variable and owner mark", func(t *testing.T) {
		changes, kept := planWinEnvInstall(map[string]string{}, map[string]string{}, testBase)
		want := []winEnvChange{
			{"CLOUD_CODE_URL", testBase}, {"GOOGLE_GEMINI_BASE_URL", testBase}, {"AICODE_ENDPOINT_URL", testBase},
			{"GEMINI_API_KEY", winEnvLocalKey}, {winEnvOwnerVar, testBase},
		}
		if !reflect.DeepEqual(changes, want) || kept != nil {
			t.Fatalf("changes=%v kept=%v", changes, kept)
		}
	})
	t.Run("already in place writes nothing", func(t *testing.T) {
		user := map[string]string{
			"CLOUD_CODE_URL": testBase, "GOOGLE_GEMINI_BASE_URL": testBase, "AICODE_ENDPOINT_URL": testBase,
			"GEMINI_API_KEY": winEnvLocalKey, winEnvOwnerVar: testBase,
		}
		if changes, kept := planWinEnvInstall(user, nil, testBase); len(changes) != 0 || kept != nil {
			t.Fatalf("changes=%v kept=%v", changes, kept)
		}
	})
	t.Run("port change moves only what agy-byom-lite wrote", func(t *testing.T) {
		old := "http://127.0.0.1:24999"
		user := map[string]string{
			"CLOUD_CODE_URL": old, "GOOGLE_GEMINI_BASE_URL": "http://127.0.0.1:24181", "AICODE_ENDPOINT_URL": old,
			"GEMINI_API_KEY": winEnvLocalKey, winEnvOwnerVar: old,
		}
		changes, kept := planWinEnvInstall(user, nil, testBase)
		want := []winEnvChange{{"CLOUD_CODE_URL", testBase}, {"AICODE_ENDPOINT_URL", testBase}, {winEnvOwnerVar, testBase}}
		if !reflect.DeepEqual(changes, want) || !reflect.DeepEqual(kept, []string{"GOOGLE_GEMINI_BASE_URL"}) {
			t.Fatalf("changes=%v kept=%v", changes, kept)
		}
	})
	t.Run("user and machine values and keys are preserved", func(t *testing.T) {
		user := map[string]string{"CLOUD_CODE_URL": "http://127.0.0.1:24181", "GOOGLE_API_KEY": "real"}
		machine := map[string]string{"AICODE_ENDPOINT_URL": "http://proxy"}
		changes, kept := planWinEnvInstall(user, machine, testBase)
		want := []winEnvChange{{"GOOGLE_GEMINI_BASE_URL", testBase}, {winEnvOwnerVar, testBase}}
		if !reflect.DeepEqual(changes, want) || !reflect.DeepEqual(kept, []string{"CLOUD_CODE_URL", "AICODE_ENDPOINT_URL"}) {
			t.Fatalf("changes=%v kept=%v", changes, kept)
		}
	})
}

func TestPlanWinEnvInstallWithBundle(t *testing.T) {
	const bundle = `C:\Users\me\AppData\Roaming\agy-byom\certs\ca-bundle.pem`
	t.Run("sets SSL_CERT_FILE and owner mark when unset", func(t *testing.T) {
		changes, kept := planWinEnvInstallWithBundle(map[string]string{}, map[string]string{}, testBase, bundle)
		want := []winEnvChange{
			{"CLOUD_CODE_URL", testBase}, {"GOOGLE_GEMINI_BASE_URL", testBase}, {"AICODE_ENDPOINT_URL", testBase},
			{"GEMINI_API_KEY", winEnvLocalKey}, {winEnvOwnerVar, testBase},
			{winEnvSSLVar, bundle}, {winEnvSSLOwnerVar, bundle},
		}
		if !reflect.DeepEqual(changes, want) || kept != nil {
			t.Fatalf("changes=%v kept=%v", changes, kept)
		}
	})
	t.Run("preserves user override", func(t *testing.T) {
		user := map[string]string{winEnvSSLVar: `C:\corp\ca.pem`}
		changes, kept := planWinEnvInstallWithBundle(user, map[string]string{}, testBase, bundle)
		for _, c := range changes {
			if c.Name == winEnvSSLVar || c.Name == winEnvSSLOwnerVar {
				t.Fatalf("must not overwrite user SSL_CERT_FILE: %v", changes)
			}
		}
		if !reflect.DeepEqual(kept, []string{winEnvSSLVar}) {
			t.Fatalf("kept=%v, want [%s]", kept, winEnvSSLVar)
		}
	})
	t.Run("preserves machine override", func(t *testing.T) {
		machine := map[string]string{winEnvSSLVar: `C:\corp\machine-ca.pem`}
		_, kept := planWinEnvInstallWithBundle(map[string]string{}, machine, testBase, bundle)
		if !reflect.DeepEqual(kept, []string{winEnvSSLVar}) {
			t.Fatalf("kept=%v, want [%s]", kept, winEnvSSLVar)
		}
	})
}

func TestPlanWinEnvRemoveTakesOnlyOwnValues(t *testing.T) {
	const bundle = `C:\Users\me\AppData\Roaming\agy-byom\certs\ca-bundle.pem`
	user := map[string]string{
		"CLOUD_CODE_URL": testBase, "GOOGLE_GEMINI_BASE_URL": "http://127.0.0.1:24181", "AICODE_ENDPOINT_URL": testBase,
		"GEMINI_API_KEY": winEnvLocalKey, "GOOGLE_API_KEY": "real", winEnvOwnerVar: testBase,
		winEnvSSLVar: bundle, winEnvSSLOwnerVar: bundle,
	}
	got := planWinEnvRemove(user, "")
	want := []winEnvChange{
		{Name: "CLOUD_CODE_URL"}, {Name: "AICODE_ENDPOINT_URL"}, {Name: "GEMINI_API_KEY"},
		{Name: winEnvOwnerVar}, {Name: winEnvSSLVar}, {Name: winEnvSSLOwnerVar},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	userChangedSSL := map[string]string{winEnvSSLVar: `C:\corp\ca.pem`, winEnvSSLOwnerVar: bundle}
	got2 := planWinEnvRemove(userChangedSSL, "")
	if !reflect.DeepEqual(got2, []winEnvChange{{Name: winEnvSSLOwnerVar}}) {
		t.Fatalf("user-changed SSL_CERT_FILE must be kept: got %v", got2)
	}

	if got3 := planWinEnvRemove(map[string]string{"CLOUD_CODE_URL": "http://mine"}, ""); len(got3) != 0 {
		t.Fatalf("nothing owned to remove, got %v", got3)
	}
}

func TestClaimReleaseAndActiveWindowsUserEnv(t *testing.T) {
	const bundle = `C:\temp\certs\ca-bundle.pem`
	user := map[string]string{"PATH": `C:\Windows\System32`}
	writes := fakeWinEnv(t, user)
	fakeCertsForWinEnv(t, bundle)
	t.Setenv("AGY_BYOM_CONFIG_DIR", t.TempDir())

	cfg := config.DefaultConfig()
	res, err := ClaimWindowsUserEnv(cfg)
	if err != nil {
		t.Fatalf("ClaimWindowsUserEnv: %v", err)
	}
	if !res.Active || !res.Changed || res.OptedOut || res.BundlePath != bundle || res.BaseURL != EndpointBase(cfg) {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !IsWindowsUserEnvActive(cfg) {
		t.Fatal("expected IsWindowsUserEnvActive true")
	}
	if user[winEnvSSLVar] != bundle || user[winEnvSSLOwnerVar] != bundle || user["GEMINI_API_KEY"] != winEnvLocalKey {
		t.Fatalf("unexpected user env: %v", user)
	}

	// Idempotent second claim writes nothing.
	res2, err := ClaimWindowsUserEnv(cfg)
	if err != nil || !res2.Active || res2.Changed || *writes != 1 {
		t.Fatalf("second claim must be no-op: res=%+v writes=%d err=%v", res2, *writes, err)
	}

	// Release removes only owned vars and preserves PATH.
	if err := ReleaseWindowsUserEnv(cfg); err != nil {
		t.Fatalf("ReleaseWindowsUserEnv: %v", err)
	}
	if IsWindowsUserEnvActive(cfg) {
		t.Fatal("expected IsWindowsUserEnvActive false after release")
	}
	if !reflect.DeepEqual(user, map[string]string{"PATH": `C:\Windows\System32`}) {
		t.Fatalf("unexpected user env after release: %v", user)
	}
	for n := range user {
		if strings.HasPrefix(n, "AGY_BYOM") {
			t.Fatalf("owner marker left behind: %v", user)
		}
	}
}

func TestClaimWindowsUserEnvEnsuresLocalCerts(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("AGY_BYOM_CONFIG_DIR", cfgDir)
	corpCA := filepath.Join(cfgDir, "corp.pem")
	if err := os.WriteFile(corpCA, []byte("# CORP-MARKER\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", corpCA)

	user := map[string]string{}
	fakeWinEnv(t, user)

	cfg := config.DefaultConfig()
	res, err := ClaimWindowsUserEnv(cfg)
	if err != nil {
		t.Fatalf("ClaimWindowsUserEnv: %v", err)
	}
	if res.BundlePath == "" {
		t.Fatal("expected ClaimWindowsUserEnv to produce combined ca-bundle.pem")
	}
	raw, err := os.ReadFile(res.BundlePath)
	if err != nil {
		t.Fatalf("read bundle %s: %v", res.BundlePath, err)
	}
	if !strings.Contains(string(raw), "# CORP-MARKER") || !strings.Contains(string(raw), "BEGIN CERTIFICATE") {
		t.Fatalf("bundle missing corporate or local CA")
	}
	if user[winEnvSSLVar] != res.BundlePath {
		t.Fatalf("SSL_CERT_FILE = %q, want %q", user[winEnvSSLVar], res.BundlePath)
	}
}

func TestClaimWindowsUserEnvOptOut(t *testing.T) {
	user := map[string]string{}
	fakeWinEnv(t, user)
	fakeCertsForWinEnv(t, `C:\temp\ca-bundle.pem`)
	t.Setenv("AGY_BYOM_CONFIG_DIR", t.TempDir())

	cfg := config.DefaultConfig()
	if _, err := ClaimWindowsUserEnv(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGY_BYOM_NO_USER_ENV", "1")
	res, err := ClaimWindowsUserEnv(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !res.OptedOut || res.Active || !res.Changed || len(user) != 0 {
		t.Fatalf("opt-out should remove owned vars: res=%+v user=%v", res, user)
	}
}

func TestSyncWindowsUserEnvReturnsWriteError(t *testing.T) {
	user := map[string]string{"CLOUD_CODE_URL": testBase, winEnvOwnerVar: testBase}
	fakeWinEnv(t, user)
	writeWinEnv = func([]winEnvChange) error { return errors.New("access denied") }

	if _, _, err := syncWindowsUserEnvWithBundle("", "", false); err == nil {
		t.Fatal("expected write error to propagate")
	}
}

func TestTestBinaryNeverTouchesRealUserEnv(t *testing.T) {
	got, err := readWinEnv(false, []string{"Path", "PATH", "TEMP", "CLOUD_CODE_URL"})
	if err != nil || len(got) != 0 {
		t.Fatalf("test binary must read empty user env, got %v %v", got, err)
	}
	if err := writeWinEnv([]winEnvChange{{Name: "CLOUD_CODE_URL"}}); err != nil {
		t.Fatalf("test binary writes must go nowhere: %v", err)
	}
}

func TestSecondGatewayLeavesRunningGatewaysUserEnv(t *testing.T) {
	const otherBase = "http://127.0.0.1:24999"
	for _, optOut := range []string{"", "1"} {
		t.Run("optOut="+optOut, func(t *testing.T) {
			user := map[string]string{}
			writes := fakeWinEnv(t, user)
			running := map[string]bool{testBase: true}
			old := gatewayAnswers
			t.Cleanup(func() { gatewayAnswers = old })
			gatewayAnswers = func(base string) bool { return running[base] }

			if _, _, err := syncWindowsUserEnvWithBundle(testBase, "", true); err != nil {
				t.Fatal(err)
			}
			want := maps.Clone(user)

			t.Setenv("AGY_BYOM_NO_USER_ENV", optOut)
			other := config.DefaultConfig()
			other.Server.Port = 24999
			if _, err := ClaimWindowsUserEnv(other); err != nil || !reflect.DeepEqual(user, want) {
				t.Fatalf("second gateway modified active env: %v %v", user, err)
			}
			if err := ReleaseWindowsUserEnv(other); err != nil || !reflect.DeepEqual(user, want) || *writes != 1 {
				t.Fatalf("releasing second gateway modified active env: writes=%d %v %v", *writes, user, err)
			}

			// Once the first gateway stops responding, the second can take over or clean up.
			running[testBase] = false
			if _, _, err := syncWindowsUserEnvWithBundle(otherBase, "", true); err != nil {
				t.Fatal(err)
			}
			if optOut == "" && user["CLOUD_CODE_URL"] != otherBase || optOut == "1" && len(user) != 0 {
				t.Fatalf("stale values must be replaced/removed: %v", user)
			}
		})
	}
}
