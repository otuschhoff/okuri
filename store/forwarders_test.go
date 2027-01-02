package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

func TestCleanForwarderDisplayNameAndCarrierDetection(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw         string
		wantName    string
		wantCarrier string
	}{
		{raw: "DHL Express - v-log", wantName: "DHL Express", wantCarrier: "DHL"},
		{raw: "DHL EXP-I - v-log", wantName: "DHL EXP-I", wantCarrier: "DHL"},
		{raw: "FedEx - v-log", wantName: "FedEx", wantCarrier: "FedEx"},
		{raw: "UPS - v-log", wantName: "UPS", wantCarrier: "UPS"},
		{raw: "FDX Priority (v-log)", wantName: "FDX Priority", wantCarrier: "FedEx"},
		{raw: "Regional Freight GmbH", wantName: "Regional Freight GmbH", wantCarrier: ""},
		{raw: "   ", wantName: "", wantCarrier: ""},
	}
	for _, tc := range cases {
		if got := store.CleanForwarderDisplayName(tc.raw); got != tc.wantName {
			t.Errorf("CleanForwarderDisplayName(%q) = %q, want %q", tc.raw, got, tc.wantName)
		}
		if got := store.DetectForwarderCarrier(tc.raw); got != tc.wantCarrier {
			t.Errorf("DetectForwarderCarrier(%q) = %q, want %q", tc.raw, got, tc.wantCarrier)
		}
	}
}

func seedForwarderFixture(t *testing.T) (*db.Handle, *store.MasterDataStore) {
	t.Helper()
	ctx := t.Context()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "forwarders.db")})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if initErr := store.InitSQLiteSchema(ctx, h); initErr != nil {
		_ = h.Close()
		t.Fatalf("init schema: %v", initErr)
	}

	// Seed realistic legacy CHAR-padded forwarders (including demo company "99" with static zones
	// vs live senders "318 "/"319 " with tariffs and zero static rate zones).
	_, err = h.Writer().ExecContext(ctx, `
		INSERT INTO bAddress (idAddress, xidAddress, xidOwner, sType, nOrder, sCompany, sOwnerId, sName1, xRowVersion) VALUES
			(1, '01000000000000000000000000000001', '01000000000000000000000000000001', 'F', 1, '318 ', '1', 'DHL Express - v-log', X'0000000000000001'),
			(2, '02000000000000000000000000000002', '02000000000000000000000000000002', 'F', 1, '318 ', '2', 'FedEx - v-log', X'0000000000000002'),
			(3, '03000000000000000000000000000003', '03000000000000000000000000000003', 'F', 1, '319 ', '3', 'FedEx - v-log', X'0000000000000003'),
			(4, '04000000000000000000000000000004', '04000000000000000000000000000004', 'F', 1, '99  ', '4', 'Template Demo Carrier', X'0000000000000004');
		INSERT INTO bForwarder (idForwarder, sCompany, sForwarder, idAddress, sCustomerNumber) VALUES
			(10, '318 ', '993 ', 1, 'ACCT-DHL'),
			(11, '318 ', '994 ', 2, 'ACCT-FDX-1'),
			(12, '319 ', '994 ', 3, 'ACCT-FDX-2'),
			(13, '99  ', '970 ', 4, 'DEMO-99');
		INSERT INTO bForwarderCargoTariff (idForwarderCargoTariff, sCompany, sForwarder, sCargoTariff) VALUES
			(100, '318 ', '993 ', 'DHL Standard'),
			(101, '318 ', '994 ', 'Priority Domestic / International Priority'),
			(102, '318 ', '994 ', 'International Economy'),
			(103, '319 ', '994 ', 'Priority'),
			(104, '99  ', '970 ', 'Demo Tariff');
		INSERT INTO bForwarderZone (idForwarderZone, idForwarderCargoTariff, sZoneNumber) VALUES
			(200, 104, 'Z1');
		INSERT INTO bForwarderZoneCost (idForwarderZoneCost, idForwarderZone, sServiceType, fValueFrom, fValueTo, fPrice, xRowVersion) VALUES
			(300, 200, 'STD', '0', '10', '12.50', X'0000000000000001');
	`)
	if err != nil {
		_ = h.Close()
		t.Fatalf("seed forwarders: %v", err)
	}

	_, _ = h.Writer().ExecContext(ctx, `ALTER TABLE dConsignment ADD COLUMN sForwarder TEXT NOT NULL DEFAULT ''`)
	_, _ = h.Writer().ExecContext(ctx, `ALTER TABLE dConsignment ADD COLUMN sCargoTariff TEXT NOT NULL DEFAULT ''`)
	_, err = h.Writer().ExecContext(ctx, `
		INSERT INTO dConsignment (idConsignment, xidConsignment, sTableId, sCompany, nConsignmentNumber, dConsignmentDate, sState, sDestinationCountry, nDocuments, sForwarder, sCargoTariff, xRowVersion) VALUES
			(501, X'10000000000000000000000000000001', 'CONS', '318 ', 893, '2026-12-15', 'V', 'US', 1, '994 ', 'Priority Domestic / International Priority', X'0000000000000001'),
			(502, X'10000000000000000000000000000002', 'CONS', '318 ', 892, '2026-12-10', 'V', 'JP', 1, '993 ', 'DHL Standard', X'0000000000000002'),
			(503, X'10000000000000000000000000000003', 'CONS', '318 ', 891, '2026-12-09', 'V', 'US', 1, '994 ', 'Priority Domestic / International Priority', X'0000000000000003');
	`)
	if err != nil {
		_ = h.Close()
		t.Fatalf("seed consignments: %v", err)
	}
	return h, store.NewMasterDataStore(h)
}

func TestForwarders_ListDetailExcludeDemoAndTrailingSpaceConformity(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h, ms := seedForwarderFixture(t)
	defer func() { _ = h.Close() }()

	// 1. Excluding demo company "99" hides template forwarder 970 and trims padded codes cleanly.
	visible, err := ms.ListForwarders(ctx, "99")
	if err != nil {
		t.Fatalf("ListForwarders(excl 99): %v", err)
	}
	if len(visible) != 3 {
		t.Fatalf("expected 3 non-99 forwarder records, got %d: %+v", len(visible), visible)
	}
	if visible[0].Code != "994" || visible[0].CompanyCode != "318" || visible[0].Name != "FedEx" || visible[0].Carrier != "FedEx" || visible[0].ShipmentCount != 2 || visible[0].TariffCount != 2 {
		t.Fatalf("unexpected top forwarder summary: %+v", visible[0])
	}

	// 2. Including hidden companies surfaces demo company 99 with its static zone count.
	all, err := ms.ListForwarders(ctx)
	if err != nil || len(all) != 4 {
		t.Fatalf("expected 4 total forwarder records, got %d err=%v", len(all), err)
	}

	// 3. LookupForwarderNames maps code -> cleaned display name.
	names := ms.LookupForwarderNames(ctx, "99")
	if names["993"] != "DHL Express" || names["994"] != "FedEx" || names["970"] != "" {
		t.Fatalf("unexpected forwarder name map: %+v", names)
	}

	// 4. GetForwarderDetail aggregates across both senders (318 & 319) for code "994".
	detail, err := ms.GetForwarderDetail(ctx, "994", "99")
	if err != nil {
		t.Fatalf("GetForwarderDetail(994): %v", err)
	}
	if detail.Name != "FedEx" || detail.Carrier != "FedEx" || len(detail.Records) != 2 || detail.TotalTariffs != 3 || detail.TotalShipments != 2 || detail.HasStaticRates {
		t.Fatalf("unexpected forwarder detail: %+v", detail)
	}
	if len(detail.AccountNumbers) != 2 || len(detail.RecentShipments) != 2 {
		t.Fatalf("expected 2 accounts and 2 recent shipments, got accts=%v ships=%d", detail.AccountNumbers, len(detail.RecentShipments))
	}
	if detail.Tariffs[0].Tariff != "Priority Domestic / International Priority" || detail.Tariffs[0].ShipmentCount != 2 {
		t.Fatalf("unexpected top tariff: %+v", detail.Tariffs[0])
	}

	// 5. Demo forwarder 970 reports HasStaticRates=true when company 99 is included, and ErrNotFound when excluded.
	if _, nfErr := ms.GetForwarderDetail(ctx, "970", "99"); !errors.Is(nfErr, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for excluded forwarder 970, got %v", nfErr)
	}
	demoDetail, err := ms.GetForwarderDetail(ctx, "970")
	if err != nil || !demoDetail.HasStaticRates || demoDetail.Tariffs[0].ZoneCount != 1 || demoDetail.Tariffs[0].CostCount != 1 {
		t.Fatalf("unexpected demo forwarder detail: %+v err=%v", demoDetail, err)
	}

	// 6. Empty code returns ErrValidation.
	if _, vErr := ms.GetForwarderDetail(ctx, "   "); !errors.Is(vErr, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation for blank code, got %v", vErr)
	}
}
