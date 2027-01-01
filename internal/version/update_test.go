package version

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVersionDefaults(t *testing.T) {
	if Version == "" {
		t.Fatal("Version must not be empty")
	}
	if RepoOwner != "HaoNgo232" {
		t.Fatalf("RepoOwner = %q, want %q", RepoOwner, "HaoNgo232")
	}
	if RepoName != "agy-byom-lite" {
		t.Fatalf("RepoName = %q, want %q", RepoName, "agy-byom-lite")
	}
	if AssetName != "agy-byom-lite.exe" {
		t.Fatalf("AssetName = %q, want %q", AssetName, "agy-byom-lite.exe")
	}
	wantURL := "https://api.github.com/repos/HaoNgo232/agy-byom-lite/releases/latest"
	if releasesAPIURL != wantURL {
		t.Fatalf("releasesAPIURL = %q, want %q", releasesAPIURL, wantURL)
	}
}

func TestIsNewer(t *testing.T) {
	tests := []struct {
		latest  string
		current string
		want    bool
	}{
		{"1.5.1", "1.5.0", true},
		{"v1.6.0", "1.5.0", true},
		{"V2.0.0", "v1.9.9", true},
		{"2.0", "1.9.9", true},
		{"1.5.0", "1.5.0", false},
		{"v1.5.0", "1.5.0", false},
		{"1.5", "1.5.0", false},
		{"1.4.9", "1.5.0", false},
		{"1.5.0-rc.1", "1.5.0", false},
		{"1.5.0", "1.5.0-rc.1", true},
		{"1.5.0-rc.2", "1.5.0-rc.1", true},
		{"1.5.0-rc.1", "1.5.0-rc.2", false},
		{"1.5.0-beta.1", "1.5.0-alpha.2", true},
		{"1.5.0-alpha.10", "1.5.0-alpha.2", true},
		{"1.5.0-1", "1.5.0-alpha", false},
		{"1.5.0-alpha", "1.5.0-1", true},
		{"1.5.0-alpha", "1.5.0-alpha.1", false},
		{"1.5.0+build.2", "1.5.0+build.1", false},
		{"1.5.1+build.1", "1.5.0+build.99", true},
		{"", "1.5.0", false},
	}

	for _, tc := range tests {
		got := IsNewer(tc.latest, tc.current)
		if got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func withUpdateTestHooks(t *testing.T, version, apiURL string, client *http.Client) {
	t.Helper()
	origVer, origURL, origClient := Version, releasesAPIURL, httpClient
	Version = version
	releasesAPIURL = apiURL
	httpClient = client
	t.Cleanup(func() {
		Version = origVer
		releasesAPIURL = origURL
		httpClient = origClient
	})
}

func TestCheckLatest(t *testing.T) {
	t.Run("newer release with assets", func(t *testing.T) {
		var gotUA, gotAccept string
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotUA = r.Header.Get("User-Agent")
			gotAccept = r.Header.Get("Accept")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.6.0",
				"html_url": "https://github.com/HaoNgo232/agy-byom-lite/releases/tag/v1.6.0",
				"body":     "Bug fixes and faster startup.",
				"assets": []map[string]string{
					{"name": AssetName, "browser_download_url": "https://github.com/HaoNgo232/agy-byom-lite/releases/download/v1.6.0/agy-byom-lite.exe"},
					{"name": "SHA256SUMS.txt", "browser_download_url": "https://github.com/HaoNgo232/agy-byom-lite/releases/download/v1.6.0/SHA256SUMS.txt"},
				},
			})
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		info, err := CheckLatest(context.Background())
		if err != nil {
			t.Fatalf("CheckLatest() unexpected error: %v", err)
		}
		if gotUA != "agy-byom-lite/1.5.0" {
			t.Errorf("User-Agent = %q, want %q", gotUA, "agy-byom-lite/1.5.0")
		}
		if gotAccept != "application/vnd.github+json" {
			t.Errorf("Accept = %q, want %q", gotAccept, "application/vnd.github+json")
		}
		if !info.HasUpdate {
			t.Fatal("HasUpdate = false, want true")
		}
		if info.Current != "1.5.0" || info.Latest != "1.6.0" {
			t.Errorf("versions = (%q, %q), want (1.5.0, 1.6.0)", info.Current, info.Latest)
		}
		if info.Notes != "Bug fixes and faster startup." {
			t.Errorf("Notes = %q", info.Notes)
		}
		if info.DownloadURL == "" || info.ChecksumsURL == "" || info.ReleaseURL == "" {
			t.Errorf("expected all URLs to be populated: %+v", info)
		}
	})

	t.Run("equal version", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.5.0",
				"html_url": "https://github.com/HaoNgo232/agy-byom-lite/releases/tag/v1.5.0",
				"assets": []map[string]string{
					{"name": AssetName, "browser_download_url": "https://example.com/agy-byom-lite.exe"},
					{"name": "SHA256SUMS.txt", "browser_download_url": "https://example.com/SHA256SUMS.txt"},
				},
			})
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		info, err := CheckLatest(context.Background())
		if err != nil {
			t.Fatalf("CheckLatest() unexpected error: %v", err)
		}
		if info.HasUpdate {
			t.Fatalf("HasUpdate = true, want false for equal version")
		}
		if info.Latest != "1.5.0" {
			t.Errorf("Latest = %q, want %q", info.Latest, "1.5.0")
		}
	})

	t.Run("older version", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v1.4.9"})
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		info, err := CheckLatest(context.Background())
		if err != nil {
			t.Fatalf("CheckLatest() unexpected error: %v", err)
		}
		if info.HasUpdate {
			t.Fatalf("HasUpdate = true, want false for older version")
		}
	})

	t.Run("draft and prerelease ignored", func(t *testing.T) {
		for _, field := range []string{"draft", "prerelease"} {
			t.Run(field, func(t *testing.T) {
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					payload := map[string]any{
						"tag_name": "v2.0.0",
						field:      true,
					}
					_ = json.NewEncoder(w).Encode(payload)
				}))
				defer ts.Close()

				withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

				info, err := CheckLatest(context.Background())
				if err != nil {
					t.Fatalf("CheckLatest() unexpected error: %v", err)
				}
				if info.HasUpdate {
					t.Fatalf("HasUpdate = true, want false when %s=true", field)
				}
			})
		}
	})

	t.Run("missing exe asset on newer release", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.6.0",
				"assets": []map[string]string{
					{"name": "SHA256SUMS.txt", "browser_download_url": "https://example.com/SHA256SUMS.txt"},
				},
			})
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		info, err := CheckLatest(context.Background())
		if err == nil {
			t.Fatal("expected error for missing executable asset")
		}
		if !strings.Contains(err.Error(), AssetName) {
			t.Errorf("error %q should mention %s", err.Error(), AssetName)
		}
		if info.HasUpdate {
			t.Fatal("HasUpdate = true, want false")
		}
	})

	t.Run("missing checksums asset on newer release", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.6.0",
				"assets": []map[string]string{
					{"name": AssetName, "browser_download_url": "https://example.com/agy-byom-lite.exe"},
				},
			})
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		info, err := CheckLatest(context.Background())
		if err == nil {
			t.Fatal("expected error for missing SHA256SUMS.txt")
		}
		if !strings.Contains(err.Error(), "SHA256SUMS.txt") {
			t.Errorf("error %q should mention SHA256SUMS.txt", err.Error())
		}
		if info.HasUpdate {
			t.Fatal("HasUpdate = true, want false")
		}
	})

	t.Run("http error status", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "rate limited", http.StatusForbidden)
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		if _, err := CheckLatest(context.Background()); err == nil {
			t.Fatal("expected error on non-200 status")
		}
	})

	t.Run("empty tag_name", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "  "})
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		if _, err := CheckLatest(context.Background()); err == nil {
			t.Fatal("expected error for empty tag_name")
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("{not-json"))
		}))
		defer ts.Close()

		withUpdateTestHooks(t, "1.5.0", ts.URL, ts.Client())

		if _, err := CheckLatest(context.Background()); err == nil {
			t.Fatal("expected error for invalid JSON")
		}
	})
}
