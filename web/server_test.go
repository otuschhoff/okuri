package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/migrate"
	"github.com/otuschhoff/okuri/store"
	"github.com/otuschhoff/okuri/web"
)

type testEnv struct {
	srv      *web.Server
	sessions *auth.SessionStore
	dbHandle *db.Handle
	sse      *web.SSEHub
}

func newTestEnv(ctx context.Context, t *testing.T) *testEnv {
	t.Helper()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{
		Path:         filepath.Join(t.TempDir(), "okuri-web.db"),
		MaxReadConns: 4,
		BusyTimeout:  2 * time.Second,
	})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if schemaErr := store.InitSQLiteSchema(ctx, h); schemaErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", schemaErr)
	}

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{SecureCookie: false})
	sse := web.NewSSEHub(4, 2)
	srv := web.NewServer(web.Dependencies{
		DB:       h,
		Sessions: sessions,
		SSE:      sse,
	})
	return &testEnv{srv: srv, sessions: sessions, dbHandle: h, sse: sse}
}

func (e *testEnv) mintUser(t *testing.T, username string, role auth.Role) (string, string) {
	t.Helper()
	tok, id, err := e.sessions.Create(auth.Identity{
		Username: username,
		Role:     role,
		Provider: "oidc",
	})
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	return tok, id.CSRFToken
}

func (e *testEnv) doReq(ctx context.Context, t *testing.T, method, path, tok, csrf string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rBody *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		rBody = bytes.NewReader(raw)
	} else {
		rBody = bytes.NewReader(nil)
	}
	req := httptest.NewRequestWithContext(ctx, method, path, rBody)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.AddCookie(&http.Cookie{
			Name:     "okuri_session",
			Value:    tok,
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
		})
	}
	if csrf != "" {
		req.Header.Set(auth.CSRFHeaderName, csrf)
	}
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestHealthSecurityHeadersRBACAndCSRF(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := newTestEnv(ctx, t)

	// Health & readiness probes + security headers.
	rec := env.doReq(ctx, t, http.MethodGet, "/healthz", "", "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("healthz code=%d headers=%v", rec.Code, rec.Header())
	}
	if rRec := env.doReq(ctx, t, http.MethodGet, "/readyz", "", "", nil); rRec.Code != http.StatusOK {
		t.Fatalf("readyz code=%d body=%s", rRec.Code, rRec.Body.String())
	}

	// SPA fallback serves index.html.
	if spaRec := env.doReq(ctx, t, http.MethodGet, "/consignments/123", "", "", nil); spaRec.Code != http.StatusOK || !strings.Contains(spaRec.Body.String(), "okuri") {
		t.Fatalf("spa fallback code=%d", spaRec.Code)
	}

	// Unauthenticated API -> 401.
	if uRec := env.doReq(ctx, t, http.MethodGet, "/api/consignments", "", "", nil); uRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth code=%d, want 401", uRec.Code)
	}

	viewerTok, viewerCSRF := env.mintUser(t, "viewer@example.com", auth.RoleViewer)
	opTok, _ := env.mintUser(t, "op@example.com", auth.RoleOperator)

	// Viewer can GET /api/me but cannot POST /api/consignments (403).
	if mRec := env.doReq(ctx, t, http.MethodGet, "/api/me", viewerTok, "", nil); mRec.Code != http.StatusOK {
		t.Fatalf("/api/me code=%d, want 200", mRec.Code)
	}
	if fRec := env.doReq(ctx, t, http.MethodPost, "/api/consignments", viewerTok, viewerCSRF, map[string]any{}); fRec.Code != http.StatusForbidden {
		t.Fatalf("viewer POST code=%d, want 403", fRec.Code)
	}

	// Operator POST without CSRF -> 403.
	if cRec := env.doReq(ctx, t, http.MethodPost, "/api/consignments", opTok, "", map[string]any{}); cRec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF code=%d, want 403", cRec.Code)
	}
}

func TestConsignmentRESTLifecycleConflictDrainAndPDF(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := newTestEnv(ctx, t)
	opTok, opCSRF := env.mintUser(t, "op@example.com", auth.RoleOperator)

	// 1. Create consignment.
	cRec := env.doReq(ctx, t, http.MethodPost, "/api/consignments", opTok, opCSRF, domain.Consignment{
		Company:            "001",
		ConsignmentNumber:  3001,
		ConsignmentDate:    time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC),
		DestinationCountry: "DE",
	})
	if cRec.Code != http.StatusCreated {
		t.Fatalf("create consignment code=%d body=%s", cRec.Code, cRec.Body.String())
	}
	var created domain.Consignment
	if err := json.Unmarshal(cRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created: %v", err)
	}
	idStr := strconv.Itoa(created.ID)

	// 2. Transition Open -> Ready.
	tRec := env.doReq(ctx, t, http.MethodPost, "/api/consignments/"+idStr+"/transition", opTok, opCSRF, map[string]any{
		"next_state":      domain.StateReady,
		"row_version_hex": created.Audit.RowVersion.Hex(),
		"reason":          "packed",
	})
	if tRec.Code != http.StatusOK {
		t.Fatalf("transition code=%d body=%s", tRec.Code, tRec.Body.String())
	}

	// 3. Stale xRowVersion -> 409 Conflict.
	staleRec := env.doReq(ctx, t, http.MethodPost, "/api/consignments/"+idStr+"/transition", opTok, opCSRF, map[string]any{
		"next_state":      domain.StateCancelled,
		"row_version_hex": created.Audit.RowVersion.Hex(),
	})
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("stale transition code=%d, want 409", staleRec.Code)
	}

	// 4. PDF rendering & XLSX export.
	pdfRec := env.doReq(ctx, t, http.MethodGet, "/api/consignments/"+idStr+"/pdf/delivery_note", opTok, "", nil)
	if pdfRec.Code != http.StatusOK || !bytes.HasPrefix(pdfRec.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("pdf code=%d len=%d", pdfRec.Code, pdfRec.Body.Len())
	}
	xlsxRec := env.doReq(ctx, t, http.MethodGet, "/api/consignments/export.xlsx?company=001", opTok, "", nil)
	if xlsxRec.Code != http.StatusOK || xlsxRec.Body.Len() == 0 {
		t.Fatalf("xlsx code=%d len=%d", xlsxRec.Code, xlsxRec.Body.Len())
	}

	// 5. Read-only drain rejects mutations with 503 while allowing GETs.
	env.srv.SetReadOnly(true)
	if roPost := env.doReq(ctx, t, http.MethodPost, "/api/consignments", opTok, opCSRF, map[string]any{}); roPost.Code != http.StatusServiceUnavailable {
		t.Fatalf("read-only POST code=%d, want 503", roPost.Code)
	}
	if roGet := env.doReq(ctx, t, http.MethodGet, "/api/consignments", opTok, "", nil); roGet.Code != http.StatusOK {
		t.Fatalf("read-only GET code=%d, want 200", roGet.Code)
	}
	env.srv.SetReadOnly(false)
}

func TestSSEHubNonBlockingSlowConsumerAndMigrateAPI(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	sse := web.NewSSEHub(2, 1)
	ch, ok := sse.Subscribe()
	if !ok {
		t.Fatal("expected subscribe to succeed")
	}
	defer sse.Unsubscribe(ch)

	// Buffer size is 1; publishing 3 events must never block and must record 2 drops.
	for i := range 3 {
		sse.Publish(carrierbridge.CarrierEvent{JobID: strconv.Itoa(i), Status: carrierbridge.EventStatusRunning})
	}
	if sse.DroppedCount() != 2 {
		t.Fatalf("DroppedCount = %d, want 2", sse.DroppedCount())
	}

	// Verify admin migration endpoints end-to-end.
	src, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "src.db"), MaxReadConns: 1, BusyTimeout: time.Second})
	if err != nil {
		t.Fatalf("open src: %v", err)
	}
	t.Cleanup(func() { _ = src.Close() })
	_, _ = src.Writer().ExecContext(ctx, `CREATE TABLE legacy_tbl (id INTEGER PRIMARY KEY, code TEXT); INSERT INTO legacy_tbl VALUES (1, 'A1')`)

	dst, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "dst.db"), MaxReadConns: 1, BusyTimeout: time.Second})
	if err != nil {
		t.Fatalf("open dst: %v", err)
	}
	t.Cleanup(func() { _ = dst.Close() })

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{SecureCookie: false})
	srv := web.NewServer(web.Dependencies{
		DB:       dst,
		Syncer:   migrate.NewSyncer(src, dst, 10),
		Sessions: sessions,
	})
	admTok, admID, _ := sessions.Create(auth.Identity{Username: "admin@example.com", Role: auth.RoleAdmin, Provider: "oidc"})

	doAdmin := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, method, path, nil)
		req.AddCookie(&http.Cookie{Name: "okuri_session", Value: admTok, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		req.Header.Set(auth.CSRFHeaderName, admID.CSRFToken)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	if r := doAdmin(http.MethodPost, "/api/migrate/init"); r.Code != http.StatusOK {
		t.Fatalf("migrate init code=%d body=%s", r.Code, r.Body.String())
	}
	if r := doAdmin(http.MethodPost, "/api/migrate/sync"); r.Code != http.StatusOK {
		t.Fatalf("migrate sync code=%d body=%s", r.Code, r.Body.String())
	}
	if r := doAdmin(http.MethodGet, "/api/migrate/verify"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"all_matched":true`) {
		t.Fatalf("migrate verify code=%d body=%s", r.Code, r.Body.String())
	}
	if r := doAdmin(http.MethodGet, "/api/migrate/archive/legacy_tbl.csv"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "A1") {
		t.Fatalf("migrate archive csv code=%d body=%s", r.Code, r.Body.String())
	}
}
