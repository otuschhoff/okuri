// Package web implements okuri's HTTP server, REST API endpoints, SSE live
// event hub, panic-recovery/security/read-only-drain middleware, and embedded
// SPA static asset serving.
package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/dispatch"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/internal/textutil"
	"github.com/otuschhoff/okuri/jobs"
	"github.com/otuschhoff/okuri/migrate"
	"github.com/otuschhoff/okuri/prefcalc"
	"github.com/otuschhoff/okuri/reports"
	"github.com/otuschhoff/okuri/search"
	"github.com/otuschhoff/okuri/store"
	v2 "github.com/otuschhoff/okuri/v2"
)

const (
	defaultReadinessTimeout  = 3 * time.Second
	defaultReadHeaderTimeout = 5 * time.Second
	defaultMaxHeaderBytes    = 1 << 20 // 1 MiB
	maxJSONDecodeBytes       = 4 << 20 // fallback if ServerConfig.MaxBodyBytes <= 0
	jsonKeyStatus            = "status"
	jsonKeyReadOnly          = "read_only"
	jsonKeyCustomer          = "customer"
	maxPDFFilenameRunes      = 128

	headerCSP  = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'self'"
	headerHSTS = "max-age=31536000; includeSubDomains"
)

// Dependencies bundles the service collaborators injected into [NewServer].
type Dependencies struct {
	Config               config.Config
	DB                   *db.Handle
	Dispatch             *dispatch.Service
	Consignments         *store.ConsignmentStore
	Packing              *store.PackingStore
	MasterData           *store.MasterDataStore
	PrefCalcStore        *store.PrefCalcStore
	PrefCalcEngine       *prefcalc.Engine
	CarrierProvider      carrierbridge.CarrierProvider
	CarrierModeProviders map[config.CarrierMode]carrierbridge.CarrierProvider
	CarrierQueue         *carrierbridge.WorkerQueue
	RateClient           *carrierbridge.RateClient
	SOAPAdapter          *carrierbridge.SOAPAdapter
	PDFRenderer          *reports.PDFRenderer
	IPPClient            *reports.IPPClient
	Syncer               *migrate.Syncer
	Search               *search.Index
	V2Store              *v2.Store
	V2Projector          *v2.Projector
	BlobStore            *v2.BlobStore
	Scheduler            *jobs.Scheduler
	Sessions             *auth.SessionStore
	OIDC                 *auth.OIDCHandler
	SPNEGO               *auth.SPNEGOHandler
	KeytabRotator        auth.KeytabRotator
	ReloadKeytab         func() error
	Directory            auth.DirectoryResolver
	SSE                  *SSEHub
	Audit                *audit.Logger
	Logger               *slog.Logger
}

// Server serves okuri's REST API, SSE event stream, auth routes, and embedded SPA.
// It implements [migrate.DrainController] for zero-loss online cutover.
type Server struct {
	deps         Dependencies
	handler      http.Handler
	maxBodyBytes int64
	readOnly     atomic.Bool
	carrierMode  atomic.Value
	dateFormat   atomic.Value
	addrLookup   *addressLookupClient
}

// NewServer constructs a configured [Server] with panic recovery, security headers,
// read-only cutover drain enforcement, and RBAC/CSRF-protected routes.
func NewServer(deps Dependencies) *Server {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.SSE == nil {
		deps.SSE = NewSSEHub(defaultMaxSSEClients, defaultSSEClientBuffer)
	}
	if deps.PDFRenderer == nil {
		deps.PDFRenderer = reports.NewPDFRenderer(reports.PDFRendererOptions{})
	}
	if deps.RateClient == nil && len(deps.Config.CarrierBridge.Providers) > 0 {
		deps.RateClient = carrierbridge.NewRateClient(deps.Config.CarrierBridge.Providers)
	}
	initDefaultStores(&deps)

	maxBody := deps.Config.Server.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = maxJSONDecodeBytes
	}

	s := &Server{
		deps:         deps,
		maxBodyBytes: maxBody,
		addrLookup:   newAddressLookupClient(defaultAddressLookupEndpoints()),
	}
	s.readOnly.Store(deps.Config.Server.ReadOnly)
	s.carrierMode.Store(deps.Config.CarrierBridge.Mode)
	initDF, err := normalizeDateFormatInput(deps.Config.Server.DateFormat)
	if err != nil {
		initDF = defaultWebDateFormat
	}
	s.dateFormat.Store(initDF)
	s.handler = s.buildHandler()
	return s
}

const (
	defaultWebDateFormat = "iso"
	auditResourceServer  = "server"
	modeAuto             = "auto"
	modeNone             = "none"
)

// DateFormat returns the active global default WebGUI date format ("iso", "de", "us", or "locale").
// Generated PDFs always use a fixed ISO 8601 format regardless of this setting.
func (s *Server) DateFormat() string {
	if v, ok := s.dateFormat.Load().(string); ok && v != "" {
		return v
	}
	return defaultWebDateFormat
}

// SetDateFormat updates the runtime global default WebGUI date format.
func (s *Server) SetDateFormat(raw string) error {
	norm, err := normalizeDateFormatInput(raw)
	if err != nil {
		return err
	}
	s.dateFormat.Store(norm)
	return nil
}

func normalizeDateFormatInput(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", defaultWebDateFormat:
		return defaultWebDateFormat, nil
	case "de", "eu", "dd.mm.yyyy":
		return "de", nil
	case "us", "mm/dd/yyyy":
		return "us", nil
	case "locale", modeAuto:
		return "locale", nil
	default:
		return "", fmt.Errorf("%w: unsupported date_format %q (expected iso, de, us, or locale)", domain.ErrValidation, raw)
	}
}

// CarrierMode returns the active runtime carrier dispatch mode.
func (s *Server) CarrierMode() config.CarrierMode {
	if v, ok := s.carrierMode.Load().(config.CarrierMode); ok {
		return v
	}
	return config.CarrierModeDisabled
}

// SetCarrierMode updates the active runtime carrier dispatch mode.
func (s *Server) SetCarrierMode(mode config.CarrierMode) error {
	norm, err := normalizeCarrierModeInput(string(mode))
	if err != nil {
		return err
	}
	s.carrierMode.Store(norm)
	return nil
}

const carrierModeDisabledStr = "disabled"

func normalizeCarrierModeInput(raw string) (config.CarrierMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", carrierModeDisabledStr, "off", modeNone:
		return config.CarrierModeDisabled, nil
	case "native", "normal", "rest":
		return config.CarrierModeNative, nil
	case "soap", "legacy":
		return config.CarrierModeSOAP, nil
	default:
		return "", fmt.Errorf("%w: unsupported carrier_mode %q (expected normal/native, legacy/soap, or disabled)", domain.ErrValidation, raw)
	}
}

func carrierModeAPIValue(mode config.CarrierMode) string {
	if mode == config.CarrierModeDisabled {
		return carrierModeDisabledStr
	}
	return string(mode)
}

func carrierModeLabel(mode config.CarrierMode) string {
	switch mode {
	case config.CarrierModeNative:
		return "Normal (Direct Carrier APIs)"
	case config.CarrierModeSOAP:
		return "Legacy (SOAP Middleware)"
	case config.CarrierModeDisabled:
		return "Disabled"
	default:
		return string(mode)
	}
}

//nolint:ireturn // returns interface abstraction implemented by SOAP or REST router providers.
func (s *Server) activeCarrierProvider() carrierbridge.CarrierProvider {
	mode := s.CarrierMode()
	if mode == config.CarrierModeDisabled {
		return nil
	}
	if p, ok := s.deps.CarrierModeProviders[mode]; ok && p != nil {
		return p
	}
	if mode == s.deps.Config.CarrierBridge.Mode {
		return s.deps.CarrierProvider
	}
	return nil
}

// Handler returns the root [http.Handler] with all middleware applied.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// SetReadOnly toggles read-only drain mode (rejecting API mutations with HTTP 503).
func (s *Server) SetReadOnly(enabled bool) {
	s.readOnly.Store(enabled)
}

// IsReadOnly reports whether read-only drain mode is currently active.
func (s *Server) IsReadOnly() bool {
	return s.readOnly.Load()
}

// ListenAndServe starts the configured [http.Server] and shuts down gracefully when ctx cancels.
func (s *Server) ListenAndServe(ctx context.Context) error {
	cfg := s.deps.Config.Server
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           s.handler,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
	}

	errCh := make(chan error, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				s.deps.Logger.ErrorContext(ctx, "http server goroutine panic recovered", "panic", rec, "stack", string(debug.Stack()))
				errCh <- fmt.Errorf("http server panic: %v", rec)
			}
			close(errCh)
		}()
		var serveErr error
		if strings.TrimSpace(cfg.TLSCertFile) != "" && strings.TrimSpace(cfg.TLSKeyFile) != "" {
			serveErr = srv.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
		} else {
			serveErr = srv.ListenAndServe()
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
	}()

	select {
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("http listen: %w", err)
		}
		return nil
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			return fmt.Errorf("http shutdown: %w", err)
		}
		return nil
	}
}

func initDefaultStores(deps *Dependencies) {
	if deps.DB == nil {
		return
	}
	if deps.Consignments == nil {
		deps.Consignments = store.NewConsignmentStore(deps.DB)
	}
	if deps.Packing == nil {
		deps.Packing = store.NewPackingStore(deps.DB)
	}
	if deps.MasterData == nil {
		deps.MasterData = store.NewMasterDataStore(deps.DB)
	}
	if deps.PrefCalcStore == nil {
		deps.PrefCalcStore = store.NewPrefCalcStore(deps.DB)
	}
	if deps.PrefCalcEngine == nil {
		deps.PrefCalcEngine = prefcalc.NewEngine(deps.PrefCalcStore)
	}
	if deps.Dispatch == nil {
		deps.Dispatch = dispatch.NewService(deps.DB, deps.Audit)
	}
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()

	// Unauthenticated operational probes.
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	// Authentication routes (Entra OIDC and Kerberos SPNEGO only).
	if s.deps.OIDC != nil {
		mux.HandleFunc("GET /auth/login", s.deps.OIDC.HandleLogin)
		mux.HandleFunc("GET /auth/callback", s.deps.OIDC.HandleCallback)
	}
	if s.deps.SPNEGO != nil {
		mux.HandleFunc("GET /auth/negotiate", s.deps.SPNEGO.HandleNegotiate)
	}
	mux.Handle("POST /auth/logout", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleLogout)))
	mux.Handle("GET /api/me", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleMe)))
	mux.Handle("GET /api/settings", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetSettings)))
	mux.Handle("PUT /api/settings/read-only", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleSetReadOnly)))
	mux.Handle("PUT /api/settings/carrier-mode", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleSetCarrierMode)))
	mux.Handle("PUT /api/settings/date-format", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleSetDateFormat)))
	mux.Handle("POST /api/settings/keytab-rotate", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleRotateKeytab)))
	mux.Handle("GET /api/v2/status", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleV2Status)))
	mux.Handle("POST /api/v2/project", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleV2Project)))
	mux.Handle("GET /api/events", s.guard(auth.RoleViewer, s.deps.SSE))

	// Domain REST routes.
	s.registerConsignmentRoutes(mux)
	s.registerPackingOverviewRoutes(mux)
	s.registerCarrierRateRoutes(mux)
	s.registerTrackingExceptionRoutes(mux)
	s.registerHelpRoutes(mux)
	mux.Handle("GET /api/files/{id}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleDownloadStoredFile)))
	s.registerMasterDataRoutes(mux)
	s.registerForwarderRoutes(mux)
	s.registerCustomerMergeRoutes(mux)
	s.registerDirectoryRoutes(mux)
	s.registerOrderRoutes(mux)
	s.registerComplianceRoutes(mux)
	s.registerArchiveRoutes(mux)
	s.registerAddressLookupRoutes(mux)
	s.registerCarrierRoutes(mux)
	s.registerPrefCalcRoutes(mux)
	s.registerMigrateRoutes(mux)
	s.registerSearchRoutes(mux)

	// Embedded SPA & static assets.
	mux.Handle("/", newStaticHandler())

	tlsEnabled := strings.TrimSpace(s.deps.Config.Server.TLSCertFile) != "" &&
		strings.TrimSpace(s.deps.Config.Server.TLSKeyFile) != ""
	return s.recoverMiddleware(s.accessControlMiddleware(securityHeadersMiddleware(tlsEnabled, s.readOnlyMiddleware(mux))))
}

func (s *Server) guard(minRole auth.Role, next http.Handler) http.Handler {
	if s.deps.Sessions == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeJSONError(w, http.StatusServiceUnavailable, "authentication store not configured")
		})
	}
	return auth.RequireRole(s.deps.Sessions, minRole, s.deps.SPNEGO != nil)(next)
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func(ctx context.Context) {
			if rec := recover(); rec != nil {
				s.deps.Logger.ErrorContext(
					ctx,
					"http handler panic recovered",
					"method", r.Method,
					"path", r.URL.Path,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				writeJSONError(w, http.StatusInternalServerError, "internal server error")
			}
		}(r.Context())
		next.ServeHTTP(w, r)
	})
}

func securityHeadersMiddleware(tlsEnabled bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", headerCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if tlsEnabled {
			h.Set("Strict-Transport-Security", headerHSTS)
		}
		next.ServeHTTP(w, r)
	})
}

func isMetadataSyncPath(path string) bool {
	if strings.HasPrefix(path, "/api/tracking-ids/") && strings.HasSuffix(path, "/sync") {
		return true
	}
	if strings.HasPrefix(path, "/api/consignments/") && strings.HasSuffix(path, "/regenerate") {
		return true
	}
	if path == "/api/agents/sync-directory" ||
		path == "/api/customers/merge" ||
		path == "/api/customers/auto-merge" ||
		strings.HasPrefix(path, "/api/customers/merges/") {
		return true
	}
	return strings.HasPrefix(path, "/api/agents/") && strings.HasSuffix(path, "/directory-link")
}

func (s *Server) readOnlyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.readOnly.Load() &&
			strings.HasPrefix(r.URL.Path, "/api/") &&
			!strings.HasPrefix(r.URL.Path, "/api/migrate/") &&
			!isMetadataSyncPath(r.URL.Path) &&
			r.URL.Path != "/api/settings/read-only" &&
			r.URL.Path != "/api/settings/carrier-mode" &&
			r.URL.Path != "/api/settings/date-format" &&
			r.URL.Path != "/api/settings/keytab-rotate" {
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				writeJSONError(w, http.StatusServiceUnavailable, domain.ErrReadOnlyMode.Error())
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		jsonKeyStatus:   "ok",
		jsonKeyReadOnly: s.readOnly.Load(),
	})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	st := db.Ping(r.Context(), s.deps.DB, defaultReadinessTimeout)
	code := http.StatusOK
	if !st.Healthy {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, st)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	id, ok := auth.IdentityFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, auth.ErrUnauthenticated.Error())
		return
	}
	writeJSON(w, http.StatusOK, id)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if s.deps.Sessions != nil {
		tok := s.deps.Sessions.TokenFromRequest(r)
		s.deps.Sessions.Delete(tok)
		s.deps.Sessions.ClearCookie(w)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) excludedCompanies(r *http.Request) []string {
	raw := strings.TrimSpace(r.URL.Query().Get("include_hidden"))
	if raw == "1" || strings.EqualFold(raw, "true") {
		return nil
	}
	return s.deps.Config.Server.HiddenCompanies
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	hidden := s.deps.Config.Server.HiddenCompanies
	if hidden == nil {
		hidden = []string{}
	}
	allowedHosts := s.deps.Config.Server.AllowedHosts
	if allowedHosts == nil {
		allowedHosts = []string{}
	}
	allowedCIDRs := s.deps.Config.Server.AllowedCIDRs
	if allowedCIDRs == nil {
		allowedCIDRs = []string{}
	}
	companyOrigins := map[string]string{}
	if s.deps.MasterData != nil {
		if origins, err := s.deps.MasterData.ListCompanyOrigins(r.Context()); err == nil && origins != nil {
			companyOrigins = origins
		}
	}
	activeMode := s.CarrierMode()
	nativeReady := s.deps.CarrierModeProviders[config.CarrierModeNative] != nil ||
		(s.deps.Config.CarrierBridge.Mode == config.CarrierModeNative && s.deps.CarrierProvider != nil)
	legacyReady := s.deps.CarrierModeProviders[config.CarrierModeSOAP] != nil ||
		s.deps.SOAPAdapter != nil ||
		(s.deps.Config.CarrierBridge.Mode == config.CarrierModeSOAP && s.deps.CarrierProvider != nil)
	writeJSON(w, http.StatusOK, map[string]any{
		jsonKeyReadOnly:      s.readOnly.Load(),
		"hidden_companies":   hidden,
		"company_origins":    companyOrigins,
		"allowed_hosts":      allowedHosts,
		"allowed_cidrs":      allowedCIDRs,
		"dev_mode":           s.deps.Config.Server.DevMode,
		"syslog_enabled":     s.deps.Config.Logging.Syslog.Enabled,
		"oidc_enabled":       s.deps.Config.Auth.OIDC.Enabled,
		"spnego_enabled":     s.deps.Config.Auth.SPNEGO.Enabled,
		"storage_mode":       string(s.deps.Config.Storage.Mode),
		"date_format":        s.DateFormat(),
		"carrier_mode":       carrierModeAPIValue(activeMode),
		"carrier_mode_label": carrierModeLabel(activeMode),
		"carrier_providers": map[string]bool{
			"native_ready": nativeReady,
			"legacy_ready": legacyReady,
		},
		"keytab_rotation": s.keytabRotationSummary(),
		"einvoice":        s.einvoiceSummary(),
	})
}

func (s *Server) keytabRotationSummary() map[string]any {
	kr := s.deps.Config.EffectiveKeytabRotation()
	out := map[string]any{
		"enabled":         kr.Enabled && s.deps.KeytabRotator != nil,
		"configured":      kr.Enabled,
		"principal":       kr.Principal,
		"additional_spns": kr.AdditionalSPNs,
	}
	if s.deps.KeytabRotator == nil {
		return out
	}
	st := s.deps.KeytabRotator.RotationStatus()
	out["enabled"] = st.Enabled
	out["background"] = st.Background
	if st.Principal != "" {
		out["principal"] = st.Principal
	}
	if st.Realm != "" {
		out["realm"] = st.Realm
	}
	out["current_kvno"] = st.CurrentKVNO
	if st.Interval > 0 {
		out["interval"] = st.Interval.String()
	}
	if !st.KeyTimestamp.IsZero() {
		out["key_timestamp"] = st.KeyTimestamp.UTC().Format(time.RFC3339)
		if st.Interval > 0 {
			out["next_rotation_at"] = st.KeyTimestamp.Add(st.Interval).UTC().Format(time.RFC3339)
		}
	}
	if !st.LastRotatedAt.IsZero() {
		out["last_rotated_at"] = st.LastRotatedAt.UTC().Format(time.RFC3339)
	}
	if !st.LastAttemptAt.IsZero() {
		out["last_attempt_at"] = st.LastAttemptAt.UTC().Format(time.RFC3339)
	}
	if st.LastError != nil {
		out["last_error"] = st.LastError.Error()
	}
	return out
}

func (s *Server) handleRotateKeytab(w http.ResponseWriter, r *http.Request) {
	if s.deps.KeytabRotator == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "keytab password rotation is not enabled")
		return
	}
	res, err := s.deps.KeytabRotator.RotatePassword(r.Context())
	if err != nil {
		if s.deps.Audit != nil {
			id, _ := auth.IdentityFromContext(r.Context())
			s.deps.Audit.Record(r.Context(), audit.Event{
				Actor:      actorFromRequest(r),
				Role:       id.Role.String(),
				Action:     "settings.keytab_rotate",
				Resource:   auditResourceServer,
				ResourceID: "keytab",
				Outcome:    audit.OutcomeFailure,
				Detail:     err.Error(),
			})
		}
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	reloadErrMsg := ""
	if s.deps.ReloadKeytab != nil {
		if rErr := s.deps.ReloadKeytab(); rErr != nil {
			reloadErrMsg = rErr.Error()
			s.deps.Logger.WarnContext(r.Context(), "post-rotation SPNEGO acceptor reload failed", "error", reloadErrMsg)
		}
	}
	if s.deps.Audit != nil {
		id, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       id.Role.String(),
			Action:     "settings.keytab_rotate",
			Resource:   auditResourceServer,
			ResourceID: "keytab",
			Outcome:    audit.OutcomeSuccess,
			Detail:     fmt.Sprintf("rotated principal %s@%s kvno %d -> %d via %s", res.Principal, res.Realm, res.PreviousKVNO, res.NewKVNO, res.KPasswdServer),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rotated":         res.Rotated,
		"principal":       res.Principal,
		"realm":           res.Realm,
		"previous_kvno":   res.PreviousKVNO,
		"new_kvno":        res.NewKVNO,
		"rotated_at":      res.RotatedAt.UTC().Format(time.RFC3339),
		"kpasswd_server":  res.KPasswdServer,
		"reload_warning":  reloadErrMsg,
		"keytab_rotation": s.keytabRotationSummary(),
	})
}

type carrierModeSettingRequest struct {
	CarrierMode string `json:"carrier_mode"`
}

func (s *Server) handleSetCarrierMode(w http.ResponseWriter, r *http.Request) {
	var req carrierModeSettingRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	norm, err := normalizeCarrierModeInput(req.CarrierMode)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	prev := s.CarrierMode()
	if err := s.SetCarrierMode(norm); err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		id, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       id.Role.String(),
			Action:     "settings.carrier_mode",
			Resource:   auditResourceServer,
			ResourceID: "carrier_mode",
			Outcome:    audit.OutcomeSuccess,
			Detail:     fmt.Sprintf("carrier dispatch mode changed: %s -> %s", carrierModeAPIValue(prev), carrierModeAPIValue(norm)),
		})
	}
	s.handleGetSettings(w, r)
}

type dateFormatSettingRequest struct {
	DateFormat string `json:"date_format"`
}

func (s *Server) handleSetDateFormat(w http.ResponseWriter, r *http.Request) {
	var req dateFormatSettingRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	norm, err := normalizeDateFormatInput(req.DateFormat)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	prev := s.DateFormat()
	if err := s.SetDateFormat(norm); err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		id, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       id.Role.String(),
			Action:     "settings.date_format",
			Resource:   auditResourceServer,
			ResourceID: "date_format",
			Outcome:    audit.OutcomeSuccess,
			Detail:     fmt.Sprintf("global webgui date format changed: %s -> %s", prev, norm),
		})
	}
	s.handleGetSettings(w, r)
}

type readOnlySettingRequest struct {
	ReadOnly bool `json:"read_only"`
}

func (s *Server) handleSetReadOnly(w http.ResponseWriter, r *http.Request) {
	var req readOnlySettingRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	s.SetReadOnly(req.ReadOnly)
	if s.deps.Audit != nil {
		id, _ := auth.IdentityFromContext(r.Context())
		detail := "read-only mode disabled"
		if req.ReadOnly {
			detail = "read-only mode enabled"
		}
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       id.Role.String(),
			Action:     "settings.read_only",
			Resource:   auditResourceServer,
			ResourceID: jsonKeyReadOnly,
			Outcome:    audit.OutcomeSuccess,
			Detail:     detail,
		})
	}
	s.handleGetSettings(w, r)
}

func (s *Server) handleV2Status(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSON(w, http.StatusOK, v2.ProjectionStats{Ready: false})
		return
	}
	writeJSON(w, http.StatusOK, s.deps.V2Store.Status(r.Context()))
}

func (s *Server) handleV2Project(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Projector == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "v2 database projector is not configured")
		return
	}
	stats, err := s.deps.V2Projector.Project(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %w", domain.ErrValidation, err)
	}
	var trailing struct{}
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: unexpected trailing data after json body", domain.ErrValidation)
	}
	return nil
}

func actorFromRequest(r *http.Request) string {
	if id, ok := auth.IdentityFromContext(r.Context()); ok {
		return id.ActorLabel()
	}
	return "unknown"
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, `{"error":"encode response failed"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writePDF(w http.ResponseWriter, filename string, pdfBytes []byte) {
	safeName := strings.ReplaceAll(textutil.SingleLineUTF8(filename, maxPDFFilenameRunes), `"`, "")
	if safeName == "" {
		safeName = "document.pdf"
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="`+safeName+`"`)
	_, _ = w.Write(pdfBytes) //nolint:gosec // G705: binary PDF response with Content-Type: application/pdf and nosniff
}

func writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, domain.ErrConflict):
		writeJSONError(w, http.StatusConflict, err.Error())
	case errors.Is(err, domain.ErrValidation), errors.Is(err, domain.ErrInvalidStateTransition), errors.Is(err, domain.ErrInvalidDecimal):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrReadOnlyMode), errors.Is(err, carrierbridge.ErrShuttingDown):
		writeJSONError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, carrierbridge.ErrQueueFull), errors.Is(err, carrierbridge.ErrRateLimited):
		writeJSONError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, migrate.ErrUnknownTable), errors.Is(err, carrierbridge.ErrPathEscape), errors.Is(err, reports.ErrUnknownDocument):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, "internal server error")
	}
}
