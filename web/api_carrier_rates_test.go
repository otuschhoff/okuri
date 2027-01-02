package web

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/store"
)

func TestConsignmentRatesEndpoint_VolumetricCustomsAndBenchmarks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "rates.db")})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if initErr := store.InitSQLiteSchema(ctx, h); initErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", initErr)
	}

	_, _ = h.Writer().ExecContext(ctx, `ALTER TABLE dConsignment ADD COLUMN sForwarder TEXT NOT NULL DEFAULT ''`)
	_, _ = h.Writer().ExecContext(ctx, `ALTER TABLE dConsignment ADD COLUMN sCargoTariff TEXT NOT NULL DEFAULT ''`)

	const seed = `
		INSERT INTO bAddress (idAddress, xidAddress, xidOwner, sType, nOrder, sCompany, sOwnerId, sName1, sZip, xRowVersion) VALUES
			(1, 'addr-fwd-994', 'addr-fwd-994', 'F', 1, '318', '1', 'FedEx - v-log', '', X'0000000000000001'),
			(2, 'addr-fwd-993', 'addr-fwd-993', 'F', 1, '318', '2', 'DHL Express - v-log', '', X'0000000000000002'),
			(3, 'addr-rcpt-us', 'cons-guid-701', 'D', 1, '318', '3', 'Example US Recipient', '48178', X'0000000000000003');

		INSERT INTO bForwarder (idForwarder, sCompany, sForwarder, idAddress, sCustomerNumber) VALUES
			(10, '318', '994', 1, 'ACCT-FDX'),
			(11, '318', '993', 2, 'ACCT-DHL');

		INSERT INTO dConsignment (idConsignment, xidConsignment, sTableId, sCompany, nConsignmentNumber, dConsignmentDate, sState, sDestinationCountry, nDocuments, sForwarder, sCargoTariff, xRowVersion) VALUES
			(701, 'cons-guid-701', 'C', '318', 893, '2026-12-15', 'O', 'US', 1, '994', 'Priority Domestic / International Priority', X'0000000000000010'),
			(702, 'cons-guid-702', 'C', '318', 894, '2026-12-14', 'V', 'US', 1, '994', 'Priority Domestic / International Priority', X'0000000000000011'),
			(703, 'cons-guid-703', 'C', '318', 895, '2026-12-13', 'V', 'US', 1, '993', 'Express Worldwide', X'0000000000000012');

		INSERT INTO dPacking (
			xidPacking, sCompany, xidOwner, xidParent, nLevel, sPacking, nNumeration, bPart, sPart,
			fQuantity, nCount, fGrossWeight, fTare, fContentWeight, fLength, fWidth, fHeight,
			sQuantityUnit, sDescription, xRowVersion
		) VALUES
			('rate-box-1', '318', 'cons-guid-701', '', 0, 'Karton', 1, 0, '',
			 '0', 1, '1.2000', '0.2000', '1.0000', '450.00', '440.00', '420.00', '', 'Karton 1', X'0000000000000020'),
			('rate-part-1', '318', 'cons-guid-701', 'rate-box-1', 1, '', 1, 1, 'EVK-1',
			 '1', 0, '0', '0', '0', '0', '0', '0', 'ST', 'Eval Board', X'0000000000000021');
	`
	if _, err := h.Writer().ExecContext(ctx, seed); err != nil {
		t.Fatalf("seed rates fixture: %v", err)
	}

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout: 30 * time.Minute,
		MaxLifetime: time.Hour,
		MaxSessions: 10,
	})
	viewerCookie, _ := makeSessionAuth(t, sessions, auth.RoleViewer)
	srv := NewServer(Dependencies{
		Config:   config.Config{Server: config.ServerConfig{ReadOnly: true, HiddenCompanies: []string{"99"}}},
		DB:       h,
		Sessions: sessions,
	})
	handler := srv.Handler()

	// Must work cleanly even in read-only mode (GET endpoint).
	rec := doAuthedGET(t, handler, viewerCookie, "/api/consignments/701/rates")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/consignments/701/rates = %d: %s", rec.Code, rec.Body.String())
	}

	var resp carrierbridge.ShipmentRatesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal rates response: %v", err)
	}
	if resp.ConsignmentID != 701 || resp.DestinationCountry != "US" || !resp.CustomsRequired || !resp.Criteria.RequirePickup || !resp.Criteria.RequireTracking {
		t.Errorf("unexpected shipment metadata/defaults (RequirePickup & RequireTracking must default true): %+v", resp)
	}
	// 450x440x420mm => 16.632 kg volumetric vs 1.2 kg actual -> billable 16.632 kg, dimensional_applied=true.
	if resp.Weight.ParcelCount != 1 || resp.Weight.ActualWeightKg != 1.2 || resp.Weight.BillableWeightKg != 16.632 || !resp.Weight.DimensionalApplied {
		t.Errorf("unexpected weight summary: %+v", resp.Weight)
	}
	if len(resp.Quotes) != 2 {
		t.Fatalf("expected 2 historical quotes for US, got %+v", resp.Quotes)
	}
	if !resp.Quotes[0].Recommended || resp.Quotes[0].Carrier != "FedEx" || resp.Quotes[0].HistoricalCount != 2 {
		t.Errorf("expected FedEx Priority (count=2) as top recommendation, got %+v", resp.Quotes[0])
	}
	if len(resp.Notes) < 2 {
		t.Errorf("expected volumetric + non-EU customs notes, got %+v", resp.Notes)
	}

	// Query with max_days=1 must filter out the 4-day US historical benchmarks into hidden_quotes.
	recFast := doAuthedGET(t, handler, viewerCookie, "/api/consignments/701/rates?max_days=1&customs=required&tracking=1")
	if recFast.Code != http.StatusOK {
		t.Fatalf("GET /api/consignments/701/rates?max_days=1 = %d", recFast.Code)
	}
	var respFast carrierbridge.ShipmentRatesResponse
	if err := json.Unmarshal(recFast.Body.Bytes(), &respFast); err != nil {
		t.Fatalf("unmarshal fast rates: %v", err)
	}
	if respFast.Criteria.MaxDeliveryDays != 1 || len(respFast.Quotes) != 0 || len(respFast.HiddenQuotes) != 2 {
		t.Errorf("expected max_days=1 to prune 2 intercontinental quotes into hidden_quotes, got quotes=%d hidden=%d", len(respFast.Quotes), len(respFast.HiddenQuotes))
	}
}
