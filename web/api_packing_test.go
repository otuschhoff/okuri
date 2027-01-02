package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/store"
)

func seedWebPackingFixture(t *testing.T, h *db.Handle) {
	t.Helper()
	const ddl = `
		INSERT INTO dConsignment (idConsignment, xidConsignment, sTableId, sCompany, nConsignmentNumber, dConsignmentDate, sState, sDestinationCountry, nDocuments, xRowVersion) VALUES
			(501, '55555555-5555-5555-5555-555555555501', 'C', '318 ', 893, '2026-12-15', 'O', 'US', 1, X'0000000000000001'),
			(599, '55555555-5555-5555-5555-555555555599', 'C', '99 ',  100, '2020-01-01', 'O', 'DE', 1, X'0000000000000002');

		INSERT INTO dPacking (
			xidPacking, sCompany, xidOwner, xidParent, nLevel, sPacking, nNumeration, bPart, sPart,
			fQuantity, nCount, fGrossWeight, fTare, fContentWeight, fLength, fWidth, fHeight,
			sQuantityUnit, sDescription, xRowVersion
		) VALUES
			('web-box-1', '318 ', '55555555-5555-5555-5555-555555555501', '00000000-0000-0000-0000-000000000000', 0, 'Karton', 1, 0, '',
			 '0', 1, '0.200', '0.150', '0.050', '210', '140', '40', '', 'Karton 1', X'0000000000000010'),
			('web-part-1', '318 ', '55555555-5555-5555-5555-555555555501', 'web-box-1', 1, '', 1, 1, 'SW-DSX-SUITE',
			 '1', 0, '0', '0', '0', '0', '0', '0', 'ST ', 'Developer Studio Next', X'0000000000000011'),
			('web-demo-1', '99', '55555555-5555-5555-5555-555555555599', '', 0, 'Demo Box', 1, 0, '',
			 '0', 1, '10.000', '1.000', '9.000', '500', '400', '300', '', 'Demo Box 1', X'0000000000000012');

		INSERT INTO dPackingData (xidPackingData, xidPacking, sNVE, sLabel, sTrackingNumber, nNumeration, xRowVersion) VALUES
			('web-pd-1', 'web-box-1', '', '', '386788142629', 1, X'0000000000000020');
	`
	if _, err := h.Writer().ExecContext(context.Background(), ddl); err != nil {
		t.Fatalf("seed web packing fixture: %v", err)
	}
}

func newPackingTestHarness(t *testing.T) (http.Handler, *http.Cookie) {
	t.Helper()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "web-packing.db")})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if initErr := store.InitSQLiteSchema(ctx, h); initErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", initErr)
	}
	seedWebPackingFixture(t, h)

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout: 30 * time.Minute,
		MaxLifetime: time.Hour,
		MaxSessions: 10,
	})
	viewerTok, _, err := sessions.Create(auth.Identity{Subject: "v1", Username: "viewer", Role: auth.RoleViewer, Provider: "spnego"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	viewerCookie := &http.Cookie{Name: "okuri_session", Value: viewerTok, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}

	srv := NewServer(Dependencies{
		Config:   config.Config{Server: config.ServerConfig{HiddenCompanies: []string{"99"}}},
		DB:       h,
		Sessions: sessions,
	})
	return srv.Handler(), viewerCookie
}

func doAuthedGET(t *testing.T, handler http.Handler, cookie *http.Cookie, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, http.NoBody)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestPackingEndpoints_UnauthenticatedRejected(t *testing.T) {
	t.Parallel()
	handler, _ := newPackingTestHarness(t)
	for _, path := range []string{"/api/packing/summary", "/api/packing/units"} {
		if rec := doAuthedGET(t, handler, nil, path); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without auth = %d, want 401", path, rec.Code)
		}
	}
}

func TestPackingSummary_VisibilityConformity(t *testing.T) {
	t.Parallel()
	handler, viewerCookie := newPackingTestHarness(t)

	rec := doAuthedGET(t, handler, viewerCookie, "/api/packing/summary")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/packing/summary = %d: %s", rec.Code, rec.Body.String())
	}
	var summary store.PackingSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if summary.TotalUnits != 1 || len(summary.Types) != 1 || summary.Types[0].PackageType != "Karton" {
		t.Errorf("unexpected default summary (should exclude company 99): %+v", summary)
	}

	recAll := doAuthedGET(t, handler, viewerCookie, "/api/packing/summary?include_hidden=1")
	if recAll.Code != http.StatusOK {
		t.Fatalf("GET /api/packing/summary?include_hidden=1 = %d", recAll.Code)
	}
	var summaryAll store.PackingSummary
	if err := json.Unmarshal(recAll.Body.Bytes(), &summaryAll); err != nil {
		t.Fatalf("unmarshal summaryAll: %v", err)
	}
	if summaryAll.TotalUnits != 2 || len(summaryAll.Types) != 2 {
		t.Errorf("expected 2 units / 2 types with include_hidden=1, got %+v", summaryAll)
	}
}

func TestPackingUnits_SearchAndEnrichment(t *testing.T) {
	t.Parallel()
	handler, viewerCookie := newPackingTestHarness(t)

	recUnits := doAuthedGET(t, handler, viewerCookie, "/api/packing/units?q=SW-DSX-SUITE")
	if recUnits.Code != http.StatusOK {
		t.Fatalf("GET /api/packing/units = %d: %s", recUnits.Code, recUnits.Body.String())
	}
	var unitsResp struct {
		Items []store.HandlingUnitRow `json:"items"`
		Total int                     `json:"total"`
	}
	if err := json.Unmarshal(recUnits.Body.Bytes(), &unitsResp); err != nil {
		t.Fatalf("unmarshal unitsResp: %v", err)
	}
	if unitsResp.Total != 1 || len(unitsResp.Items) != 1 {
		t.Fatalf("expected 1 matching handling unit, got %+v", unitsResp)
	}
	u := unitsResp.Items[0]
	if u.ConsignmentID != 501 || u.TrackingNumber != "386788142629" || u.PackedItemCount != 1 || u.PackedPartsSummary != "SW-DSX-SUITE" {
		t.Errorf("unexpected enriched unit: %+v", u)
	}
}

func TestConsignmentDocuments_HandlingUnitCountContainersOnly(t *testing.T) {
	t.Parallel()
	handler, viewerCookie := newPackingTestHarness(t)

	recDocs := doAuthedGET(t, handler, viewerCookie, "/api/consignments/501/documents")
	if recDocs.Code != http.StatusOK {
		t.Fatalf("GET /api/consignments/501/documents = %d: %s", recDocs.Code, recDocs.Body.String())
	}
	var docsResp struct {
		HandlingUnitCount int `json:"handling_unit_count"`
		Packing           []struct {
			GUID           string `json:"guid"`
			ParentGUID     string `json:"parent_guid"`
			IsPart         bool   `json:"is_part"`
			Part           string `json:"part"`
			TrackingNumber string `json:"tracking_number"`
			Length         string `json:"length"`
		} `json:"packing"`
	}
	if err := json.Unmarshal(recDocs.Body.Bytes(), &docsResp); err != nil {
		t.Fatalf("unmarshal docsResp: %v", err)
	}
	if docsResp.HandlingUnitCount != 1 {
		t.Errorf("handling_unit_count = %d, want 1 (containers only, excluding packed part rows)", docsResp.HandlingUnitCount)
	}
	if len(docsResp.Packing) != 2 {
		t.Fatalf("len(packing) = %d, want 2", len(docsResp.Packing))
	}
	if docsResp.Packing[0].ParentGUID != "" || docsResp.Packing[0].TrackingNumber != "386788142629" || docsResp.Packing[0].Length != "210.0000" {
		t.Errorf("unexpected container node in documents response: %+v", docsResp.Packing[0])
	}
	if !docsResp.Packing[1].IsPart || docsResp.Packing[1].Part != "SW-DSX-SUITE" {
		t.Errorf("unexpected part node in documents response: %+v", docsResp.Packing[1])
	}
}
