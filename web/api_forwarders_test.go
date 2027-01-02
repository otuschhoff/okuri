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

func TestForwarderAPI_ListDetailVisibilityAndAuthConformity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	primary, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(tmp, "legacy.db")})
	if err != nil {
		t.Fatalf("open primary sqlite: %v", err)
	}
	defer func() { _ = primary.Close() }()
	if initErr := store.InitSQLiteSchema(ctx, primary); initErr != nil {
		t.Fatalf("init schema: %v", initErr)
	}
	_, _ = primary.Writer().ExecContext(ctx, `ALTER TABLE dConsignment ADD COLUMN sForwarder TEXT NOT NULL DEFAULT ''`)
	_, _ = primary.Writer().ExecContext(ctx, `ALTER TABLE dConsignment ADD COLUMN sCargoTariff TEXT NOT NULL DEFAULT ''`)
	_, err = primary.Writer().ExecContext(ctx, `
		INSERT INTO bAddress (idAddress, xidAddress, xidOwner, sType, nOrder, sCompany, sOwnerId, sName1, xRowVersion) VALUES
			(1, '01000000000000000000000000000001', '01000000000000000000000000000001', 'F', 1, '318', '1', 'FedEx - v-log', X'0000000000000001'),
			(2, '02000000000000000000000000000002', '02000000000000000000000000000002', 'F', 1, '99', '2', 'Demo Carrier', X'0000000000000002');
		INSERT INTO bForwarder (idForwarder, sCompany, sForwarder, idAddress, sCustomerNumber) VALUES
			(10, '318', '994', 1, '610W91'),
			(11, '99', '970', 2, 'DEMO');
		INSERT INTO bForwarderCargoTariff (idForwarderCargoTariff, sCompany, sForwarder, sCargoTariff) VALUES
			(100, '318', '994', 'International Priority');
		INSERT INTO dConsignment (idConsignment, xidConsignment, sTableId, sCompany, nConsignmentNumber, dConsignmentDate, sState, sDestinationCountry, nDocuments, sForwarder, sCargoTariff, xRowVersion) VALUES
			(3031, X'21000000000000000000000000000001', 'CONS', '318', 893, '2026-12-15', 'V', 'US', 1, '994', 'International Priority', X'0000000000000001');
	`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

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
		DB:       primary,
		Sessions: sessions,
	})

	// 1. Unauthenticated request must be rejected with 401.
	unauthRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(unauthRec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/forwarders", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/forwarders status=%d want 401", unauthRec.Code)
	}

	// 2. Authenticated GET /api/forwarders respects hidden_companies=["99"].
	reqList := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/forwarders", nil)
	reqList.AddCookie(viewerCookie)
	recList := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/forwarders status=%d body=%s", recList.Code, recList.Body.String())
	}
	var list []store.ForwarderSummary
	if uErr := json.Unmarshal(recList.Body.Bytes(), &list); uErr != nil || len(list) != 1 || list[0].Code != "994" || list[0].Name != "FedEx" {
		t.Fatalf("unexpected forwarders list: %+v err=%v", list, uErr)
	}

	// 3. ?include_hidden=1 reveals demo company 99 forwarder.
	reqAll := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/forwarders?include_hidden=1", nil)
	reqAll.AddCookie(viewerCookie)
	recAll := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAll, reqAll)
	var allList []store.ForwarderSummary
	if uErr := json.Unmarshal(recAll.Body.Bytes(), &allList); uErr != nil || len(allList) != 2 {
		t.Fatalf("expected 2 forwarders with include_hidden=1, got %+v err=%v", allList, uErr)
	}

	// 4. GET /api/forwarders/994 returns detail with tariffs & linked shipments.
	reqDetail := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/forwarders/994", nil)
	reqDetail.AddCookie(viewerCookie)
	recDetail := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDetail, reqDetail)
	if recDetail.Code != http.StatusOK {
		t.Fatalf("GET /api/forwarders/994 status=%d body=%s", recDetail.Code, recDetail.Body.String())
	}
	var detail store.ForwarderDetail
	if uErr := json.Unmarshal(recDetail.Body.Bytes(), &detail); uErr != nil || detail.Name != "FedEx" || detail.TotalTariffs != 1 || len(detail.RecentShipments) != 1 {
		t.Fatalf("unexpected forwarder detail: %+v err=%v", detail, uErr)
	}

	// 5. Unknown forwarder returns 404.
	reqMissing := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/forwarders/does-not-exist", nil)
	reqMissing.AddCookie(viewerCookie)
	recMissing := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recMissing, reqMissing)
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("GET /api/forwarders/does-not-exist status=%d want 404", recMissing.Code)
	}
}
