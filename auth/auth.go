// Package auth implements Entra ID OIDC (Authorization Code + PKCE), Kerberos
// HTTP Negotiate (SPNEGO/GSSAPI), bounded server-side sessions with CSRF
// protection, and RBAC middleware for okuri. No local password auth exists.
package auth

import (
	"context"
	"crypto/subtle"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/internal/textutil"
)

// Error is a constant sentinel error type compatible with gochecknoglobals.
type Error string

// Error implements the error interface.
func (e Error) Error() string {
	return string(e)
}

const (
	// ErrUnauthenticated indicates the request carries no valid session.
	ErrUnauthenticated Error = "authentication required"
	// ErrForbidden indicates the authenticated user lacks the required role.
	ErrForbidden Error = "insufficient permissions"
	// ErrInvalidToken indicates a malformed, expired, or unverified auth token.
	ErrInvalidToken Error = "invalid authentication token"
	// ErrSessionExpired indicates a previously valid session has expired.
	ErrSessionExpired Error = "session expired"
	// ErrCSRFMismatch indicates a state-changing request failed CSRF verification.
	ErrCSRFMismatch Error = "csrf token mismatch"

	// CSRFHeaderName is the HTTP request header carrying the per-session CSRF token.
	CSRFHeaderName = "X-CSRF-Token"

	maxActorLen = 128
)

// Role identifies the authorization tier granted to an okuri user.
type Role uint8

const (
	// RoleNone grants no access.
	RoleNone Role = iota
	// RoleViewer grants read-only access to consignments, master data, BOMs, reports, and audit logs.
	RoleViewer
	// RoleOperator grants operational dispatch writes (consignments, packing, labels, daily closing, printing).
	RoleOperator
	// RoleAdmin grants full administrative control (master data, routing/costs, migration/cutover, jobs).
	RoleAdmin
)

// String returns the canonical lowercase role name.
func (r Role) String() string {
	switch r {
	case RoleNone:
		return "none"
	case RoleViewer:
		return "viewer"
	case RoleOperator:
		return "operator"
	case RoleAdmin:
		return "admin"
	default:
		return "unknown"
	}
}

// Satisfies reports whether r meets or exceeds required.
func (r Role) Satisfies(required Role) bool {
	if required == RoleNone {
		return true
	}
	return r >= required
}

// ResolveRole maps a user's group/role claims to the highest matching [Role].
func ResolveRole(claims, viewerGroups, operatorGroups, adminGroups []string) Role {
	if hasAnyMatch(claims, adminGroups) {
		return RoleAdmin
	}
	if hasAnyMatch(claims, operatorGroups) {
		return RoleOperator
	}
	if hasAnyMatch(claims, viewerGroups) {
		return RoleViewer
	}
	return RoleNone
}

func hasAnyMatch(claims, allowed []string) bool {
	for _, c := range claims {
		trimmed := strings.TrimSpace(c)
		if trimmed == "" {
			continue
		}
		if slices.ContainsFunc(allowed, func(a string) bool {
			return strings.EqualFold(trimmed, strings.TrimSpace(a))
		}) {
			return true
		}
	}
	return false
}

// Identity holds the verified user identity bound to a server-side session.
type Identity struct {
	Subject     string    `json:"subject"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name,omitempty"`
	Email       string    `json:"email,omitempty"`
	Role        Role      `json:"-"`
	RoleName    string    `json:"role"`
	Provider    string    `json:"provider"`
	CSRFToken   string    `json:"csrf_token,omitempty"`
	IssuedAt    time.Time `json:"issued_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// ActorLabel returns a sanitized, UTF-8-safe single-line actor label suitable for audit attribution.
func (id Identity) ActorLabel() string {
	user := strings.TrimSpace(id.Username)
	if user == "" {
		user = strings.TrimSpace(id.Subject)
	}
	if user == "" {
		user = "unknown"
	}
	raw := user
	if prov := strings.TrimSpace(id.Provider); prov != "" {
		raw = user + " (" + prov + ")"
	}
	return textutil.SingleLineUTF8(raw, maxActorLen)
}

type identityCtxKey struct{}

// WithIdentity attaches id to ctx for downstream HTTP handlers.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, identityCtxKey{}, id)
}

// IdentityFromContext extracts the authenticated [Identity] stored by auth middleware.
func IdentityFromContext(ctx context.Context) (Identity, bool) {
	if ctx == nil {
		return Identity{}, false
	}
	id, ok := ctx.Value(identityCtxKey{}).(Identity)
	return id, ok
}

// RequireRole returns HTTP middleware enforcing an authenticated session,
// minimum RBAC role, and CSRF header verification on state-changing HTTP methods.
func RequireRole(store *SessionStore, minRole Role, spnegoEnabled bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if store == nil {
				setNoStoreHeaders(w)
				http.Error(w, "session store unavailable", http.StatusInternalServerError)
				return
			}
			tok := store.TokenFromRequest(r)
			id, ok := store.Lookup(tok)
			if !ok {
				writeUnauthenticatedResponse(w, r, spnegoEnabled)
				return
			}
			if !id.Role.Satisfies(minRole) {
				setNoStoreHeaders(w)
				http.Error(w, ErrForbidden.Error(), http.StatusForbidden)
				return
			}
			if isStateChangingMethod(r.Method) && !checkMutationCSRF(id.CSRFToken, r) {
				setNoStoreHeaders(w)
				http.Error(w, ErrCSRFMismatch.Error(), http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithIdentity(r.Context(), id)))
		})
	}
}

func writeUnauthenticatedResponse(w http.ResponseWriter, r *http.Request, spnegoEnabled bool) {
	setNoStoreHeaders(w)
	if isBrowserNavigation(r) {
		target := "/"
		if next := sanitizeReturnTo(r.URL.RequestURI()); next != "/" {
			target = "/?next=" + url.QueryEscape(next)
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	if spnegoEnabled {
		w.Header().Set("WWW-Authenticate", "Negotiate")
	}
	http.Error(w, ErrUnauthenticated.Error(), http.StatusUnauthorized)
}

func isBrowserNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if r.URL.Path == "/api/me" {
		return false
	}
	mode := strings.TrimSpace(r.Header.Get("Sec-Fetch-Mode"))
	if mode != "" {
		return strings.EqualFold(mode, "navigate")
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	return strings.Contains(accept, "text/html") && !strings.Contains(accept, "application/json")
}

func checkMutationCSRF(expectedToken string, r *http.Request) bool {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return false
	}
	if !isOriginAllowed(r) {
		return false
	}
	return csrfMatches(expectedToken, r.Header.Get(CSRFHeaderName))
}

func isOriginAllowed(r *http.Request) bool {
	rawOrigin := strings.TrimSpace(r.Header.Get("Origin"))
	if rawOrigin == "" {
		return true
	}
	u, err := url.Parse(rawOrigin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, strings.TrimSpace(r.Host))
}

func csrfMatches(expected, presented string) bool {
	trimmed := strings.TrimSpace(presented)
	if expected == "" || trimmed == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(trimmed)) == 1
}

func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func isStateChangingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}
