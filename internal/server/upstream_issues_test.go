package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agy-byom/internal/config"
	"agy-byom/internal/telemetry"
)

// TestUpstreamIssue_4_CloudCodeDailyNotPinnedToProd verifies upstream #4:
// A transient 404/fallback from daily-cloudcode-pa to cloudcode-pa must NOT permanently
// pin subsequent requests to prod (which serves stale legacy models).
// Trigger: daily returns 404 on req 1 (falls back to prod 200), then 200 on req 2.
// PASS = req 2 hits daily again (dailyCalls == 2).
// FAIL = req 2 stays pinned to prod (bug exists in lite).
func TestUpstreamIssue_4_CloudCodeDailyNotPinnedToProd(t *testing.T) {
	var dailyCalls atomic.Int32
	daily := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if dailyCalls.Add(1) == 1 {
			http.Error(w, "temporary miss", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":{"gemini-4-neon":{"model":"MODEL_PLACEHOLDER_M1"}}}`))
	}))
	defer daily.Close()

	prod := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":{"gemini-3.8-flash":{"model":"MODEL_PLACEHOLDER_M2"}}}`))
	}))
	defer prod.Close()

	srv := newFallbackTestServer(t, nil, nil)
	srv.cloudCode.dailyURL = daily.URL
	srv.cloudCode.prodURL = prod.URL

	req1 := httptest.NewRequest(http.MethodPost, "/v1internal:fetchAvailableModels", strings.NewReader(`{}`))
	rec1 := httptest.NewRecorder()
	srv.handleCloudCode(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("req1 expected 200 from prod fallback, got %d", rec1.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/v1internal:fetchAvailableModels", strings.NewReader(`{}`))
	rec2 := httptest.NewRecorder()
	srv.handleCloudCode(rec2, req2)
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "gemini-4-neon") {
		t.Fatalf("upstream #4 confirmed: req2 stayed pinned to prod instead of daily (dailyCalls=%d, body=%s)", dailyCalls.Load(), rec2.Body.String())
	}
}

// TestUpstreamIssue_5_NativeGeminiNotRoutedToBYOM verifies upstream #5:
// Native Antigravity Gemini models sent with the local placeholder credential
// (x-goog-api-key: agy-byom-local) must be rejected (404) instead of routed into
// the user's default BYOM provider; real Google keys must pass through.
// Trigger: POST /v1beta/models/gemini-4-hydrogen:generateContent with agy-byom-local vs real key.
// PASS = local placeholder returns 404 (BYOM backend uncalled); real key passes through.
// FAIL = native model gets routed into BYOM backend (bug exists in lite).
func TestUpstreamIssue_5_NativeGeminiNotRoutedToBYOM(t *testing.T) {
	var byomCalls, googleCalls atomic.Int32
	byom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		byomCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","choices":[{"message":{"content":"wrong"},"finish_reason":"stop"}]}`))
	}))
	defer byom.Close()

	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		googleCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"native-ok"}]}}]}`))
	}))
	defer google.Close()

	srv := newFallbackTestServer(t, []config.ProviderConfig{openAICompatProvider("p1", "custom-model", byom.URL)}, nil)
	srv.geminiUpstreamURL = google.URL

	// 1. Local placeholder must be rejected with 404, never calling BYOM.
	reqLocal := httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-4-hydrogen:generateContent", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	reqLocal.Header.Set("x-goog-api-key", "agy-byom-local")
	recLocal := httptest.NewRecorder()
	srv.handleGeminiProxy(recLocal, reqLocal)
	if recLocal.Code != http.StatusNotFound || byomCalls.Load() != 0 {
		t.Fatalf("upstream #5 confirmed: native model with agy-byom-local returned %d (byomCalls=%d, body=%s)", recLocal.Code, byomCalls.Load(), recLocal.Body.String())
	}

	// 2. Real Google API key must pass through to Google upstream.
	reqReal := httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-4-hydrogen:generateContent", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	reqReal.Header.Set("x-goog-api-key", "AIzaRealGoogleKey")
	recReal := httptest.NewRecorder()
	srv.handleGeminiProxy(recReal, reqReal)
	if recReal.Code != http.StatusOK || googleCalls.Load() != 1 || byomCalls.Load() != 0 {
		t.Fatalf("upstream #5 confirmed: real Google key failed passthrough (code=%d, googleCalls=%d, byomCalls=%d)", recReal.Code, googleCalls.Load(), byomCalls.Load())
	}
}

// TestUpstreamIssue_7_AICodeGRPCRoutesToAICodeAndDualTLS verifies upstream #7:
// Voice gRPC paths under /google.gca.aicode.* must route to AICode (not CloudCode daily),
// and WrapDualListener must accept both plain HTTP and TLS/h2 on the same loopback listener.
// PASS = AICode routing matches AND dual HTTP+TLS listener serves both protocols.
// FAIL = gRPC voice path misrouted or TLS handshake fails (bug exists in lite).
func TestUpstreamIssue_7_AICodeGRPCRoutesToAICodeAndDualTLS(t *testing.T) {
	srv := newFallbackTestServer(t, nil, nil)
	srv.cloudCode.aiCodeOverride = "https://aicode.test"
	upstreams := srv.cloudCode.grpcUpstreams("/google.gca.aicode.v1alpha.JetskiRemoteAgentProxyService/StreamVoice")
	if len(upstreams) != 1 || upstreams[0] != "https://aicode.test" {
		t.Fatalf("upstream #7 confirmed: grpcUpstreams routed AICode voice call to %v", upstreams)
	}

	tlsCfg, _, err := LoadDualTLSConfig(t.TempDir())
	if err != nil {
		t.Fatalf("LoadDualTLSConfig: %v", err)
	}
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dl := WrapDualListener(rawLn, tlsCfg)
	httpSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})}
	go func() { _ = httpSrv.Serve(dl) }()
	defer httpSrv.Close()

	// Plain HTTP
	plainResp, err := http.Get("http://" + rawLn.Addr().String() + "/healthz")
	if err != nil {
		t.Fatalf("plain HTTP failed on dual listener: %v", err)
	}
	plainResp.Body.Close()

	// TLS with InsecureSkipVerify (self-signed local cert generated into t.TempDir())
	tlsClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	tlsResp, err := tlsClient.Get("https://" + rawLn.Addr().String() + "/healthz")
	if err != nil {
		t.Fatalf("TLS failed on dual listener: %v", err)
	}
	tlsResp.Body.Close()
}

// TestUpstreamIssue_31_OpenCodeGoSessionAndUAHeaders verifies upstream #31:
// OpenCode Go requests must send x-opencode-session, a non-generic coding-agent User-Agent,
// and strip x-opencode-session on cross-origin redirects.
// PASS = all three invariants hold.
// FAIL = missing session ID, generic/empty User-Agent, or session header leaks cross-origin.
func TestUpstreamIssue_31_OpenCodeGoSessionAndUAHeaders(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://opencode.ai/zen/go/v1/chat/completions", nil)
	p := config.ProviderConfig{
		ID:       "opencode-go",
		BaseURL:  "https://opencode.ai/zen/go/v1",
		AuthType: "bearer",
		APIKey:   config.NewSecret("sk-oc"),
	}
	applyProviderAuth(req, p)

	var errs []string
	if req.Header.Get("x-opencode-session") == "" {
		errs = append(errs, "missing x-opencode-session header")
	}
	if ua := req.Header.Get("User-Agent"); ua == "" || strings.HasPrefix(ua, "Go-http-client") {
		errs = append(errs, "missing non-generic User-Agent header (got "+ua+")")
	}

	// Cross-origin redirect must strip x-opencode-session.
	srv := newFallbackTestServer(t, nil, nil)
	origReq, _ := http.NewRequest(http.MethodPost, "https://opencode.ai/zen/go/v1/chat/completions", nil)
	redirReq, _ := http.NewRequest(http.MethodPost, "https://other.example.com/v1/chat/completions", nil)
	redirReq.Header.Set("x-opencode-session", "sess-secret-123")
	if err := srv.httpClient.CheckRedirect(redirReq, []*http.Request{origReq}); err != nil {
		t.Fatalf("unexpected CheckRedirect error: %v", err)
	}
	if redirReq.Header.Get("x-opencode-session") != "" {
		errs = append(errs, "CheckRedirect leaked x-opencode-session to cross-origin host")
	}
	if len(errs) > 0 {
		t.Fatalf("upstream #31 confirmed: %s", strings.Join(errs, "; "))
	}
}

// TestUpstreamIssue_36_ClientCancelNot504 verifies part of upstream #36:
// When a client cancels a request during retry backoff, the gateway should report
// client-closed status (499), NOT HTTP 504 Gateway Timeout.
// Trigger: upstream returns 503 with MaxRetries=1 while client cancels context immediately.
// PASS = response status is 499 (not 504).
// FAIL = response status is 504 Gateway Timeout (bug exists in lite).
func TestUpstreamIssue_36_ClientCancelNot504(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer ts.Close()

	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Get()
	cfg.Providers = []config.ProviderConfig{openAICompatProvider("p1", "m1", ts.URL)}
	cfg.Routing.FallbackEnabled = false
	cfg.Guardrails.MaxRetries = 1
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	srv := New(store, telemetry.NewStore(filepath.Join(dir, "data")))

	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/m1:generateContent", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.handleGeminiProxy(rec, req)

	if rec.Code == http.StatusGatewayTimeout {
		t.Fatalf("upstream #36 confirmed: client-canceled request returned HTTP 504 Gateway Timeout instead of 499 (body=%s)", rec.Body.String())
	}
	if rec.Code != 499 {
		t.Fatalf("expected status 499 on client cancellation, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}

// TestUpstreamIssue_112_LargeContextNotSilentlyTruncatedAt32MiB verifies upstream #112:
// Request bodies larger than 32 MiB must NOT be silently truncated into HTTP 400
// "invalid Gemini JSON request: unexpected end of JSON input".
// Trigger: valid GeminiRequest JSON slightly larger than 32 MiB.
// PASS = server either accepts >32 MiB or returns HTTP 413 Request Entity Too Large.
// FAIL = server truncates body mid-JSON and returns HTTP 400 unexpected end of JSON input (bug exists in lite).
func TestUpstreamIssue_112_LargeContextNotSilentlyTruncatedAt32MiB(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer upstream.Close()

	srv := newFallbackTestServer(t, []config.ProviderConfig{openAICompatProvider("p1", "m1", upstream.URL)}, nil)

	const padLen = (32 << 20) + 1024
	var buf bytes.Buffer
	buf.Grow(padLen + 128)
	buf.WriteString(`{"contents":[{"role":"user","parts":[{"text":"`)
	buf.Write(bytes.Repeat([]byte("a"), padLen))
	buf.WriteString(`"}]}]}`)

	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/m1:generateContent", bytes.NewReader(buf.Bytes()))
	rec := httptest.NewRecorder()
	srv.handleGeminiProxy(rec, req)

	if rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "unexpected end of JSON input") {
		t.Fatalf("upstream #112 confirmed: >32 MiB valid JSON request was silently truncated and failed with 400 unexpected end of JSON input")
	}
}

// TestUpstreamIssue_140_NullCatalogResponseDoesNotPanic verifies upstream PR #142 (related to #140):
// If CloudCode upstream returns HTTP 200 with literal JSON `null`, proxyUpstreamAndMutateJSON
// must NOT panic with "assignment to entry in nil map" inside InjectBYOMModelsIntoCatalog.
// Trigger: mock CloudCode upstream returning `null` for POST /v1internal:fetchAvailableModels.
// PASS = returns cleanly without panicking.
// FAIL = panics on nil map assignment (bug exists in lite).
func TestUpstreamIssue_140_NullCatalogResponseDoesNotPanic(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`null`))
	}))
	defer upstream.Close()

	srv := newFallbackTestServer(t, []config.ProviderConfig{openAICompatProvider("p1", "m1", "https://api.example.com/v1")}, nil)
	srv.cloudCode.overrideURL = upstream.URL

	req := httptest.NewRequest(http.MethodPost, "/v1internal:fetchAvailableModels", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	var panicked any
	func() {
		defer func() {
			panicked = recover()
		}()
		srv.handleCloudCode(rec, req)
	}()
	if panicked != nil {
		t.Fatalf("upstream #140 / PR #142 confirmed: JSON null catalog response caused panic: %v", panicked)
	}
}

// TestUpstreamIssue_150_5xxFallbackWhenHealthySiblingExists verifies part (2) of upstream #150:
// Even without listing 502/503/504 in fallbackOnStatuses, a 503 UNAVAILABLE from the primary
// provider must automatically fail over to a healthy sibling when FallbackEnabled=true.
// Trigger: primary returns 503, secondary returns 200.
// PASS = request succeeds (200) via secondary provider.
// FAIL = 503 returned without attempting fallback.
func TestUpstreamIssue_150_5xxFallbackWhenHealthySiblingExists(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body string
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		if strings.Contains(body, `"m1"`) {
			http.Error(w, "high demand", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","choices":[{"message":{"content":"from-secondary"},"finish_reason":"stop"}]}`))
	}))
	defer upstream.Close()

	srv := newFallbackTestServer(t, []config.ProviderConfig{
		openAICompatProviderModels("p1", upstream.URL, "m1", "m2"),
	}, []string{"p1/m2"})

	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/m1:generateContent", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	rec := httptest.NewRecorder()
	srv.handleGeminiProxy(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from-secondary") {
		t.Fatalf("upstream #150 part (2) confirmed: 503 did not fall back to healthy sibling (code=%d, body=%s)", rec.Code, rec.Body.String())
	}
	_ = time.Second
}
