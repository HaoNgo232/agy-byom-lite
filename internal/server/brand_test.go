package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"agy-byom/internal/brand"
	"agy-byom/internal/config"
	"agy-byom/internal/telemetry"
)

func TestBrandAssetsServed(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	srv := New(store, telemetry.NewStore(t.TempDir()))

	for _, tc := range []struct {
		path        string
		contentType string
		body        []byte
	}{
		{path: "/favicon.ico", contentType: "image/x-icon", body: brand.IconICO},
		{path: "/brand-mark.svg", contentType: "image/svg+xml", body: brand.MarkSVG},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d, want 200", tc.path, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != tc.contentType {
			t.Fatalf("%s: Content-Type=%q, want %q", tc.path, got, tc.contentType)
		}
		if !bytes.Equal(rec.Body.Bytes(), tc.body) {
			t.Fatalf("%s: response body does not match embedded brand asset", tc.path)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/favicon.ico", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /favicon.ico: status=%d, want 405", rec.Code)
	}
}
