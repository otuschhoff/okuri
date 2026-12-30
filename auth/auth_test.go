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
