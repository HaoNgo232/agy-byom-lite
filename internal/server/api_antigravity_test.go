package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agy-byom/internal/antigravity"
	"agy-byom/internal/config"
	"agy-byom/internal/telemetry"
)

func newMockAntigravityServer(t *testing.T) *Server {
	t.Helper()
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	srv := New(store, telemetry.NewStore(t.TempDir()))
	srv.winEnvActiveFn = func(config.Config) bool { return false }
	srv.antigravityStatusFn = func(time.Time, bool) antigravity.AntigravityRuntimeStatus {
		return antigravity.AntigravityRuntimeStatus{}
	}
	srv.antigravityRestartFn = func(config.Config) error { return nil }
	return srv
}

func doLoopbackAdminReq(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	var bodyReader *strings.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	} else {
		bodyReader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:24180"+path, bodyReader)
	req.Host = "127.0.0.1:24180"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandleAntigravityStatus(t *testing.T) {
	srv := newMockAntigravityServer(t)

	earliest := srv.startedAt.Add(-2 * time.Minute).UTC()
	var gotStartedAt time.Time
	var gotEnvActive bool
	srv.winEnvActiveFn = func(config.Config) bool { return true }
	srv.antigravityStatusFn = func(gwStarted time.Time, envActive bool) antigravity.AntigravityRuntimeStatus {
		gotStartedAt = gwStarted
		gotEnvActive = envActive
		return antigravity.AntigravityRuntimeStatus{
			Installed:     true,
			ExePath:       `C:\Fake\Antigravity.exe`,
			Running:       true,
			ProcessCount:  3,
			EarliestStart: &earliest,
			NeedsRestart:  true,
			EnvActive:     envActive,
		}
	}

	rec := doLoopbackAdminReq(srv.Handler(), http.MethodGet, "/api/v1/antigravity/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if !gotStartedAt.Equal(srv.startedAt) {
		t.Fatalf("gatewayStartedAt = %v, want %v", gotStartedAt, srv.startedAt)
	}
	if !gotEnvActive {
		t.Fatalf("envActive = false, want true")
	}

	var st antigravity.AntigravityRuntimeStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !st.Installed || !st.Running || !st.NeedsRestart || !st.EnvActive || st.ProcessCount != 3 {
		t.Fatalf("unexpected status payload: %+v", st)
	}

	// Method not allowed
	recMNA := doLoopbackAdminReq(srv.Handler(), http.MethodPost, "/api/v1/antigravity/status", "{}")
	if recMNA.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status code = %d, want 405", recMNA.Code)
	}
}

func TestHandleAntigravityRestart(t *testing.T) {
	srv := newMockAntigravityServer(t)

	var calls int32
	srv.antigravityRestartFn = func(config.Config) error {
		atomic.AddInt32(&calls, 1)
		return nil
	}

	rec := doLoopbackAdminReq(srv.Handler(), http.MethodPost, "/api/v1/antigravity/restart", "{}")
	if rec.Code != http.StatusOK {
		t.Fatalf("restart success status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("restart hook calls = %d, want 1", calls)
	}
	var okResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &okResp); err != nil || okResp["ok"] != true {
		t.Fatalf("unexpected ok response: %s (err=%v)", rec.Body.String(), err)
	}

	// Empty POST body without Content-Type should also work
	recEmpty := doLoopbackAdminReq(srv.Handler(), http.MethodPost, "/api/v1/antigravity/restart", "")
	if recEmpty.Code != http.StatusOK {
		t.Fatalf("empty POST restart status = %d, want 200 (body: %s)", recEmpty.Code, recEmpty.Body.String())
	}

	// Error case
	srv.antigravityRestartFn = func(config.Config) error {
		return errors.New("restart boom")
	}
	recErr := doLoopbackAdminReq(srv.Handler(), http.MethodPost, "/api/v1/antigravity/restart", "{}")
	if recErr.Code != http.StatusInternalServerError {
		t.Fatalf("restart error status = %d, want 500 (body: %s)", recErr.Code, recErr.Body.String())
	}
	var errResp map[string]string
	if err := json.Unmarshal(recErr.Body.Bytes(), &errResp); err != nil || errResp["error"] != "restart boom" {
		t.Fatalf("unexpected error response: %s (err=%v)", recErr.Body.String(), err)
	}

	// Method not allowed
	recMNA := doLoopbackAdminReq(srv.Handler(), http.MethodGet, "/api/v1/antigravity/restart", "")
	if recMNA.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET restart code = %d, want 405", recMNA.Code)
	}
}

func TestHandleShutdown(t *testing.T) {
	srv := newMockAntigravityServer(t)

	// Nil shutdown callback still returns 200
	recNil := doLoopbackAdminReq(srv.Handler(), http.MethodPost, "/api/v1/shutdown", "{}")
	if recNil.Code != http.StatusOK {
		t.Fatalf("shutdown (nil hook) status = %d, want 200 (body: %s)", recNil.Code, recNil.Body.String())
	}

	// Async callback runs after response is sent
	done := make(chan time.Time, 1)
	srv.SetShutdownFunc(func() {
		done <- time.Now()
	})
	start := time.Now()
	rec := doLoopbackAdminReq(srv.Handler(), http.MethodPost, "/api/v1/shutdown", "{}")
	if rec.Code != http.StatusOK {
		t.Fatalf("shutdown status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var okResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &okResp); err != nil || okResp["ok"] != true {
		t.Fatalf("unexpected shutdown response: %s (err=%v)", rec.Body.String(), err)
	}

	select {
	case fired := <-done:
		if elapsed := fired.Sub(start); elapsed < 30*time.Millisecond {
			t.Fatalf("onShutdown fired too early (%v); expected async ~50ms delay", elapsed)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("onShutdown was not invoked asynchronously")
	}

	// Method not allowed
	recMNA := doLoopbackAdminReq(srv.Handler(), http.MethodGet, "/api/v1/shutdown", "")
	if recMNA.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET shutdown code = %d, want 405", recMNA.Code)
	}
}
