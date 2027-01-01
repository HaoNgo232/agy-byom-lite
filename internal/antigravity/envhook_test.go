package antigravity

import (
	"testing"

	"agy-byom/internal/config"
)

func TestDesktopHookThinWinEnvWrapper(t *testing.T) {
	user := map[string]string{}
	fakeWinEnv(t, user)
	fakeCertsForWinEnv(t, `C:\temp\ca-bundle.pem`)
	t.Setenv("AGY_BYOM_CONFIG_DIR", t.TempDir())

	cfg := config.DefaultConfig()
	if st := GetDesktopHookStatus(); st.Installed {
		t.Fatalf("expected not installed initially, got %+v", st)
	}

	st, err := InstallDesktopHook(cfg)
	if err != nil {
		t.Fatalf("InstallDesktopHook: %v", err)
	}
	if !st.Installed || st.EnvFile != winEnvRegDisplay || st.RCFile != winEnvRegDisplay {
		t.Fatalf("unexpected status after install: %+v", st)
	}
	if user["CLOUD_CODE_URL"] != EndpointBase(cfg) {
		t.Fatalf("expected CLOUD_CODE_URL set, got %v", user)
	}

	st2, err := RemoveDesktopHook()
	if err != nil {
		t.Fatalf("RemoveDesktopHook: %v", err)
	}
	if st2.Installed || len(user) != 0 {
		t.Fatalf("expected removed cleanly: st=%+v user=%v", st2, user)
	}
}
