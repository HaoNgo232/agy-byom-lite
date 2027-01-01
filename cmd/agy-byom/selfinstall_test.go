package main

import (
	"encoding/json"
	"testing"
)

func TestRewriteMCPCommand(t *testing.T) {
	t.Run("rewrites telemetry command and preserves other fields", func(t *testing.T) {
		input := []byte(`{
  "mcpServers": {
    "agy-byom-telemetry": {
      "command": "agy-byom",
      "args": ["mcp"],
      "env": {"FOO": "bar"}
    },
    "other-server": {
      "command": "node",
      "args": ["index.js"]
    }
  }
}`)
		wantExe := `C:\Users\Alice\AppData\Local\agy-byom\bin\agy-byom-lite.exe`
		out, err := rewriteMCPCommand(input, wantExe)
		if err != nil {
			t.Fatalf("rewriteMCPCommand error: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatalf("invalid output JSON: %v", err)
		}
		servers := doc["mcpServers"].(map[string]any)
		srv := servers["agy-byom-telemetry"].(map[string]any)
		if got := srv["command"].(string); got != wantExe {
			t.Fatalf("command = %q, want %q", got, wantExe)
		}
		args := srv["args"].([]any)
		if len(args) != 1 || args[0].(string) != "mcp" {
			t.Fatalf("args modified: %v", args)
		}
		env := srv["env"].(map[string]any)
		if env["FOO"].(string) != "bar" {
			t.Fatalf("env modified: %v", env)
		}
		other := servers["other-server"].(map[string]any)
		if other["command"].(string) != "node" {
			t.Fatalf("other-server modified: %v", other)
		}
	})

	t.Run("returns unchanged when telemetry server absent", func(t *testing.T) {
		input := []byte(`{"mcpServers":{"other":{"command":"echo"}}}`)
		out, err := rewriteMCPCommand(input, `C:\bin\agy-byom-lite.exe`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(out) != string(input) {
			t.Fatalf("expected unchanged output, got %s", string(out))
		}
	})

	t.Run("returns error on invalid JSON", func(t *testing.T) {
		if _, err := rewriteMCPCommand([]byte(`{bad`), `C:\bin\agy-byom-lite.exe`); err == nil {
			t.Fatal("expected error on invalid JSON")
		}
	})
}

func TestSupervisorShouldRestart(t *testing.T) {
	cases := []struct {
		name     string
		exitCode int
		ctxDone  bool
		want     bool
	}{
		{name: "clean exit stops", exitCode: 0, ctxDone: false, want: false},
		{name: "clean exit with ctx done stops", exitCode: 0, ctxDone: true, want: false},
		{name: "crash restarts", exitCode: 1, ctxDone: false, want: true},
		{name: "non-zero code restarts", exitCode: 2, ctxDone: false, want: true},
		{name: "crash with ctx done stops", exitCode: 1, ctxDone: true, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := supervisorShouldRestart(tc.exitCode, tc.ctxDone); got != tc.want {
				t.Fatalf("supervisorShouldRestart(%d, %v) = %v, want %v", tc.exitCode, tc.ctxDone, got, tc.want)
			}
		})
	}
}

func TestHasFlag(t *testing.T) {
	if !hasFlag([]string{"--gui"}, "--gui") {
		t.Fatal("expected --gui to match")
	}
	if !hasFlag([]string{"--gui=true"}, "--gui") {
		t.Fatal("expected --gui=true to match")
	}
	if hasFlag([]string{"--keep-settings"}, "--gui") {
		t.Fatal("did not expect --keep-settings to match --gui")
	}
}
