package antigravity

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"agy-byom/internal/config"
)

const antigravityExeName = "Antigravity.exe"

// AntigravityRuntimeStatus reports whether Antigravity Desktop is installed,
// running, and whether any running instance predates the gateway start time
// (meaning it should be restarted to pick up the BYOM environment).
type AntigravityRuntimeStatus struct {
	Installed     bool       `json:"installed"`
	ExePath       string     `json:"exePath,omitempty"`
	Running       bool       `json:"running"`
	ProcessCount  int        `json:"processCount"`
	EarliestStart *time.Time `json:"earliestStart,omitempty"`
	NeedsRestart  bool       `json:"needsRestart"`
	EnvActive     bool       `json:"envActive"`
}

func antigravityExeCandidates() []string {
	var cands []string
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		cands = append(cands,
			filepath.Join(local, "Programs", "Antigravity", antigravityExeName),
			filepath.Join(local, "Antigravity", antigravityExeName),
		)
	}
	if pf := strings.TrimSpace(os.Getenv("ProgramFiles")); pf != "" {
		cands = append(cands, filepath.Join(pf, "Antigravity", antigravityExeName))
	}
	return cands
}

// FindAntigravityExe searches standard Windows install locations for Antigravity.exe.
func FindAntigravityExe() string {
	for _, p := range antigravityExeCandidates() {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func computeAntigravityRuntimeStatus(exePath string, procCount int, startTimes []time.Time, gatewayStartedAt time.Time, envActive bool) AntigravityRuntimeStatus {
	st := AntigravityRuntimeStatus{
		Installed:    exePath != "",
		ExePath:      exePath,
		Running:      procCount > 0,
		ProcessCount: procCount,
		EnvActive:    envActive,
	}
	if len(startTimes) > 0 {
		earliest := startTimes[0].UTC()
		for _, t := range startTimes[1:] {
			u := t.UTC()
			if u.Before(earliest) {
				earliest = u
			}
		}
		st.EarliestStart = &earliest
		if st.Running && !gatewayStartedAt.IsZero() && earliest.Before(gatewayStartedAt) {
			st.NeedsRestart = true
		}
	}
	return st
}

// buildAntigravityLaunchEnv builds a process environment slice with fresh BYOM
// gateway variables, preserving any user-supplied API key or SSL_CERT_FILE.
func buildAntigravityLaunchEnv(baseEnv []string, cfg config.Config, bundlePath string) []string {
	base := EndpointBase(cfg)
	type kv struct {
		key string
		val string
	}
	entries := make([]kv, 0, len(baseEnv)+5)
	indexByUpper := make(map[string]int, len(baseEnv)+5)
	set := func(k, v string) {
		u := strings.ToUpper(k)
		if idx, ok := indexByUpper[u]; ok {
			entries[idx] = kv{key: entries[idx].key, val: v}
			return
		}
		indexByUpper[u] = len(entries)
		entries = append(entries, kv{key: k, val: v})
	}
	get := func(k string) string {
		if idx, ok := indexByUpper[strings.ToUpper(k)]; ok {
			return entries[idx].val
		}
		return ""
	}

	for _, raw := range baseEnv {
		k, v, ok := strings.Cut(raw, "=")
		if !ok {
			continue
		}
		set(k, v)
	}
	for _, k := range winEnvURLVars {
		set(k, base)
	}
	if get("GEMINI_API_KEY") == "" && get("GOOGLE_API_KEY") == "" {
		set("GEMINI_API_KEY", winEnvLocalKey)
	}
	if bundlePath != "" && get(winEnvSSLVar) == "" {
		set(winEnvSSLVar, bundlePath)
	}

	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.key + "=" + e.val
	}
	return out
}
