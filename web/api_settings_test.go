package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	adkrb "github.com/otuschhoff/adkit/kerberos"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/store"
)

func newSettingsTestServer(t *testing.T, readOnly bool) (http.Handler, *auth.SessionStore) {
	t.Helper()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "settings.db")})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if initErr := store.InitSQLiteSchema(ctx, h); initErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", initErr)
	}
	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout: 30 * time.Minute,
		MaxLifetime: time.Hour,
		MaxSessions: 10,
	})
	srv := NewServer(Dependencies{
		Config: config.Config{
			Server:        config.ServerConfig{ReadOnly: readOnly},
			CarrierBridge: config.CarrierBridgeConfig{Mode: config.CarrierModeDisabled},
		},
		DB:       h,
		Sessions: sessions,
	})
	return srv.Handler(), sessions
}

func makeSessionAuth(t *testing.T, sessions *auth.SessionStore, role auth.Role) (*http.Cookie, string) {
	t.Helper()
	tok, ident, err := sessions.Create(auth.Identity{
		Subject:  "sub-" + role.String(),
		Username: role.String(),
		Role:     role,
		Provider: "spnego",
	})
	if err != nil {
		t.Fatalf("create session (%s): %v", role, err)
	}
	cookie := &http.Cookie{Name: "okuri_session", Value: tok, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	return cookie, ident.CSRFToken
}

func putCarrierMode(handler http.Handler, cookie *http.Cookie, csrf, mode string) *httptest.ResponseRecorder {
	body := bytes.NewBufferString(`{"carrier_mode":"` + mode + `"}`)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPut, "/api/settings/carrier-mode", body)
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestSettingsCarrierMode_RBACAndSwitching(t *testing.T) {
	t.Parallel()
	handler, sessions := newSettingsTestServer(t, true)

	// Unauthenticated rejected with 401.
	if rec := putCarrierMode(handler, nil, "", "normal"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated PUT /api/settings/carrier-mode = %d, want 401", rec.Code)
	}

	// Viewer and operator rejected with 403.
	for _, role := range []auth.Role{auth.RoleViewer, auth.RoleOperator} {
		c, csrf := makeSessionAuth(t, sessions, role)
		if rec := putCarrierMode(handler, c, csrf, "normal"); rec.Code != http.StatusForbidden {
			t.Errorf("%s PUT /api/settings/carrier-mode = %d, want 403", role, rec.Code)
		}
	}

	// Admin can switch modes even while read_only is enabled.
	adminCookie, adminCSRF := makeSessionAuth(t, sessions, auth.RoleAdmin)
	for _, tc := range []struct {
		input     string
		wantMode  string
		wantLabel string
	}{
		{input: "normal", wantMode: "native", wantLabel: "Normal (Direct Carrier APIs)"},
		{input: "legacy", wantMode: "soap", wantLabel: "Legacy (SOAP Middleware)"},
		{input: "disabled", wantMode: "disabled", wantLabel: "Disabled"},
	} {
		rec := putCarrierMode(handler, adminCookie, adminCSRF, tc.input)
		if rec.Code != http.StatusOK {
			t.Fatalf("admin PUT carrier_mode=%q -> %d: %s", tc.input, rec.Code, rec.Body.String())
		}
		var resp struct {
			CarrierMode      string `json:"carrier_mode"`
			CarrierModeLabel string `json:"carrier_mode_label"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if resp.CarrierMode != tc.wantMode || resp.CarrierModeLabel != tc.wantLabel {
			t.Errorf("carrier_mode=%q -> got (%q, %q), want (%q, %q)", tc.input, resp.CarrierMode, resp.CarrierModeLabel, tc.wantMode, tc.wantLabel)
		}
	}

	// Unsupported mode rejected with 400.
	if rec := putCarrierMode(handler, adminCookie, adminCSRF, "bogus"); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid carrier_mode status = %d, want 400", rec.Code)
	}
}

func putDateFormat(handler http.Handler, cookie *http.Cookie, csrf, fmtCode string) *httptest.ResponseRecorder {
	body := bytes.NewBufferString(`{"date_format":"` + fmtCode + `"}`)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPut, "/api/settings/date-format", body)
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestSettingsDateFormat_RBACAndPresets(t *testing.T) {
	t.Parallel()
	handler, sessions := newSettingsTestServer(t, true)

	if rec := putDateFormat(handler, nil, "", "de"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated PUT /api/settings/date-format = %d, want 401", rec.Code)
	}
	for _, role := range []auth.Role{auth.RoleViewer, auth.RoleOperator} {
		c, csrf := makeSessionAuth(t, sessions, role)
		if rec := putDateFormat(handler, c, csrf, "de"); rec.Code != http.StatusForbidden {
			t.Errorf("%s PUT /api/settings/date-format = %d, want 403", role, rec.Code)
		}
	}

	adminCookie, adminCSRF := makeSessionAuth(t, sessions, auth.RoleAdmin)
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"de", "de"},
		{"us", "us"},
		{"locale", "locale"},
		{"iso", "iso"},
	} {
		rec := putDateFormat(handler, adminCookie, adminCSRF, tc.in)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT date_format=%q -> %d: %s", tc.in, rec.Code, rec.Body.String())
		}
		var resp struct {
			DateFormat string `json:"date_format"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.DateFormat != tc.want {
			t.Errorf("PUT date_format=%q -> %+v err=%v, want %q", tc.in, resp, err, tc.want)
		}
	}

	if rec := putDateFormat(handler, adminCookie, adminCSRF, "invalid"); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid date_format status = %d, want 400", rec.Code)
	}
}

type stubKeytabRotator struct {
	status adkrb.RotationStatus
	result adkrb.RotationResult
	err    error
	calls  int
}

func (s *stubKeytabRotator) StartPasswordRotation() error { return nil }

func (s *stubKeytabRotator) RotatePassword(_ context.Context) (adkrb.RotationResult, error) {
	s.calls++
	if s.err != nil {
		return adkrb.RotationResult{}, s.err
	}
	s.status.CurrentKVNO = s.result.NewKVNO
	s.status.LastRotatedAt = s.result.RotatedAt
	return s.result, nil
}

func (s *stubKeytabRotator) RotatePasswordIfDue(ctx context.Context) (adkrb.RotationResult, error) {
	return s.RotatePassword(ctx)
}

func (s *stubKeytabRotator) RotationStatus() adkrb.RotationStatus { return s.status }

func (s *stubKeytabRotator) Close(_ context.Context) error { return nil }

func postKeytabRotate(handler http.Handler, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/settings/keytab-rotate", http.NoBody)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestSettingsKeytabRotate_RBACReadOnlyExemptionAndReload(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "kt-settings.db")})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if initErr := store.InitSQLiteSchema(ctx, h); initErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", initErr)
	}
	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout: 30 * time.Minute,
		MaxLifetime: time.Hour,
		MaxSessions: 10,
	})
	rotator := &stubKeytabRotator{
		status: adkrb.RotationStatus{
			Enabled:      true,
			Background:   true,
			Interval:     30 * 24 * time.Hour,
			Principal:    "svc_okuri",
			Realm:        "EXAMPLE.INTERNAL",
			CurrentKVNO:  7,
			KeyTimestamp: time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC),
		},
		result: adkrb.RotationResult{ //nolint:gosec // test KDC host:port in KPasswdServer is not a credential.
			Principal:     "svc_okuri",
			Realm:         "EXAMPLE.INTERNAL",
			PreviousKVNO:  7,
			NewKVNO:       8,
			RotatedAt:     time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC),
			KPasswdServer: "dc01.example.internal:464",
			Rotated:       true,
		},
	}
	reloaded := false
	srv := NewServer(Dependencies{
		Config: config.Config{
			Server: config.ServerConfig{ReadOnly: true},
			Auth: config.AuthConfig{
				KeytabRotation: config.KeytabRotationConfig{
					Enabled:   true,
					Principal: "svc_okuri",
				},
			},
		},
		DB:            h,
		Sessions:      sessions,
		KeytabRotator: rotator,
		ReloadKeytab: func() error {
			reloaded = true
			return nil
		},
	})
	handler := srv.Handler()

	// Unauthenticated rejected with 401; viewer & operator rejected with 403.
	if rec := postKeytabRotate(handler, nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated keytab-rotate = %d, want 401", rec.Code)
	}
	for _, role := range []auth.Role{auth.RoleViewer, auth.RoleOperator} {
		c, csrf := makeSessionAuth(t, sessions, role)
		if rec := postKeytabRotate(handler, c, csrf); rec.Code != http.StatusForbidden {
			t.Errorf("%s keytab-rotate = %d, want 403", role, rec.Code)
		}
	}

	// Admin succeeds even in read-only mode and triggers verifier Reload().
	adminCookie, adminCSRF := makeSessionAuth(t, sessions, auth.RoleAdmin)
	rec := postKeytabRotate(handler, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin POST /api/settings/keytab-rotate = %d: %s", rec.Code, rec.Body.String())
	}
	if !reloaded || rotator.calls != 1 {
		t.Errorf("expected reload=true & calls=1, got reload=%v calls=%d", reloaded, rotator.calls)
	}
	var resp struct {
		Rotated      bool   `json:"rotated"`
		PreviousKVNO uint32 `json:"previous_kvno"`
		NewKVNO      uint32 `json:"new_kvno"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.Rotated || resp.PreviousKVNO != 7 || resp.NewKVNO != 8 {
		t.Errorf("unexpected rotation response: %+v err=%v", resp, err)
	}
}
