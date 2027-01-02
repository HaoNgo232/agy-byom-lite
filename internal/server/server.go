package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"agy-byom/internal/antigravity"
	"agy-byom/internal/brand"
	"agy-byom/internal/config"
	"agy-byom/internal/router"
	"agy-byom/internal/telemetry"
)

type Server struct {
	store             *config.Store
	guard             *router.Guard
	telemetry         *telemetry.Store
	cloudCode         *cloudCodeClient
	geminiUpstreamURL string // defaults to https://generativelanguage.googleapis.com; overridable in tests
	httpClient           *http.Client
	startedAt            time.Time
	shutdownMu           sync.RWMutex
	onShutdown           func()
	antigravityStatusFn  func(gatewayStartedAt time.Time, envActive bool) antigravity.AntigravityRuntimeStatus
	antigravityRestartFn func(cfg config.Config) error
	winEnvActiveFn       func(cfg config.Config) bool
	mux                  *http.ServeMux
}

func New(store *config.Store, tel *telemetry.Store) *Server {
	cfg := store.Get()
	headerTimeout := time.Duration(cfg.Server.UpstreamTimeout) * time.Second
	if headerTimeout <= 0 {
		headerTimeout = 120 * time.Second
	}
	s := &Server{
		store:                store,
		guard:                router.NewGuard(cfg.Guardrails),
		telemetry:            tel,
		cloudCode:            newCloudCodeClient(),
		geminiUpstreamURL:    "https://generativelanguage.googleapis.com",
		startedAt:            time.Now().UTC(),
		antigravityStatusFn:  antigravity.GetAntigravityRuntimeStatus,
		antigravityRestartFn: antigravity.RestartAntigravity,
		winEnvActiveFn:       antigravity.IsWindowsUserEnvActive,
		mux:                  http.NewServeMux(),
	}
	s.httpClient = &http.Client{
		// Timeout=0 so long streaming responses are never killed mid-stream;
		// ResponseHeaderTimeout guards stalled upstreams before first byte.
		Timeout: 0,
		Transport: &http.Transport{
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: headerTimeout,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("stopped after 3 redirects")
			}
			if req.URL == nil {
				return errors.New("redirect missing target URL")
			}
			allowLAN := s.store.Get().Server.AllowInsecureLAN
			if err := config.ValidateUpstreamURL(req.URL.String(), allowLAN); err != nil {
				return fmt.Errorf("blocked unsafe redirect target %q: %w", req.URL.Host, err)
			}
			if len(via) > 0 && via[0].URL != nil {
				// Prevent remote upstreams from pivoting via redirect into loopback/private hosts
				if !isLoopbackHostname(via[0].URL.Hostname()) && (isLoopbackHostname(req.URL.Hostname()) || isPrivateOrLocalHostname(req.URL.Hostname())) {
					return fmt.Errorf("blocked cross-boundary redirect to local address %q", req.URL.Hostname())
				}
				if !strings.EqualFold(via[0].URL.Host, req.URL.Host) {
					req.Header.Del("Authorization")
					req.Header.Del("x-api-key")
					req.Header.Del("Cookie")
					req.Header.Del(openCodeGoSessionHeader)
					for k := range req.Header {
						lk := strings.ToLower(k)
						if strings.Contains(lk, "key") || strings.Contains(lk, "token") || strings.Contains(lk, "auth") || strings.Contains(lk, "secret") {
							req.Header.Del(k)
						}
					}
				}
			}
			return nil
		},
	}

	store.OnChange(func(next config.Config) {
		s.guard.UpdateConfig(next.Guardrails)
	})

	s.registerRoutes()
	return s
}

func (s *Server) SetShutdownFunc(fn func()) {
	s.shutdownMu.Lock()
	s.onShutdown = fn
	s.shutdownMu.Unlock()
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) ListenAddr() string {
	cfg := s.store.Get()
	host := cfg.Server.Host
	if host == "" {
		host = config.DefaultListenHost
	}
	port := cfg.Server.Port
	if port == 0 {
		port = config.DefaultListenPort
	}
	return fmt.Sprintf("%s:%d", host, port)
}

func (s *Server) registerRoutes() {
	// Health check
	s.mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"uptimeSec": int64(time.Since(s.startedAt).Seconds()),
		})
	})

	// Admin REST API (Host + Origin + Sec-Fetch-Site + method-protected)
	s.mux.HandleFunc("/api/v1/overview", s.protectAdminAPI(requireMethod(http.MethodGet, s.handleOverview)))
	s.mux.HandleFunc("/api/v1/config", s.protectAdminAPI(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s.handleGetConfig(w, r)
		case http.MethodPut, http.MethodPost:
			s.handleUpdateConfig(w, r)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		}
	}))
	s.mux.HandleFunc("/api/v1/providers/test", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleTestProvider)))
	s.mux.HandleFunc("/api/v1/providers/models", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleDiscoverModels)))
	s.mux.HandleFunc("/api/v1/antigravity/sync", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleAntigravitySync)))
	s.mux.HandleFunc("/api/v1/antigravity/status", s.protectAdminAPI(requireMethod(http.MethodGet, s.handleAntigravityStatus)))
	s.mux.HandleFunc("/api/v1/antigravity/restart", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleAntigravityRestart)))
	s.mux.HandleFunc("/api/v1/shutdown", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleShutdown)))
	s.mux.HandleFunc("/api/v1/events", s.protectAdminAPI(requireMethod(http.MethodGet, s.handleLiveEvents)))
	s.mux.HandleFunc("/api/v1/metrics/reset", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleResetMetrics)))
	s.mux.HandleFunc("/api/v1/breaker/reset", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleResetBreaker)))

	// Gemini wire proxy endpoints
	s.mux.HandleFunc("/studio", s.protectAdminAPI(s.handleStudioUI))
	s.mux.HandleFunc("/studio/", s.protectAdminAPI(s.handleStudioUI))
	s.mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		serveBrandAsset(w, r, "image/x-icon", brand.IconICO)
	})
	s.mux.HandleFunc("/brand-mark.svg", func(w http.ResponseWriter, r *http.Request) {
		serveBrandAsset(w, r, "image/svg+xml", brand.MarkSVG)
	})
	s.mux.HandleFunc("/v1beta/", protectGeminiProxy(s.handleGeminiProxy))
	s.mux.HandleFunc("/v1/", protectGeminiProxy(s.handleGeminiProxy))
	s.mux.HandleFunc("/models", protectGeminiProxy(s.handleGeminiProxy))
	s.mux.HandleFunc("/models/", protectGeminiProxy(s.handleGeminiProxy))

	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if isGRPCRequest(r) {
			if ok, reason := browserRequestAllowed(r); !ok {
				writeGeminiError(w, http.StatusForbidden, reason)
				return
			}
			s.handleGRPCUpstreamPassthrough(w, r)
			return
		}
		if isCloudCodePath(r.URL.Path) {
			if ok, reason := browserRequestAllowed(r); !ok {
				writeGeminiError(w, http.StatusForbidden, reason)
				return
			}
			s.handleCloudCode(w, r)
			return
		}
		if isAICodePath(r.URL.Path) {
			if ok, reason := browserRequestAllowed(r); !ok {
				writeGeminiError(w, http.StatusForbidden, reason)
				return
			}
			s.handleAICode(w, r)
			return
		}
		if r.URL.Path == "/" {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"service": "agy-byom",
				"ui":      "Use the BYOM Studio plugin inside Antigravity, or open /studio in a browser",
				"studio":  "/studio",
				"health":  "/healthz",
			})
			return
		}
		http.NotFound(w, r)
	})
}

func requireMethod(method string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		next(w, r)
	}
}

func isLoopbackHostname(hostname string) bool {
	h := strings.ToLower(strings.TrimSpace(hostname))
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isPrivateOrLocalHostname(hostname string) bool {
	ip := net.ParseIP(strings.TrimSpace(hostname))
	if ip == nil {
		return false
	}
	return ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
