package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agy-byom/internal/config"
	"agy-byom/internal/protocol"
	"agy-byom/internal/router"
	"agy-byom/internal/telemetry"
)

// geminiMaxRequestBytes bounds buffered JSON decoding on the /v1beta/models
// Gemini proxy route. Oversized bodies are rejected with 413 instead of being
// silently truncated into invalid JSON.
var geminiMaxRequestBytes int64 = 256 << 20

const statusClientClosedRequest = 499

var defaultFallbackStatuses = map[int]bool{
	http.StatusRequestTimeout:  true,
	http.StatusTooManyRequests: true,
}

func (s *Server) handleGeminiProxy(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path

	// Model discovery: GET /v1beta/models or GET /models
	if r.Method == http.MethodGet && (path == "/v1beta/models" || path == "/models" || path == "/v1beta/models/" || path == "/models/") {
		s.handleListModels(w, r)
		return
	}

	if r.Method != http.MethodPost {
		writeGeminiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	requestedModel, action, ok := parseGeminiActionPath(path)
	if !ok {
		writeGeminiError(w, http.StatusNotFound, "unsupported Gemini endpoint: "+path)
		return
	}

	// Support explicit variant effort encoded as "<model>@<effort>" (e.g. "qwen4-max@high")
	explicitEffort := ""
	if at := strings.LastIndex(requestedModel, "@"); at > 0 && at < len(requestedModel)-1 {
		explicitEffort = strings.ToLower(strings.TrimSpace(requestedModel[at+1:]))
		requestedModel = strings.TrimSpace(requestedModel[:at])
	}

	// Read bounded body without silently truncating oversized payloads.
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, geminiMaxRequestBytes+1))
	if err != nil {
		writeGeminiError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	if int64(len(rawBody)) > geminiMaxRequestBytes {
		writeGeminiError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body exceeds %d bytes limit; run /compact or remove large attachments, then retry", geminiMaxRequestBytes))
		return
	}

	cfg := s.store.Get()
	if shouldPassthroughGemini(r, cfg, requestedModel) {
		s.handleGeminiUpstreamPassthrough(w, r, rawBody)
		return
	}
	if shouldRejectUnmappedNativeGemini(r, cfg, requestedModel) {
		writeGeminiError(w, http.StatusNotFound, fmt.Sprintf("unmapped Gemini model %q cannot be routed with the local BYOM credential; choose a configured BYOM model or provide a real Google credential", requestedModel))
		return
	}

	var gReq protocol.GeminiRequest
	if err := json.Unmarshal(rawBody, &gReq); err != nil {
		writeGeminiError(w, http.StatusBadRequest, "invalid Gemini JSON request: "+err.Error())
		return
	}

	// Fast local token estimation for :countTokens
	if action == "countTokens" {
		sig := protocol.ExtractRequestSignals(&gReq)
		writeJSON(w, http.StatusOK, map[string]int{
			"totalTokens": sig.ApproxInputTokens,
		})
		return
	}

	release, err := s.guard.Acquire()
	if err != nil {
		writeGeminiError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	defer release()

	sig := protocol.ExtractRequestSignals(&gReq)
	plan, err := router.Resolve(cfg, requestedModel, sig, s.guard)
	if err != nil {
		writeGeminiError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	// Apply explicit @effort from model picker unless background-guard already lowered it
	if explicitEffort != "" && plan.Primary.EffortOverride == "" {
		plan.Primary.EffortOverride = explicitEffort
	}

	isStream := action == "streamGenerateContent"
	wantSSE := strings.EqualFold(r.URL.Query().Get("alt"), "sse")
	if isStream && !wantSSE {
		// Default to SSE when Accept asks for event-stream
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			wantSSE = true
		}
	}

	targets := append([]router.ResolvedTarget{plan.Primary}, plan.Fallbacks...)
	reqID := newRequestID()
	start := time.Now()

	var lastErr error
	var lastStatus int
	var skipped []string

	for attemptIdx, target := range targets {
		fallbackUsed := attemptIdx > 0
		if fallbackUsed && !s.guard.AllowProvider(target.Provider.ID) {
			skipped = append(skipped, target.Ref)
			continue
		}
		var statusCode int
		var ttftMs int64
		var usage protocol.UsageSnapshot
		var callErr error
		if target.Provider.API != "" && target.Provider.API != "openai-compatible" {
			statusCode, callErr = http.StatusBadRequest, fmt.Errorf("unsupported provider api %q (agy-byom-lite supports openai-compatible only)", target.Provider.API)
		} else {
			statusCode, ttftMs, usage, callErr = s.executeOpenAITarget(r.Context(), w, cfg, &gReq, target, isStream, wantSSE)
		}
		latencyMs := time.Since(start).Milliseconds()
		routeReason := target.Reason
		if len(skipped) > 0 {
			routeReason += " (breaker-skipped: " + strings.Join(skipped, ", ") + ")"
		}
		if callErr == nil {
			s.guard.RecordSuccess(target.Provider.ID)
			effort := resolveLoggedEffort(&gReq, target)
			s.telemetry.Record(telemetry.RequestEvent{
				ID:                reqID,
				Timestamp:         time.Now().UTC(),
				RequestedModel:    requestedModel,
				ProviderID:        target.Provider.ID,
				ModelID:           target.Model.ID,
				ModelRef:          target.Ref,
				RouteReason:       routeReason,
				Effort:            effort,
				Stream:            isStream,
				FallbackUsed:      fallbackUsed,
				StatusCode:        statusCode,
				LatencyMs:         latencyMs,
				TTFTMs:            ttftMs,
				InputTokens:       usage.InputTokens,
				OutputTokens:      usage.OutputTokens,
				CacheReadTokens:   usage.CacheReadTokens,
				CacheCreateTokens: usage.CacheCreationToken,
				CacheUnknown:      usage.CacheUnknown,
				ContextWindow:     target.Model.ContextWindow,
			})
			return
		}

		// Redact any secrets before recording error
		safeErr := redactProviderSecrets(callErr.Error(), target.Provider)
		lastErr = errors.New(safeErr)
		lastStatus = statusCode

		if r.Context().Err() == nil && statusCode != statusClientClosedRequest &&
			(statusCode == 0 || statusCode >= 500 || statusCode == http.StatusTooManyRequests ||
				(errors.Is(callErr, errStreamCommitted) && !errors.Is(callErr, context.Canceled))) {
			s.guard.RecordFailure(target.Provider.ID, sanitizeTelemetryError(statusCode, safeErr))
		} else {
			// Neutral terminal outcomes (non-retryable 4xx, client cancellation):
			// neither a provider failure nor a success. Still release any
			// half-open probe slot so the provider is not excluded forever.
			s.guard.RecordNeutral(target.Provider.ID)
		}

		recordedStatus := statusCode
		if recordedStatus == 0 {
			recordedStatus = http.StatusBadGateway
		}
		s.telemetry.Record(telemetry.RequestEvent{
			ID:             reqID,
			Timestamp:      time.Now().UTC(),
			RequestedModel: requestedModel,
			ProviderID:     target.Provider.ID,
			ModelID:        target.Model.ID,
			ModelRef:       target.Ref,
			RouteReason:    routeReason,
			Stream:         isStream,
			FallbackUsed:   fallbackUsed,
			StatusCode:     recordedStatus,
			LatencyMs:      latencyMs,
			Error:          sanitizeTelemetryError(recordedStatus, safeErr),
		})

		// If headers were already committed to the client stream, we cannot retry/fallback.
		if errors.Is(callErr, errStreamCommitted) {
			return
		}
		if !shouldFallbackOnStatus(cfg.Routing, statusCode, callErr) {
			break
		}
	}

	if lastStatus < 400 {
		lastStatus = http.StatusBadGateway
	}
	msg := "all upstream targets failed"
	if lastErr != nil {
		msg = lastErr.Error()
	}
	if len(skipped) > 0 {
		msg += " (skipped, breaker open: " + strings.Join(skipped, ", ") + ")"
	}
	writeGeminiError(w, lastStatus, msg)
}

var errStreamCommitted = errors.New("stream already committed to client")

// shouldFallbackOnStatus reports whether the current attempt may continue to
// the next fallback target. Transport errors (0), 5xx, and default transient
// statuses (408, 429) always continue; configured routing.fallbackOnStatuses
// extends those defaults.
func shouldFallbackOnStatus(routing config.RoutingConfig, statusCode int, callErr error) bool {
	if errors.Is(callErr, context.Canceled) || statusCode == statusClientClosedRequest {
		return false
	}
	if statusCode == 0 || statusCode >= 500 {
		return true
	}
	if statusCode < 400 {
		return false
	}
	if defaultFallbackStatuses[statusCode] {
		return true
	}
	if len(routing.FallbackOnStatuses) == 0 {
		return false
	}
	for _, token := range routing.FallbackOnStatuses {
		switch strings.ToLower(strings.TrimSpace(token)) {
		case "any":
			return true
		case "4xx":
			if statusCode >= 400 && statusCode <= 499 {
				return true
			}
		case "5xx":
			if statusCode >= 500 && statusCode <= 599 {
				return true
			}
		default:
			if code, err := strconv.Atoi(strings.TrimSpace(token)); err == nil && code == statusCode {
				return true
			}
		}
	}
	return false
}

func (s *Server) handleListModels(w http.ResponseWriter, _ *http.Request) {
	cfg := s.store.Get()
	list := protocol.GeminiModelList{
		Models: make([]protocol.GeminiModelInfo, 0),
	}
	for _, p := range cfg.Providers {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if !m.Enabled {
				continue
			}
			alias := m.Alias
			if alias == "" {
				alias = strings.ToLower(m.ID)
			}
			list.Models = append(list.Models, protocol.GeminiModelInfo{
				Name:                       "models/" + alias,
				DisplayName:                fmt.Sprintf("%s [%s]", m.Name, p.Name),
				Description:                fmt.Sprintf("BYOM via %s (%s) — inputs: %s", p.ID, p.API, strings.Join(m.Inputs, ",")),
				InputTokenLimit:            m.ContextWindow,
				OutputTokenLimit:           m.MaxTokens,
				SupportedGenerationMethods: []string{"generateContent", "streamGenerateContent", "countTokens"},
			})
		}
	}
	writeJSON(w, http.StatusOK, list)
}

func parseGeminiActionPath(path string) (model string, action string, ok bool) {
	// Support:
	//   /v1beta/models/<model>:<action>
	//   /v1/models/<model>:<action>
	//   /models/<model>:<action>
	//   /models/<prefix>/v1beta/models/<model>:<action>
	//   including model IDs containing "models/" (e.g. accounts/fireworks/models/deepseek-v3)
	p := strings.TrimPrefix(path, "/")
	var rest string
	switch {
	case strings.Contains(p, "v1beta/models/"):
		idx := strings.Index(p, "v1beta/models/")
		rest = p[idx+len("v1beta/models/"):]
	case strings.Contains(p, "v1/models/"):
		idx := strings.Index(p, "v1/models/")
		rest = p[idx+len("v1/models/"):]
	case strings.HasPrefix(p, "models/"):
		rest = strings.TrimPrefix(p, "models/")
	default:
		idx := strings.Index(p, "models/")
		if idx < 0 {
			return "", "", false
		}
		rest = p[idx+len("models/"):]
	}
	colon := strings.LastIndex(rest, ":")
	if colon <= 0 || colon == len(rest)-1 {
		return "", "", false
	}
	model = strings.TrimSpace(rest[:colon])
	action = strings.TrimSpace(rest[colon+1:])
	switch action {
	case "generateContent", "streamGenerateContent", "countTokens":
		return model, action, true
	default:
		return "", "", false
	}
}

func hasVersionedOrOpenAISuffix(baseURL string) bool {
	low := strings.ToLower(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	for _, suf := range []string{"/v1", "/v2", "/v3", "/v4", "/v1beta", "/v1beta/openai", "/openai"} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	return false
}

func buildOpenAIChatURL(baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(b, "/chat/completions") {
		return b
	}
	if hasVersionedOrOpenAISuffix(b) {
		return b + "/chat/completions"
	}
	return b + "/v1/chat/completions"
}

func (s *Server) executeOpenAITarget(
	ctx context.Context,
	w http.ResponseWriter,
	cfg config.Config,
	gReq *protocol.GeminiRequest,
	target router.ResolvedTarget,
	isStream bool,
	wantSSE bool,
) (int, int64, protocol.UsageSnapshot, error) {
	oReq, err := protocol.GeminiToOpenAI(gReq, protocol.TranslateOptions{
		Model:             target.Model,
		Stream:            isStream,
		EffortOverride:    target.EffortOverride,
		PreserveReasoning: target.Model.PreserveReasoning,
	})
	if err != nil {
		return http.StatusBadRequest, 0, protocol.UsageSnapshot{}, err
	}
	payload, err := json.Marshal(oReq)
	if err != nil {
		return http.StatusInternalServerError, 0, protocol.UsageSnapshot{}, err
	}

	endpoint := buildOpenAIChatURL(target.Provider.BaseURL)
	reqStart := time.Now()
	retries := max(0, cfg.Guardrails.MaxRetries)

	var resp *http.Response
	var reqErr error
	var opencodeSession string
	for try := 0; try <= retries; try++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return http.StatusBadRequest, 0, protocol.UsageSnapshot{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if isStream {
			httpReq.Header.Set("Accept", "text/event-stream")
		}
		// OpenAI-compatible endpoints default to Bearer when AuthType is unset,
		// while preserving explicit apiKey (x-api-key) or none.
		p := target.Provider
		if p.AuthType == "" {
			p.AuthType = "bearer"
		}
		if try == 0 {
			opencodeSession = openCodeGoSession(httpReq.URL, p.ID, gReq.SessionID)
		}
		applyProviderAuthWithSession(httpReq, p, opencodeSession)

		resp, reqErr = s.httpClient.Do(httpReq)
		if reqErr == nil && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			break
		}
		if resp != nil && (reqErr != nil || try < retries) {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			resp = nil
		}
		if try < retries {
			select {
			case <-ctx.Done():
				return statusClientClosedRequest, 0, protocol.UsageSnapshot{}, ctx.Err()
			case <-time.After(time.Duration(250*(try+1)) * time.Millisecond):
			}
		}
	}
	if reqErr != nil {
		if ctx.Err() != nil {
			return statusClientClosedRequest, 0, protocol.UsageSnapshot{}, ctx.Err()
		}
		return http.StatusBadGateway, 0, protocol.UsageSnapshot{}, fmt.Errorf("upstream network error (%s): %w", target.Provider.ID, reqErr)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		msg := strings.TrimSpace(string(errBody))
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return resp.StatusCode, 0, protocol.UsageSnapshot{}, fmt.Errorf("upstream %s HTTP %d: %s", target.Provider.ID, resp.StatusCode, msg)
	}

	if !isStream {
		ttft := time.Since(reqStart).Milliseconds()
		var oResp protocol.OpenAIResponse
		if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&oResp); err != nil {
			return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, fmt.Errorf("decode openai unary response: %w", err)
		}
		if err := protocol.ValidateOpenAIUnary(&oResp); err != nil {
			return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, err
		}
		gResp, usage := protocol.OpenAIUnaryToGemini(&oResp, target.Ref)
		w.Header().Set("X-BYOM-Provider", target.Provider.ID)
		w.Header().Set("X-BYOM-Model", target.Model.ID)
		w.Header().Set("X-BYOM-Route", target.Reason)
		writeJSON(w, http.StatusOK, gResp)
		return http.StatusOK, ttft, usage, nil
	}

	return s.writeGeminiStreamResponse(w, reqStart, wantSSE, target, func(emit func(*protocol.GeminiResponse) error) (protocol.UsageSnapshot, error) {
		return protocol.StreamOpenAIToGemini(resp.Body, target.Ref, emit)
	})
}

func (s *Server) writeGeminiStreamResponse(
	w http.ResponseWriter,
	reqStart time.Time,
	wantSSE bool,
	target router.ResolvedTarget,
	run func(emit func(*protocol.GeminiResponse) error) (protocol.UsageSnapshot, error),
) (int, int64, protocol.UsageSnapshot, error) {
	flusher, _ := w.(http.Flusher)
	var firstChunk bool
	var ttftMs int64
	var arrayStarted bool
	commit := func() {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-BYOM-Provider", target.Provider.ID)
		w.Header().Set("X-BYOM-Model", target.Model.ID)
		w.Header().Set("X-BYOM-Route", target.Reason)
		if wantSSE {
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(http.StatusOK)
		if !wantSSE {
			_, _ = io.WriteString(w, "[")
		}
	}
	usage, streamErr := run(func(chunk *protocol.GeminiResponse) error {
		if !firstChunk {
			firstChunk = true
			ttftMs = time.Since(reqStart).Milliseconds()
			// Nothing may be written to the client before the first chunk:
			// a stream that dies before producing anything (empty/garbage
			// upstream SSE) must stay uncommitted so the proxy loop can
			// record the failure and try the next fallback target.
			commit()
		}
		b, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		if wantSSE {
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return err
			}
		} else {
			if arrayStarted {
				if _, err := io.WriteString(w, ",\n"); err != nil {
					return err
				}
			}
			arrayStarted = true
			if _, err := w.Write(b); err != nil {
				return err
			}
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	})
	if streamErr == nil && !firstChunk {
		// A translator that succeeds without emitting anything must still
		// produce a well-formed response (headers plus an empty JSON array
		// or an empty event stream), exactly as before the deferred commit.
		commit()
	}
	if !wantSSE && streamErr == nil {
		_, _ = io.WriteString(w, "]")
		if flusher != nil {
			flusher.Flush()
		}
	}
	if streamErr != nil {
		if !firstChunk {
			// Failed before any client bytes were written: report the
			// failure without errStreamCommitted so fallback stays possible,
			// and drop the account header staged for this attempt so it
			// cannot leak onto a later fallback's response.
			w.Header().Del("X-BYOM-Account")
			return http.StatusBadGateway, ttftMs, usage, streamErr
		}
		return http.StatusOK, ttftMs, usage, fmt.Errorf("%w: %v", errStreamCommitted, streamErr)
	}
	return http.StatusOK, ttftMs, usage, nil
}

func applyProviderAuth(req *http.Request, p config.ProviderConfig) {
	applyProviderAuthWithSession(req, p, openCodeGoSession(req.URL, p.ID, ""))
}

func applyProviderAuthWithSession(req *http.Request, p config.ProviderConfig, opencodeSession string) {
	// Apply custom headers first so explicit AuthType / APIKey cannot be silently overridden.
	for k, v := range p.CustomHeaders {
		tk := strings.TrimSpace(k)
		if tk == "" || strings.EqualFold(tk, "host") || strings.EqualFold(tk, "content-length") {
			continue
		}
		req.Header.Set(tk, v)
	}
	key := p.APIKey.Expose()
	if key != "" {
		switch p.AuthType {
		case "bearer":
			req.Header.Set("Authorization", "Bearer "+key)
		case "none":
			// no auth header
		default:
			req.Header.Set("x-api-key", key)
		}
	}
	if req.Header.Get(openCodeGoSessionHeader) == "" {
		applyOpenCodeGoHeaders(req, opencodeSession)
	}
}

func redactProviderSecrets(input string, p config.ProviderConfig) string {
	secrets := make([]config.SecretString, 0, 1+len(p.CustomHeaders))
	secrets = append(secrets, p.APIKey)
	for _, v := range p.CustomHeaders {
		if len(strings.TrimSpace(v)) >= 6 {
			secrets = append(secrets, config.NewSecret(v))
		}
	}
	return config.RedactText(input, secrets...)
}

// sanitizeTelemetryError strips echoed upstream request/JSON bodies before persisting
// errors to metrics.json so prompt or tool content never leaks into telemetry.
func sanitizeTelemetryError(statusCode int, safeErr string) string {
	if safeErr == "" {
		return ""
	}
	if strings.Contains(safeErr, "stream already committed") {
		return "stream interrupted mid-response"
	}
	if strings.Contains(safeErr, "upstream network error") {
		return "upstream network error"
	}
	if statusCode >= 400 {
		return fmt.Sprintf("upstream HTTP %d", statusCode)
	}
	if len(safeErr) > 120 {
		return safeErr[:120]
	}
	return safeErr
}

func shouldRejectUnmappedNativeGemini(r *http.Request, cfg config.Config, requestedModel string) bool {
	model := strings.ToLower(strings.TrimSpace(requestedModel))
	if !strings.HasPrefix(model, "gemini-") || router.IsExplicitlyConfiguredModel(cfg, requestedModel) {
		return false
	}
	if strings.TrimSpace(r.Header.Get("x-goog-api-key")) == "agy-byom-local" ||
		strings.TrimSpace(r.URL.Query().Get("key")) == "agy-byom-local" {
		return true
	}
	authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
	return len(authHdr) > len("bearer ") && strings.EqualFold(authHdr[:len("bearer ")], "bearer ") &&
		strings.TrimSpace(authHdr[len("bearer "):]) == "agy-byom-local"
}

func shouldPassthroughGemini(r *http.Request, cfg config.Config, requestedModel string) bool {
	if router.IsExplicitlyConfiguredModel(cfg, requestedModel) {
		return false
	}
	if key := strings.TrimSpace(r.Header.Get("x-goog-api-key")); key != "" && key != "agy-byom-local" {
		return true
	}
	if qk := strings.TrimSpace(r.URL.Query().Get("key")); qk != "" && qk != "agy-byom-local" {
		return true
	}
	authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authHdr) > len("bearer ") && strings.EqualFold(authHdr[:len("bearer ")], "bearer ") {
		tok := strings.TrimSpace(authHdr[len("bearer "):])
		if tok != "" && tok != "agy-byom-local" {
			return true
		}
	}
	return false
}

func (s *Server) handleGeminiUpstreamPassthrough(w http.ResponseWriter, r *http.Request, rawBody []byte) {
	base := strings.TrimRight(s.geminiUpstreamURL, "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	targetURL := base + r.URL.RequestURI()
	req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bytes.NewReader(rawBody))
	if err != nil {
		writeGeminiError(w, http.StatusBadGateway, "upstream request error: "+err.Error())
		return
	}
	copyForwardHeaders(req.Header, r.Header, true)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		writeGeminiError(w, http.StatusBadGateway, "upstream error: "+err.Error())
		return
	}
	defer resp.Body.Close()

	copyResponseHeaders(w.Header(), resp.Header, false)
	w.WriteHeader(resp.StatusCode)
	flusher, canFlush := w.(http.Flusher)
	buf := make([]byte, 16*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if rerr != nil {
			return
		}
	}
}

func writeGeminiError(w http.ResponseWriter, code int, msg string) {
	status := "INTERNAL"
	switch code {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		status = "INVALID_ARGUMENT"
	case http.StatusUnauthorized, http.StatusForbidden:
		status = "PERMISSION_DENIED"
	case http.StatusNotFound:
		status = "NOT_FOUND"
	case http.StatusTooManyRequests:
		status = "RESOURCE_EXHAUSTED"
	case http.StatusServiceUnavailable, http.StatusBadGateway, http.StatusGatewayTimeout:
		status = "UNAVAILABLE"
	}
	writeJSON(w, code, map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": msg,
			"status":  status,
		},
	})
}

func newRequestID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "req_" + hex.EncodeToString(b[:])
}

func resolveLoggedEffort(gReq *protocol.GeminiRequest, target router.ResolvedTarget) string {
	if target.EffortOverride != "" {
		return target.EffortOverride
	}
	if gReq != nil && gReq.GenerationConfig != nil && gReq.GenerationConfig.ThinkingConfig != nil {
		if lvl := strings.ToLower(strings.TrimSpace(gReq.GenerationConfig.ThinkingConfig.ThinkingLevel)); lvl != "" {
			return lvl
		}
	}
	if target.Model.Thinking.DefaultLevel != "" {
		return target.Model.Thinking.DefaultLevel
	}
	return "high"
}
