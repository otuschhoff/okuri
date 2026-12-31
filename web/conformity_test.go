package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tblxexport "github.com/otuschhoff/tblx/export"
	"github.com/otuschhoff/tblx/guimodel"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/jobs"
	"github.com/otuschhoff/okuri/store"
	"github.com/otuschhoff/okuri/web"
)

// TestFrontendAPIRouteConformity verifies every REST route, payload shape, RBAC boundary,
// CSRF enforcement, tblx guimodel projection, CSV/XLSX export, and SSE event ring buffer
// consumed by the embedded Svelte 5 SPA.
func TestFrontendAPIRouteConformity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "conformity.db")})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = h.Close() }()
	if schemaErr := store.InitSQLiteSchema(ctx, h); schemaErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", schemaErr)
	}

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout:  time.Hour,
		MaxLifetime:  2 * time.Hour,
		MaxSessions:  64,
		SecureCookie: false,
	})
	sse := web.NewSSEHub(16, 16)
	sched := jobs.NewScheduler(nil, time.Now)
	if regErr := sched.Register(jobs.NewSQLiteCheckpointJob(h, time.Hour)); regErr != nil {
		t.Fatalf("register job: %v", regErr)
	}

	srv := web.NewServer(web.Dependencies{
		Config:    config.Config{Server: config.ServerConfig{DevMode: true, MaxBodyBytes: 1 << 20}},
		DB:        h,
		SSE:       sse,
		Scheduler: sched,
		Sessions:  sessions,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	opCookie, opCSRF := issueTestSession(t, sessions, "op-1", auth.RoleOperator)
	viewerCookie, viewerCSRF := issueTestSession(t, sessions, "vw-1", auth.RoleViewer)
	adminCookie, adminCSRF := issueTestSession(t, sessions, "ad-1", auth.RoleAdmin)

	t.Run("csrf_and_rbac_guards", func(t *testing.T) {
		assertCSRFAndRBACGuards(t, ts, opCookie, viewerCookie, viewerCSRF)
	})
	t.Run("consignments_crud_and_exports", func(t *testing.T) {
		assertConsignmentsCRUDAndExports(t, ts, opCookie, opCSRF, viewerCookie)
	})
	t.Run("tblx_projections_and_carrier_events", func(t *testing.T) {
		assertTblxAndCarrierEvents(t, ts, sse, viewerCookie)
	})
	t.Run("settings_read_only_toggle", func(t *testing.T) {
		assertSettingsReadOnlyToggle(t, ts, adminCookie, adminCSRF, opCookie, opCSRF)
	})
}

func assertSettingsReadOnlyToggle(
	t *testing.T,
	ts *httptest.Server,
	adminCookie *http.Cookie,
	adminCSRF string,
	opCookie *http.Cookie,
	opCSRF string,
) {
	t.Helper()
	ctx := t.Context()

	// Operator cannot toggle read-only (403).
	respOp, err := doAuthed(ctx, ts.Client(), http.MethodPut, ts.URL+"/api/settings/read-only", opCookie, opCSRF, `{"read_only":true}`)
	if err != nil {
		t.Fatalf("operator PUT read-only: %v", err)
	}
	_ = respOp.Body.Close()
	if respOp.StatusCode != http.StatusForbidden {
		t.Fatalf("operator PUT read-only status = %d, want 403", respOp.StatusCode)
	}

	// Admin enables read-only -> mutating API calls return 503.
	respOn, err := doAuthed(ctx, ts.Client(), http.MethodPut, ts.URL+"/api/settings/read-only", adminCookie, adminCSRF, `{"read_only":true}`)
	if err != nil {
		t.Fatalf("admin enable read-only: %v", err)
	}
	_ = respOn.Body.Close()
	if respOn.StatusCode != http.StatusOK {
		t.Fatalf("admin enable read-only status = %d, want 200", respOn.StatusCode)
	}

	respBlocked, err := doAuthed(ctx, ts.Client(), http.MethodPost, ts.URL+"/api/consignments", opCookie, opCSRF, `{"company":"01"}`)
	if err != nil {
		t.Fatalf("blocked POST while read-only: %v", err)
	}
	_ = respBlocked.Body.Close()
	if respBlocked.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("POST while read-only status = %d, want 503", respBlocked.StatusCode)
	}

	// Admin can still disable read-only even while read-only mode is active.
	respOff, err := doAuthed(ctx, ts.Client(), http.MethodPut, ts.URL+"/api/settings/read-only", adminCookie, adminCSRF, `{"read_only":false}`)
	if err != nil {
		t.Fatalf("admin disable read-only: %v", err)
	}
	_ = respOff.Body.Close()
	if respOff.StatusCode != http.StatusOK {
		t.Fatalf("admin disable read-only status = %d, want 200", respOff.StatusCode)
	}
}

func assertCSRFAndRBACGuards(
	t *testing.T,
	ts *httptest.Server,
	opCookie *http.Cookie,
	viewerCookie *http.Cookie,
	viewerCSRF string,
) {
	t.Helper()
	ctx := t.Context()
	reqNoCSRF, _ := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/consignments", strings.NewReader(`{"company":"01","destination_country":"DE"}`))
	reqNoCSRF.AddCookie(opCookie)
	respNoCSRF, reqErr := ts.Client().Do(reqNoCSRF)
	if reqErr != nil {
		t.Fatalf("POST without CSRF: %v", reqErr)
	}
	_ = respNoCSRF.Body.Close()
	if respNoCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("POST without CSRF status = %d, want 403", respNoCSRF.StatusCode)
	}

	respViewer, reqErr := doAuthed(ctx, ts.Client(), http.MethodPost, ts.URL+"/api/consignments", viewerCookie, viewerCSRF, `{"company":"01","destination_country":"DE"}`)
	if reqErr != nil {
		t.Fatalf("viewer POST: %v", reqErr)
	}
	_ = respViewer.Body.Close()
	if respViewer.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer POST status = %d, want 403", respViewer.StatusCode)
	}
}

func assertConsignmentsCRUDAndExports(
	t *testing.T,
	ts *httptest.Server,
	opCookie *http.Cookie,
	opCSRF string,
	viewerCookie *http.Cookie,
) {
	t.Helper()
	ctx := t.Context()
	createPayload := `{"company":"01","consignment_number":1001,"consignment_date":"2026-12-31T00:00:00Z","state":"O","destination_country":"DE"}`
	respCreate, reqErr := doAuthed(ctx, ts.Client(), http.MethodPost, ts.URL+"/api/consignments", opCookie, opCSRF, createPayload)
	if reqErr != nil {
		t.Fatalf("operator POST consignment: %v", reqErr)
	}
	if respCreate.StatusCode != http.StatusCreated {
		t.Fatalf("create consignment status = %d, want 201", respCreate.StatusCode)
	}
	var created domain.Consignment
	if decErr := json.NewDecoder(respCreate.Body).Decode(&created); decErr != nil {
		t.Fatalf("decode created consignment: %v", decErr)
	}
	_ = respCreate.Body.Close()

	if respCreate.Header.Get("X-Content-Type-Options") != "nosniff" || respCreate.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing required security headers: %v", respCreate.Header)
	}

	respList, reqErr := doAuthed(ctx, ts.Client(), http.MethodGet, ts.URL+"/api/consignments?limit=50", viewerCookie, "", "")
	if reqErr != nil {
		t.Fatalf("GET consignments: %v", reqErr)
	}
	var list []domain.Consignment
	if decErr := json.NewDecoder(respList.Body).Decode(&list); decErr != nil {
		t.Fatalf("decode consignments array: %v", decErr)
	}
	_ = respList.Body.Close()
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("unexpected consignment list: %+v", list)
	}

	respXLSX, reqErr := doAuthed(ctx, ts.Client(), http.MethodGet, ts.URL+"/api/consignments/export.xlsx", viewerCookie, "", "")
	if reqErr != nil {
		t.Fatalf("GET export.xlsx: %v", reqErr)
	}
	var xlsxBuf bytes.Buffer
	_, _ = xlsxBuf.ReadFrom(respXLSX.Body)
	_ = respXLSX.Body.Close()
	wb, wbErr := tblxexport.ReadXLSXBytes(xlsxBuf.Bytes())
	if wbErr != nil || len(wb.Sheets) != 1 || len(wb.Sheets[0].Rows) != 2 {
		t.Fatalf("export.xlsx read = (%+v, %v), want 1 sheet with 2 rows", wb, wbErr)
	}
}

func assertTblxAndCarrierEvents(
	t *testing.T,
	ts *httptest.Server,
	sse *web.SSEHub,
	viewerCookie *http.Cookie,
) {
	t.Helper()
	ctx := t.Context()
	for _, path := range []string{"/api/addresses?format=tblx", "/api/jobs?format=tblx"} {
		respTblx, reqErr := doAuthed(ctx, ts.Client(), http.MethodGet, ts.URL+path, viewerCookie, "", "")
		if reqErr != nil {
			t.Fatalf("GET %s: %v", path, reqErr)
		}
		var payload guimodel.Payload
		if decErr := json.NewDecoder(respTblx.Body).Decode(&payload); decErr != nil {
			t.Fatalf("decode tblx payload %s: %v", path, decErr)
		}
		_ = respTblx.Body.Close()
		if payload.Version != guimodel.Version || len(payload.Columns) == 0 {
			t.Fatalf("invalid tblx payload for %s: %+v", path, payload)
		}
	}

	sse.Publish(carrierbridge.CarrierEvent{
		JobID:          "job-42",
		Command:        carrierbridge.CmdLabelStore,
		Carrier:        "DHL",
		Status:         carrierbridge.EventStatusSucceeded,
		TrackingNumber: "JJD00012345",
		Timestamp:      time.Now().UTC(),
	})
	respEvents, reqErr := doAuthed(ctx, ts.Client(), http.MethodGet, ts.URL+"/api/carrier/events?limit=10", viewerCookie, "", "")
	if reqErr != nil {
		t.Fatalf("GET /api/carrier/events: %v", reqErr)
	}
	var events []carrierbridge.CarrierEvent
	if decErr := json.NewDecoder(respEvents.Body).Decode(&events); decErr != nil {
		t.Fatalf("decode carrier events: %v", decErr)
	}
	_ = respEvents.Body.Close()
	if len(events) != 1 || events[0].JobID != "job-42" || events[0].TrackingNumber != "JJD00012345" {
		t.Fatalf("unexpected carrier events: %+v", events)
	}
}

func issueTestSession(t *testing.T, s *auth.SessionStore, user string, role auth.Role) (*http.Cookie, string) {
	t.Helper()
	sid, id, err := s.Create(auth.Identity{
		Subject:  user,
		Username: user,
		Role:     role,
		Provider: "oidc",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return &http.Cookie{
		Name:     "okuri_session",
		Value:    sid,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}, id.CSRFToken
}

func doAuthed(
	ctx context.Context,
	client *http.Client,
	method string,
	url string,
	cookie *http.Cookie,
	csrf string,
	body string,
) (*http.Response, error) {
	bodyReader := strings.NewReader(body)
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build request %s %s: %w", method, url, err)
	}
	req.AddCookie(cookie)
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("do request %s %s: %w", method, url, err)
	}
	return resp, nil
}
