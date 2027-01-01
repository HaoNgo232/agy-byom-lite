package version

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestParseChecksumForAsset(t *testing.T) {
	validSum := strings.Repeat("a1", 32)
	upperSum := strings.ToUpper(validSum)

	tests := []struct {
		name      string
		input     string
		asset     string
		want      string
		wantError bool
	}{
		{
			name:  "double space format",
			input: "# generated checksums\n\n" + validSum + "  agy-byom-lite.exe\n",
			asset: "agy-byom-lite.exe",
			want:  validSum,
		},
		{
			name:  "binary star format uppercase hex",
			input: upperSum + " *agy-byom-lite.exe\n",
			asset: "agy-byom-lite.exe",
			want:  validSum,
		},
		{
			name:  "dot slash prefix",
			input: validSum + "  ./agy-byom-lite.exe\n",
			asset: "agy-byom-lite.exe",
			want:  validSum,
		},
		{
			name:  "selects matching line among multiple assets",
			input: strings.Repeat("0", 64) + "  other.exe\n" + validSum + "  agy-byom-lite.exe\n",
			asset: "agy-byom-lite.exe",
			want:  validSum,
		},
		{
			name:      "missing asset",
			input:     validSum + "  other.exe\n",
			asset:     "agy-byom-lite.exe",
			wantError: true,
		},
		{
			name:      "empty asset name",
			input:     validSum + "  agy-byom-lite.exe\n",
			asset:     "",
			wantError: true,
		},
		{
			name:      "short digest length",
			input:     "abcd1234  agy-byom-lite.exe\n",
			asset:     "agy-byom-lite.exe",
			wantError: true,
		},
		{
			name:      "non-hex digest",
			input:     strings.Repeat("z", 64) + "  agy-byom-lite.exe\n",
			asset:     "agy-byom-lite.exe",
			wantError: true,
		},
		{
			name:      "conflicting duplicate entries",
			input:     validSum + "  agy-byom-lite.exe\n" + strings.Repeat("b", 64) + "  agy-byom-lite.exe\n",
			asset:     "agy-byom-lite.exe",
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseChecksumForAsset([]byte(tc.input), tc.asset)
			if tc.wantError {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestApplySelfUpdateSuccessAndCleanup(t *testing.T) {
	dir := t.TempDir()
	targetExe := filepath.Join(dir, AssetName)
	oldBytes := []byte("old-binary-v1.5.0")
	newBytes := []byte("new-binary-v1.6.0-verified")
	if err := os.WriteFile(targetExe, oldBytes, 0o755); err != nil {
		t.Fatalf("write target exe: %v", err)
	}

	sumsBody := strings.ToUpper(sha256Hex(newBytes)) + " *" + AssetName + "\n"

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsBody))
		case "/" + AssetName:
			_, _ = w.Write(newBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

	info := UpdateInfo{
		Current:      "1.5.0",
		Latest:       "1.6.0",
		HasUpdate:    true,
		DownloadURL:  ts.URL + "/" + AssetName,
		ChecksumsURL: ts.URL + "/SHA256SUMS.txt",
	}

	if err := ApplySelfUpdate(context.Background(), info, targetExe); err != nil {
		t.Fatalf("ApplySelfUpdate() failed: %v", err)
	}

	gotNew, err := os.ReadFile(targetExe)
	if err != nil {
		t.Fatalf("read updated exe: %v", err)
	}
	if !bytes.Equal(gotNew, newBytes) {
		t.Fatalf("updated exe content = %q, want %q", gotNew, newBytes)
	}

	oldPath := targetExe + ".old"
	gotOld, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatalf("expected backup %s to exist: %v", oldPath, err)
	}
	if !bytes.Equal(gotOld, oldBytes) {
		t.Fatalf("backup content = %q, want %q", gotOld, oldBytes)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 2 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("expected only target and .old in dir, got %v", names)
	}

	CleanupOldBinary(targetExe)
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed by CleanupOldBinary, err=%v", oldPath, err)
	}
}

func TestApplySelfUpdateChecksumMismatchLeavesOriginalUntouched(t *testing.T) {
	dir := t.TempDir()
	targetExe := filepath.Join(dir, AssetName)
	oldBytes := []byte("original-exe-untouched")
	badBytes := []byte("corrupted-download")
	if err := os.WriteFile(targetExe, oldBytes, 0o755); err != nil {
		t.Fatalf("write target exe: %v", err)
	}

	wrongSum := sha256Hex([]byte("expected-different-content")) + "  " + AssetName + "\n"

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(wrongSum))
		case "/" + AssetName:
			_, _ = w.Write(badBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

	info := UpdateInfo{
		Current:      "1.5.0",
		Latest:       "1.6.0",
		HasUpdate:    true,
		DownloadURL:  ts.URL + "/" + AssetName,
		ChecksumsURL: ts.URL + "/SHA256SUMS.txt",
	}

	err := ApplySelfUpdate(context.Background(), info, targetExe)
	if err == nil {
		t.Fatal("expected checksum mismatch error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "checksum mismatch") {
		t.Errorf("error %q should mention checksum mismatch", err.Error())
	}

	got, readErr := os.ReadFile(targetExe)
	if readErr != nil {
		t.Fatalf("read original exe: %v", readErr)
	}
	if !bytes.Equal(got, oldBytes) {
		t.Fatalf("original exe modified: got %q, want %q", got, oldBytes)
	}

	if _, statErr := os.Stat(targetExe + ".old"); !os.IsNotExist(statErr) {
		t.Fatalf("expected no .old backup on checksum mismatch")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != AssetName {
		t.Fatalf("expected leftover temp files to be cleaned up, got %v", entries)
	}
}

func TestApplySelfUpdateErrorsAndValidation(t *testing.T) {
	t.Run("download http failure", func(t *testing.T) {
		dir := t.TempDir()
		targetExe := filepath.Join(dir, AssetName)
		orig := []byte("keep-me")
		if err := os.WriteFile(targetExe, orig, 0o755); err != nil {
			t.Fatal(err)
		}
		sums := sha256Hex([]byte("new")) + "  " + AssetName + "\n"
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/SHA256SUMS.txt" {
				_, _ = w.Write([]byte(sums))
				return
			}
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		info := UpdateInfo{
			DownloadURL:  ts.URL + "/" + AssetName,
			ChecksumsURL: ts.URL + "/SHA256SUMS.txt",
		}
		if err := ApplySelfUpdate(context.Background(), info, targetExe); err == nil {
			t.Fatal("expected error on 500 download")
		}
		got, _ := os.ReadFile(targetExe)
		if !bytes.Equal(got, orig) {
			t.Fatalf("target modified: %q", got)
		}
	})

	t.Run("empty download rejected", func(t *testing.T) {
		dir := t.TempDir()
		targetExe := filepath.Join(dir, AssetName)
		orig := []byte("keep-me")
		if err := os.WriteFile(targetExe, orig, 0o755); err != nil {
			t.Fatal(err)
		}
		sums := sha256Hex(nil) + "  " + AssetName + "\n"
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/SHA256SUMS.txt" {
				_, _ = w.Write([]byte(sums))
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		info := UpdateInfo{
			DownloadURL:  ts.URL + "/" + AssetName,
			ChecksumsURL: ts.URL + "/SHA256SUMS.txt",
		}
		if err := ApplySelfUpdate(context.Background(), info, targetExe); err == nil {
			t.Fatal("expected error on empty download")
		}
		got, _ := os.ReadFile(targetExe)
		if !bytes.Equal(got, orig) {
			t.Fatalf("target modified: %q", got)
		}
	})

	t.Run("rejects insecure non-loopback http URL", func(t *testing.T) {
		dir := t.TempDir()
		targetExe := filepath.Join(dir, AssetName)
		info := UpdateInfo{
			DownloadURL:  "http://example.com/" + AssetName,
			ChecksumsURL: "https://example.com/SHA256SUMS.txt",
		}
		if err := ApplySelfUpdate(context.Background(), info, targetExe); err == nil {
			t.Fatal("expected error for insecure http URL")
		}
	})

	t.Run("swapBinary rolls back if moving new binary fails", func(t *testing.T) {
		dir := t.TempDir()
		targetExe := filepath.Join(dir, AssetName)
		orig := []byte("original-before-failed-swap")
		if err := os.WriteFile(targetExe, orig, 0o755); err != nil {
			t.Fatal(err)
		}

		missingTmp := filepath.Join(dir, "does-not-exist.tmp")
		if err := swapBinary(missingTmp, targetExe); err == nil {
			t.Fatal("expected swapBinary error when temp file is missing")
		}

		got, err := os.ReadFile(targetExe)
		if err != nil {
			t.Fatalf("target exe should have been rolled back: %v", err)
		}
		if !bytes.Equal(got, orig) {
			t.Fatalf("rolled back exe = %q, want %q", got, orig)
		}
		if _, err := os.Stat(targetExe + ".old"); !os.IsNotExist(err) {
			t.Fatalf("expected .old to be moved back to target on rollback")
		}
	})

	t.Run("first install when target does not exist", func(t *testing.T) {
		dir := t.TempDir()
		targetExe := filepath.Join(dir, AssetName)
		payload := []byte("brand-new-binary")
		sums := sha256Hex(payload) + "  " + AssetName + "\n"
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/SHA256SUMS.txt" {
				_, _ = w.Write([]byte(sums))
				return
			}
			_, _ = w.Write(payload)
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		info := UpdateInfo{
			DownloadURL:  ts.URL + "/" + AssetName,
			ChecksumsURL: ts.URL + "/SHA256SUMS.txt",
		}
		if err := ApplySelfUpdate(context.Background(), info, targetExe); err != nil {
			t.Fatalf("ApplySelfUpdate() failed: %v", err)
		}
		got, err := os.ReadFile(targetExe)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("got %q, want %q", got, payload)
		}
	})

	t.Run("CleanupOldBinary tolerates empty and missing path", func(t *testing.T) {
		CleanupOldBinary("")
		CleanupOldBinary(filepath.Join(t.TempDir(), "nonexistent.exe"))
	})
}

func TestCrossOriginRedirectStripsAuth(t *testing.T) {
	var authAtTarget string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authAtTarget = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/final", http.StatusFound)
	}))
	defer redirector.Close()

	withUpdateTestHooks(t, "1.5.0", redirector.URL, redirector.Client())
	client := getHTTPClient(updateCheckTimeout)
	req, err := http.NewRequest(http.MethodGet, redirector.URL+"/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret-token")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("redirect request failed: %v", err)
	}
	_ = res.Body.Close()
	if authAtTarget != "" {
		t.Fatalf("Authorization header leaked across origins: %q", authAtTarget)
	}
}
