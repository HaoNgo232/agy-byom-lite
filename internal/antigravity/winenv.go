package antigravity

import (
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"agy-byom/internal/config"
)

// Windows has no login shell for Antigravity to read, so the Desktop App's
// language server, the IDE's agent hub (agy --hub) and the agy CLI only reach
// the gateway through the environment they inherit from Explorer. Writing the
// gateway variables to the user environment (HKCU\Environment) makes a normal
// launch from the Start menu, the taskbar or a new terminal use the gateway,
// with no extra shortcut. Native models keep working because the gateway
// passes requests it does not serve through to Google with the user's sign-in.
//
// Variables are only present while the gateway runs: ClaimWindowsUserEnv
// writes them once listening and ReleaseWindowsUserEnv removes them on clean
// shutdown. AGY_BYOM_NO_USER_ENV=1 opts out and removes owned values.

// winEnvOwnerVar records the gateway URL agy-byom-lite wrote, so a later port
// change or uninstall only touches values it set itself.
const winEnvOwnerVar = "AGY_BYOM_USER_ENV"

const (
	winEnvSSLVar      = "SSL_CERT_FILE"
	winEnvSSLOwnerVar = "AGY_BYOM_USER_SSL_CERT_FILE"
	winEnvLocalKey    = "agy-byom-local"
	winEnvRegDisplay  = `HKCU\Environment`
)

var (
	winEnvURLVars = []string{"CLOUD_CODE_URL", "GOOGLE_GEMINI_BASE_URL", "AICODE_ENDPOINT_URL"}
	winEnvKeyVars = []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}
)

// WinEnvResult describes the outcome of ClaimWindowsUserEnv.
type WinEnvResult struct {
	BaseURL    string   `json:"baseUrl"`
	BundlePath string   `json:"bundlePath,omitempty"`
	Active     bool     `json:"active"`
	OptedOut   bool     `json:"optedOut,omitempty"`
	Changed    bool     `json:"changed"`
	Kept       []string `json:"kept,omitempty"`
}

// winEnvChange sets Name to Value in the user environment; an empty Value
// deletes the variable.
type winEnvChange struct {
	Name  string
	Value string
}

func winEnvNames() []string {
	names := make([]string, 0, len(winEnvURLVars)+len(winEnvKeyVars)+3)
	names = append(names, winEnvURLVars...)
	names = append(names, winEnvKeyVars...)
	names = append(names, winEnvOwnerVar, winEnvSSLVar, winEnvSSLOwnerVar)
	return names
}

// planWinEnvInstall returns the changes that point the user environment at
// base, and the variables left alone because the user set them to something
// else (in the user or the machine environment).
func planWinEnvInstall(user, machine map[string]string, base string) (changes []winEnvChange, kept []string) {
	return planWinEnvInstallWithBundle(user, machine, base, "")
}

// planWinEnvInstallWithBundle returns the changes that point the user
// environment at base and, when bundlePath is non-empty, SSL_CERT_FILE at the
// combined CA bundle (unless the user or machine already sets SSL_CERT_FILE).
func planWinEnvInstallWithBundle(user, machine map[string]string, base, bundlePath string) (changes []winEnvChange, kept []string) {
	owned := user[winEnvOwnerVar]
	ours := false
	for _, n := range winEnvURLVars {
		cur := user[n]
		switch {
		case cur == base:
			ours = true
		case cur == "" && machine[n] == "", cur != "" && cur == owned:
			changes = append(changes, winEnvChange{n, base})
			ours = true
		default:
			kept = append(kept, n)
		}
	}
	// The language server needs some API key to talk to the gateway. A key the
	// user set wins: the gateway passes real keys through to Google.
	hasKey := false
	for _, n := range winEnvKeyVars {
		if user[n] != "" || machine[n] != "" {
			hasKey = true
		}
	}
	if !hasKey {
		changes = append(changes, winEnvChange{"GEMINI_API_KEY", winEnvLocalKey})
	}
	if ours && owned != base {
		changes = append(changes, winEnvChange{winEnvOwnerVar, base})
	}
	if bundlePath != "" {
		cur := user[winEnvSSLVar]
		ownedSSL := user[winEnvSSLOwnerVar]
		switch {
		case cur == bundlePath:
			if ownedSSL != bundlePath {
				changes = append(changes, winEnvChange{winEnvSSLOwnerVar, bundlePath})
			}
		case cur == "" && machine[winEnvSSLVar] == "", cur != "" && ownedSSL != "" && cur == ownedSSL:
			changes = append(changes, winEnvChange{winEnvSSLVar, bundlePath})
			if ownedSSL != bundlePath {
				changes = append(changes, winEnvChange{winEnvSSLOwnerVar, bundlePath})
			}
		default:
			kept = append(kept, winEnvSSLVar)
		}
	}
	return changes, kept
}

// planWinEnvRemove returns the changes that take out what agy-byom-lite wrote.
func planWinEnvRemove(user map[string]string, base string) []winEnvChange {
	owned := user[winEnvOwnerVar]
	var changes []winEnvChange
	for _, n := range winEnvURLVars {
		if cur := user[n]; cur != "" && (cur == base || cur == owned) {
			changes = append(changes, winEnvChange{Name: n})
		}
	}
	if user["GEMINI_API_KEY"] == winEnvLocalKey {
		changes = append(changes, winEnvChange{Name: "GEMINI_API_KEY"})
	}
	if owned != "" {
		changes = append(changes, winEnvChange{Name: winEnvOwnerVar})
	}
	ownedSSL := user[winEnvSSLOwnerVar]
	if cur := user[winEnvSSLVar]; cur != "" && ownedSSL != "" && cur == ownedSSL {
		changes = append(changes, winEnvChange{Name: winEnvSSLVar})
	}
	if ownedSSL != "" {
		changes = append(changes, winEnvChange{Name: winEnvSSLOwnerVar})
	}
	return changes
}

// readWinEnv reads names from the user (machine=false) or machine
// environment; writeWinEnv applies changes to the user environment. Both are
// replaced in tests.
var (
	readWinEnv               = readWinEnvRegistry
	writeWinEnv              = writeWinEnvRegistry
	ensureLocalCertsForEnv   = EnsureLocalCerts
	isWindowsUserEnvPlatform = func() bool { return runtime.GOOS == "windows" }
)

// A test binary never reaches the real HKCU\Environment: it reads an empty
// environment and its writes go nowhere. Tests that need state use fakeWinEnv.
func init() {
	if testing.Testing() {
		readWinEnv = func(bool, []string) (map[string]string, error) { return map[string]string{}, nil }
		writeWinEnv = func([]winEnvChange) error { return nil }
	}
}

func winEnvOptedOut() bool {
	return strings.TrimSpace(os.Getenv("AGY_BYOM_NO_USER_ENV")) == "1"
}

// syncWindowsUserEnvWithBundle points the user environment at base and
// bundlePath (install=true) or removes what agy-byom-lite wrote.
// base is the caller's gateway; "" is an explicit removal (uninstall).
func syncWindowsUserEnvWithBundle(base, bundlePath string, install bool) (kept []string, changed bool, err error) {
	if winEnvOptedOut() {
		install = false
	}
	user, err := readWinEnv(false, winEnvNames())
	if err != nil {
		return nil, false, fmt.Errorf("read user environment: %w", err)
	}
	if owned := user[winEnvOwnerVar]; base != "" && owned != "" && owned != base && gatewayAnswers(owned) {
		return nil, false, nil // another running gateway's variables
	}
	var changes []winEnvChange
	if install {
		machine, _ := readWinEnv(true, winEnvNames())
		changes, kept = planWinEnvInstallWithBundle(user, machine, base, bundlePath)
	} else {
		changes = planWinEnvRemove(user, base)
	}
	if len(changes) == 0 {
		return kept, false, nil
	}
	if err := writeWinEnv(changes); err != nil {
		return kept, false, fmt.Errorf("write user environment: %w", err)
	}
	return kept, true, nil
}

// windowsUserEnvActive reports whether HKCU\Environment currently has an
// owned CLOUD_CODE_URL pointing at agy-byom-lite.
func windowsUserEnvActive() bool {
	user, err := readWinEnv(false, []string{"CLOUD_CODE_URL", winEnvOwnerVar})
	return err == nil && user["CLOUD_CODE_URL"] != "" && user["CLOUD_CODE_URL"] == user[winEnvOwnerVar]
}

// gatewayAnswers reports whether the gateway at base answers /healthz.
var gatewayAnswers = func(base string) bool {
	c := &http.Client{Timeout: time.Second}
	resp, err := c.Get(base + "/healthz")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// IsWindowsUserEnvActive reports whether HKCU\Environment currently points at
// cfg's gateway URL and carries agy-byom-lite's ownership marker.
func IsWindowsUserEnvActive(cfg config.Config) bool {
	base := EndpointBase(cfg)
	user, err := readWinEnv(false, []string{"CLOUD_CODE_URL", winEnvOwnerVar})
	if err != nil {
		return false
	}
	return user["CLOUD_CODE_URL"] != "" &&
		user["CLOUD_CODE_URL"] == user[winEnvOwnerVar] &&
		user["CLOUD_CODE_URL"] == base
}

// ClaimWindowsUserEnv ensures local loopback TLS certs and the combined
// ca-bundle.pem exist, then points HKCU\Environment at cfg's gateway URL and
// broadcasts WM_SETTINGCHANGE. Honors AGY_BYOM_NO_USER_ENV=1 by removing any
// previously owned values instead.
func ClaimWindowsUserEnv(cfg config.Config) (WinEnvResult, error) {
	base := EndpointBase(cfg)
	res := WinEnvResult{BaseURL: base}
	if !isWindowsUserEnvPlatform() {
		return res, nil
	}
	if winEnvOptedOut() {
		res.OptedOut = true
		kept, changed, err := syncWindowsUserEnvWithBundle(base, "", false)
		res.Kept = kept
		res.Changed = changed
		res.Active = IsWindowsUserEnvActive(cfg)
		return res, err
	}

	var bundlePath string
	if cfgDir, err := config.DefaultConfigDir(); err == nil && cfgDir != "" {
		if certs, cerr := ensureLocalCertsForEnv(DefaultCertsDir(cfgDir)); cerr == nil {
			bundlePath = certs.BundlePath
		}
	}
	res.BundlePath = bundlePath

	kept, changed, err := syncWindowsUserEnvWithBundle(base, bundlePath, true)
	res.Kept = kept
	res.Changed = changed
	res.Active = err == nil && IsWindowsUserEnvActive(cfg)
	return res, err
}

// ReleaseWindowsUserEnv removes ONLY variables owned by agy-byom-lite from
// HKCU\Environment and broadcasts WM_SETTINGCHANGE.
func ReleaseWindowsUserEnv(cfg config.Config) error {
	if !isWindowsUserEnvPlatform() {
		return nil
	}
	base := EndpointBase(cfg)
	_, _, err := syncWindowsUserEnvWithBundle(base, "", false)
	return err
}
