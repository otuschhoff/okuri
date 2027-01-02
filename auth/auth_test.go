package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/auth"
)

func TestRoleResolutionAndActorLabel(t *testing.T) {
	t.Parallel()

	role := auth.ResolveRole(
		[]string{"grp-viewer", "GRP-ADMIN"},
		[]string{"grp-viewer"},
		[]string{"grp-operator"},
		[]string{"grp-admin"},
	)
	if role != auth.RoleAdmin || role.String() != "admin" {
		t.Fatalf("ResolveRole = %v, want admin", role)
	}
	if !auth.RoleOperator.Satisfies(auth.RoleViewer) || auth.RoleViewer.Satisfies(auth.RoleOperator) {
		t.Fatal("role hierarchy check failed")
	}

	id := auth.Identity{Username: "alice\r\n@example.com", Provider: "oidc"}
	if got := id.ActorLabel(); strings.ContainsAny(got, "\r\n\x00") || !strings.Contains(got, "(oidc)") {
		t.Fatalf("unexpected ActorLabel: %q", got)
	}
}

func TestSessionStoreExpiryAndLRUEviction(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC)
	store := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout: 10 * time.Minute,
		MaxLifetime: 30 * time.Minute,
		MaxSessions: 2,
		Now:         func() time.Time { return now },
	})

	tok1, id1, err := store.Create(auth.Identity{Username: "u1", Role: auth.RoleViewer})
	if err != nil || id1.CSRFToken == "" {
		t.Fatalf("Create u1: %v", err)
	}
	tok2, _, err := store.Create(auth.Identity{Username: "u2", Role: auth.RoleOperator})
	if err != nil {
		t.Fatalf("Create u2: %v", err)
	}

	// Touch tok1 so tok2 becomes LRU.
	now = now.Add(2 * time.Minute)
	if _, ok := store.Lookup(tok1); !ok {
		t.Fatal("expected tok1 active")
	}

	// Creating tok3 must evict tok2 (LRU).
	tok3, _, err := store.Create(auth.Identity{Username: "u3", Role: auth.RoleAdmin})
	if err != nil {
		t.Fatalf("Create u3: %v", err)
	}
	if _, ok := store.Lookup(tok2); ok {
		t.Fatal("expected tok2 evicted as LRU")
	}
	if _, ok := store.Lookup(tok1); !ok {
		t.Fatal("expected tok1 retained")
	}
	if _, ok := store.Lookup(tok3); !ok {
		t.Fatal("expected tok3 active")
	}

	// Advance past idle timeout -> tok1 expires.
	now = now.Add(11 * time.Minute)
	if _, ok := store.Lookup(tok1); ok {
		t.Fatal("expected tok1 expired after idle timeout")
	}
}

func TestRequireRoleMiddlewareAndCSRF(t *testing.T) {
	t.Parallel()

	store := auth.NewSessionStore(auth.SessionStoreOptions{SecureCookie: false})
	tok, id, err := store.Create(auth.Identity{Username: "op@example.com", Role: auth.RoleOperator, Provider: "oidc"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	protected := auth.RequireRole(store, auth.RoleOperator, true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := auth.IdentityFromContext(r.Context())
		if !ok || got.Username != "op@example.com" {
			t.Errorf("missing identity in context")
		}
		w.WriteHeader(http.StatusOK)
	}))

	ctx := context.Background()

	// 1. Unauthenticated -> 401 + WWW-Authenticate: Negotiate.
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/consignments", nil))
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Negotiate" {
		t.Fatalf("unauth: code=%d header=%q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}

	newAuthReq := func(method, target string) *http.Request {
		req := httptest.NewRequestWithContext(ctx, method, target, nil)
		req.AddCookie(&http.Cookie{
			Name:     "okuri_session",
			Value:    tok,
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
		})
		return req
	}

	// 2. Authenticated GET -> 200.
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, newAuthReq(http.MethodGet, "/api/consignments"))
	if rec.Code != http.StatusOK {
		t.Fatalf("valid GET code=%d, want 200", rec.Code)
	}

	// 3. Authenticated POST without CSRF -> 403.
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, newAuthReq(http.MethodPost, "/api/consignments"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST without CSRF code=%d, want 403", rec.Code)
	}

	// 4. Authenticated POST with valid CSRF -> 200.
	rec = httptest.NewRecorder()
	req := newAuthReq(http.MethodPost, "/api/consignments")
	req.Header.Set(auth.CSRFHeaderName, id.CSRFToken)
	protected.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST with CSRF code=%d, want 200", rec.Code)
	}

	// 5. Operator hitting Admin endpoint -> 403.
	adminOnly := auth.RequireRole(store, auth.RoleAdmin, false)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec = httptest.NewRecorder()
	adminOnly.ServeHTTP(rec, newAuthReq(http.MethodGet, "/api/admin"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("insufficient role code=%d, want 403", rec.Code)
	}
}

func TestRequireRoleRedirectsBrowserNavigationToLogin(t *testing.T) {
	t.Parallel()

	store := auth.NewSessionStore(auth.SessionStoreOptions{SecureCookie: false})
	guarded := auth.RequireRole(store, auth.RoleViewer, true)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	cases := []struct {
		name         string
		method       string
		target       string
		secFetchMode string
		accept       string
		wantCode     int
		wantLocation string
	}{
		{
			name:         "browser Sec-Fetch-Mode navigate redirects to login with next",
			method:       http.MethodGet,
			target:       "/api/consignments/3014/pdf/delivery_note",
			secFetchMode: "navigate",
			accept:       "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
			wantCode:     http.StatusFound,
			wantLocation: "/?next=%2Fapi%2Fconsignments%2F3014%2Fpdf%2Fdelivery_note",
		},
		{
			name:         "browser navigate preserves query parameters",
			method:       http.MethodGet,
			target:       "/api/consignments/3014/pdf/delivery_note?profile=preview",
			secFetchMode: "navigate",
			accept:       "application/pdf,*/*",
			wantCode:     http.StatusFound,
			wantLocation: "/?next=%2Fapi%2Fconsignments%2F3014%2Fpdf%2Fdelivery_note%3Fprofile%3Dpreview",
		},
		{
			name:         "legacy browser Accept text/html without Sec-Fetch-Mode redirects",
			method:       http.MethodGet,
			target:       "/api/consignments/3014/pdf/delivery_note",
			accept:       "text/html,application/xhtml+xml,*/*;q=0.8",
			wantCode:     http.StatusFound,
			wantLocation: "/?next=%2Fapi%2Fconsignments%2F3014%2Fpdf%2Fdelivery_note",
		},
		{
			name:         "SPA fetch cors returns 401 JSON-compatible status",
			method:       http.MethodGet,
			target:       "/api/consignments/3014/pdf/delivery_note",
			secFetchMode: "cors",
			accept:       "application/json",
			wantCode:     http.StatusUnauthorized,
		},
		{
			name:     "curl wildcard Accept returns 401",
			method:   http.MethodGet,
			target:   "/api/consignments/3014/pdf/delivery_note",
			accept:   "*/*",
			wantCode: http.StatusUnauthorized,
		},
		{
			name:         "/api/me probe never redirects even with navigate header",
			method:       http.MethodGet,
			target:       "/api/me",
			secFetchMode: "navigate",
			accept:       "text/html",
			wantCode:     http.StatusUnauthorized,
		},
		{
			name:         "POST request never redirects",
			method:       http.MethodPost,
			target:       "/api/consignments/3014/pdf/commercial_invoice/regenerate",
			secFetchMode: "navigate",
			accept:       "text/html",
			wantCode:     http.StatusUnauthorized,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequestWithContext(context.Background(), tc.method, tc.target, nil)
			if tc.secFetchMode != "" {
				req.Header.Set("Sec-Fetch-Mode", tc.secFetchMode)
			}
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			rec := httptest.NewRecorder()
			guarded.ServeHTTP(rec, req)
			assertAuthNavigationResponse(t, rec, tc.wantCode, tc.wantLocation)
		})
	}
}

func assertAuthNavigationResponse(t *testing.T, rec *httptest.ResponseRecorder, wantCode int, wantLocation string) {
	t.Helper()
	if rec.Code != wantCode {
		t.Fatalf("status=%d, want %d (location=%q)", rec.Code, wantCode, rec.Header().Get("Location"))
	}
	gotLoc := rec.Header().Get("Location")
	if gotLoc != wantLocation {
		t.Fatalf("Location=%q, want %q", gotLoc, wantLocation)
	}
	if wantLocation != "" && rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", rec.Header().Get("Cache-Control"))
	}
}
