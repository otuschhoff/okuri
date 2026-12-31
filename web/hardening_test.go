package web

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/config"
)

func TestSetReadOnlyAuditRoleAndConfigDefault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var auditBuf bytes.Buffer
	audLogger := audit.NewLogger(slog.New(slog.NewJSONHandler(&auditBuf, nil)))
	sessions := auth.NewSessionStore(auth.SessionStoreOptions{SecureCookie: false})
	tok, adminID, err := sessions.Create(auth.Identity{
		Subject:  "admin-1",
		Username: "admin@corp.example.com",
		Role:     auth.RoleAdmin,
		RoleName: auth.RoleAdmin.String(),
		Provider: "oidc",
	})
	if err != nil {
		t.Fatalf("create admin session: %v", err)
	}
	cookieRec := httptest.NewRecorder()
	sessions.SetCookie(cookieRec, tok)
	sessCookie := cookieRec.Result().Cookies()[0]

	cfg := config.Config{
		Server: config.ServerConfig{
			ReadOnly:    true,
			TLSCertFile: "/etc/okuri/server.crt",
			TLSKeyFile:  "/etc/okuri/server.key",
		},
	}

	srv := NewServer(Dependencies{
		Config:   cfg,
		Sessions: sessions,
		Audit:    audLogger,
	})
	if !srv.IsReadOnly() {
		t.Fatalf("expected server.read_only=true to start Server in read-only mode")
	}

	// Verify HSTS header is present when TLS cert/key are configured.
	hRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(hRec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/healthz", http.NoBody))
	if hRec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatalf("expected Strict-Transport-Security header when TLS configured")
	}

	// Toggle read-only off via PUT /api/settings/read-only and verify audit logs "admin" (not "\x03").
	req := httptest.NewRequestWithContext(ctx, http.MethodPut, "https://okuri.corp.example.com/api/settings/read-only", strings.NewReader(`{"read_only":false}`))
	req.AddCookie(sessCookie)
	req.Header.Set(auth.CSRFHeaderName, adminID.CSRFToken)
	req.Header.Set("Origin", "https://okuri.corp.example.com")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || srv.IsReadOnly() {
		t.Fatalf("PUT /api/settings/read-only got %d readOnly=%v (%s)", rec.Code, srv.IsReadOnly(), rec.Body.String())
	}
	if !strings.Contains(auditBuf.String(), `"role":"admin"`) {
		t.Fatalf("expected audit log to record role=admin, got %s", auditBuf.String())
	}

	// Trailing JSON garbage must be rejected with 400.
	badReq := httptest.NewRequestWithContext(ctx, http.MethodPut, "https://okuri.corp.example.com/api/settings/read-only", strings.NewReader(`{"read_only":true}{"extra":1}`))
	badReq.AddCookie(sessCookie)
	badReq.Header.Set(auth.CSRFHeaderName, adminID.CSRFToken)
	badRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("trailing JSON got %d, want 400", badRec.Code)
	}

	// Cross-site Origin must be rejected with 403 even with valid CSRF token.
	csrfReq := httptest.NewRequestWithContext(ctx, http.MethodPut, "https://okuri.corp.example.com/api/settings/read-only", strings.NewReader(`{"read_only":true}`))
	csrfReq.AddCookie(sessCookie)
	csrfReq.Header.Set(auth.CSRFHeaderName, adminID.CSRFToken)
	csrfReq.Header.Set("Origin", "https://evil.example.net")
	csrfRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("mismatched Origin got %d, want 403", csrfRec.Code)
	}
}

func TestWritePDFSanitizesFilenameAnd500HidesInternalError(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	writePDF(rec, "note\r\nX-Injected: 1\".pdf", []byte("%PDF-1.4"))
	disp := rec.Header().Get("Content-Disposition")
	if strings.ContainsAny(disp, "\r\n") || strings.Count(disp, `"`) != 2 {
		t.Fatalf("unsafe Content-Disposition header: %q", disp)
	}

	errRec := httptest.NewRecorder()
	writeDomainError(errRec, errors.New("sql: secret table column failure"))
	if errRec.Code != http.StatusInternalServerError || strings.Contains(errRec.Body.String(), "secret table") {
		t.Fatalf("500 response leaked internal error: code=%d body=%s", errRec.Code, errRec.Body.String())
	}
}
