package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"agy-byom/internal/config"
	"agy-byom/internal/protocol"
	"agy-byom/internal/router"
	"agy-byom/internal/telemetry"
)

// newFallbackTestServer builds a gateway over the given provider with an
// explicit fallback order and no upstream retries.
func newFallbackTestServer(t *testing.T, providers []config.ProviderConfig, fallbackOrder []string) *Server {
	t.Helper()
	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := store.Get()
	cfg.Providers = providers
	cfg.Routing.FallbackEnabled = true
	cfg.Routing.FallbackOrder = fallbackOrder
	cfg.Guardrails.MaxRetries = 0
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	return New(store, telemetry.NewStore(filepath.Join(dir, "data")))
}

func openAICompatProvider(id, model, baseURL string) config.ProviderConfig {
	return config.ProviderConfig{
		ID:       id,
		Name:     id,
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  baseURL,
		AuthType: "bearer",
		APIKey:   config.NewSecret("sk-" + id),
		Models: []config.ModelConfig{{
			ID:            model,
			Alias:         model,
			Name:          model,
			Enabled:       true,
			Inputs:        []string{"text"},
			SupportsTools: true,
			ContextWindow: 100000,
			MaxTokens:     4096,
		}},
	}
}

func openAICompatProviderModels(id, baseURL string, models ...string) config.ProviderConfig {
	p := openAICompatProvider(id, models[0], baseURL)
	p.Models = nil
	for _, m := range models {
		p.Models = append(p.Models, config.ModelConfig{
			ID:            m,
			Alias:         m,
			Name:          m,
			Enabled:       true,
			Inputs:        []string{"text"},
			SupportsTools: true,
			ContextWindow: 100000,
			MaxTokens:     4096,
		})
	}
	return p
}

func tripBreaker(t *testing.T, srv *Server, providerID string) {
	t.Helper()
	limit := srv.store.Get().Guardrails.BreakerFailureLimit
	for range limit {
		srv.guard.RecordFailure(providerID, "503 upstream")
	}
	if h := srv.guard.Snapshot([]string{providerID})[0]; h.State != router.BreakerOpen {
		t.Fatalf("expected breaker open for %s, got %s", providerID, h.State)
	}
}

func postGenerate(t *testing.T, srv *Server, model, action string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/"+model+":"+action,
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"ping"}]}]}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// Single-provider lite mode: when the primary model fails with 500, fallback
// advances to the next healthy model on the same provider.
func TestFallbackToSecondModelOnSameProvider(t *testing.T) {
	var callsPrimary, callsFallback atomic.Int64
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model == "m-primary" {
			callsPrimary.Add(1)
			http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
			return
		}
		callsFallback.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c1","choices":[{"index":0,"message":{"role":"assistant","content":"from-fallback"}}]}`)
	}))
	defer mock.Close()

	srv := newFallbackTestServer(t, []config.ProviderConfig{
		openAICompatProviderModels("p1", mock.URL, "m-primary", "m-fallback"),
	}, []string{"p1/m-fallback"})

	rec := postGenerate(t, srv, "m-primary", "generateContent")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected fallback success, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "from-fallback") || rec.Header().Get("X-BYOM-Model") != "m-fallback" {
		t.Fatalf("expected m-fallback to serve, got headers=%v body=%s", rec.Header(), rec.Body.String())
	}
	if callsPrimary.Load() != 1 || callsFallback.Load() != 1 {
		t.Fatalf("expected 1 call each, got primary=%d fallback=%d", callsPrimary.Load(), callsFallback.Load())
	}
}

// FallbackOnStatuses honors explicit 4xx status codes (e.g. 402/422) from routing config.
func TestFallbackOnStatusesHonorsConfiguredCodes(t *testing.T) {
	var callsPrimary, callsFallback atomic.Int64
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model == "m-primary" {
			callsPrimary.Add(1)
			http.Error(w, `{"error":"payment required"}`, http.StatusPaymentRequired)
			return
		}
		callsFallback.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c2","choices":[{"index":0,"message":{"role":"assistant","content":"fallback-after-402"}}]}`)
	}))
	defer mock.Close()

	srv := newFallbackTestServer(t, []config.ProviderConfig{
		openAICompatProviderModels("p1", mock.URL, "m-primary", "m-fallback"),
	}, []string{"p1/m-fallback"})
	cfg := srv.store.Get()
	cfg.Routing.FallbackOnStatuses = []string{"402"}
	if err := srv.store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	rec := postGenerate(t, srv, "m-primary", "generateContent")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "fallback-after-402") {
		t.Fatalf("expected fallback on configured 402, got %d: %s", rec.Code, rec.Body.String())
	}
	if callsPrimary.Load() != 1 || callsFallback.Load() != 1 {
		t.Fatalf("expected 1 call each, got primary=%d fallback=%d", callsPrimary.Load(), callsFallback.Load())
	}
}

// Router behaviour unchanged: the primary is still tried when its own breaker
// is open and no healthy fallback exists.
func TestPrimaryStillTriedWhenOwnBreakerOpen(t *testing.T) {
	var callsB atomic.Int64
	mockB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsB.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"b1","choices":[{"index":0,"message":{"role":"assistant","content":"from-b"}}]}`)
	}))
	defer mockB.Close()

	srv := newFallbackTestServer(t, []config.ProviderConfig{
		openAICompatProvider("b", "m-b", mockB.URL),
	}, nil)
	tripBreaker(t, srv, "b")

	rec := postGenerate(t, srv, "m-b", "generateContent")
	if rec.Code != http.StatusOK || callsB.Load() != 1 {
		t.Fatalf("primary must still be tried with its breaker open: code=%d calls=%d body=%s", rec.Code, callsB.Load(), rec.Body.String())
	}
}

const openAIOKSSE = "data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"openai-ok\"}}]}\n\n" +
	"data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: [DONE]\n\n"

// Deferred-commit regression: the shared writer serves the OpenAI-compatible
// path; success must keep headers + final STOP in both SSE and JSON-array mode.
func TestOpenAIStreamSuccessHeadersAndFinalChunk(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, openAIOKSSE)
	}))
	defer mock.Close()

	srv := newFallbackTestServer(t, []config.ProviderConfig{
		openAICompatProvider("oa", "m-oa", mock.URL),
	}, nil)

	t.Run("sse", func(t *testing.T) {
		rec := postGenerate(t, srv, "m-oa", "streamGenerateContent?alt=sse")
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("expected SSE 200, got %d headers=%v", rec.Code, rec.Header())
		}
		if rec.Header().Get("X-BYOM-Provider") != "oa" || rec.Header().Get("X-BYOM-Model") != "m-oa" {
			t.Fatalf("missing BYOM headers: %v", rec.Header())
		}
		if !strings.Contains(rec.Body.String(), "openai-ok") || !strings.Contains(rec.Body.String(), "STOP") {
			t.Fatalf("expected content and final STOP chunk, got %s", rec.Body.String())
		}
	})

	t.Run("json array", func(t *testing.T) {
		rec := postGenerate(t, srv, "m-oa", "streamGenerateContent")
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("expected JSON 200, got %d headers=%v", rec.Code, rec.Header())
		}
		body := strings.TrimSpace(rec.Body.String())
		if !strings.HasPrefix(body, "[") || !strings.HasSuffix(body, "]") {
			t.Fatalf("expected complete JSON array, got %s", body)
		}
		var chunks []protocol.GeminiResponse
		if err := json.Unmarshal([]byte(body), &chunks); err != nil {
			t.Fatalf("invalid JSON array: %v (%s)", err, body)
		}
		if len(chunks) == 0 || chunks[len(chunks)-1].Candidates[0].FinishReason != "STOP" {
			t.Fatalf("expected final STOP chunk, got %+v", chunks)
		}
	})
}

// An empty OpenAI SSE stream must stay uncommitted and return 502 instead of an empty 200 STOP.
func TestOpenAIEmptyStreamFallsBackAndFails(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		if body.Model == "m-bad" {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = io.WriteString(w, openAIOKSSE)
	}))
	defer mock.Close()

	srv := newFallbackTestServer(t, []config.ProviderConfig{
		openAICompatProviderModels("oa", mock.URL, "m-bad", "m-good"),
	}, []string{"oa/m-good"})

	rec := postGenerate(t, srv, "m-bad", "streamGenerateContent?alt=sse")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "openai-ok") || rec.Header().Get("X-BYOM-Model") != "m-good" {
		t.Fatalf("expected empty stream fallback to m-good, got code=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body.String())
	}
}
