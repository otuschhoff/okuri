package store_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

func seedPackingOverviewFixture(t *testing.T) *db.Handle {
	t.Helper()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "packing.db")})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if err := store.InitSQLiteSchema(ctx, h); err != nil {
		t.Fatalf("InitSQLiteSchema: %v", err)
	}

	const ddl = `
		INSERT INTO dConsignment (idConsignment, xidConsignment, sTableId, sCompany, nConsignmentNumber, dConsignmentDate, sState, sDestinationCountry, nDocuments, xRowVersion) VALUES
			(101, '11111111-1111-1111-1111-111111111101', 'C', '318 ', 893, '2026-12-15', 'O', 'US', 1, X'0000000000000001'),
			(102, '11111111-1111-1111-1111-111111111102', 'C', '318',  894, '2026-12-16', 'V', 'DE', 1, X'0000000000000002'),
			(103, '11111111-1111-1111-1111-111111111103', 'C', '319',  639, '2026-12-14', 'D', 'JP', 1, X'0000000000000003'),
			(999, '99999999-9999-9999-9999-999999999999', 'C', '99 ',  100, '2020-01-01', 'O', 'DE', 1, X'0000000000000004');

		INSERT INTO dPacking (
			xidPacking, sCompany, xidOwner, xidParent, nLevel, sPacking, nNumeration, bPart, sPart,
			fQuantity, nCount, fGrossWeight, fTare, fContentWeight, fLength, fWidth, fHeight,
			sQuantityUnit, sDescription, xRowVersion
		) VALUES
			-- Shipment #893 (company '318 ' with trailing space): 1 Karton + 1 packed part inside it.
			('aaaa-box-1', '318 ', '11111111-1111-1111-1111-111111111101', '00000000-0000-0000-0000-000000000000', 0, 'Karton ', 1, 0, '',
			 '0.000', 1, '0.2000', '0.1500', '0.0500', '210.00', '140.00', '40.00', '', 'Karton 1 ', X'0000000000000010'),
			('aaaa-part-1', '318 ', '11111111-1111-1111-1111-111111111101', 'aaaa-box-1', 1, '', 1, 1, 'SW-DSX-SUITE ',
			 '1.000', 0, '0.0000', '0.0000', '0.0000', '0.00', '0.00', '0.00', 'ST ', 'Developer Studio Next ', X'0000000000000011'),

			-- Shipment #894 (company '318'): 1 Karton (with 3 distinct parts) + 1 Umschlag DHL (zero dimensions to test avg ignoring zeros).
			('bbbb-box-1', '318', '11111111-1111-1111-1111-111111111102', '00000000-0000-0000-0000-000000000000', 0, 'Karton', 1, 0, '',
			 '0.000', 1, '3.8000', '0.5000', '3.3000', '410.00', '380.00', '260.00', '', 'Karton 1', X'0000000000000012'),
			('bbbb-part-1', '318', '11111111-1111-1111-1111-111111111102', 'bbbb-box-1', 1, '', 1, 1, 'SC1721-BOARD',
			 '2.000', 0, '0.0000', '0.0000', '0.0000', '0.00', '0.00', '0.00', 'ST', 'Validation Board', X'0000000000000013'),
			('bbbb-part-2', '318', '11111111-1111-1111-1111-111111111102', 'bbbb-box-1', 1, '', 2, 1, 'PWR-CABLE',
			 '3.000', 0, '0.0000', '0.0000', '0.0000', '0.00', '0.00', '0.00', 'ST', 'Power Cable', X'0000000000000014'),
			('bbbb-part-3', '318', '11111111-1111-1111-1111-111111111102', 'bbbb-box-1', 1, '', 3, 1, 'SOCK-1721',
			 '2.000', 0, '0.0000', '0.0000', '0.0000', '0.00', '0.00', '0.00', 'ST', 'Socket', X'0000000000000015'),
			('bbbb-env-2', '318', '11111111-1111-1111-1111-111111111102', '', 0, 'Umschlag DHL', 2, 0, '',
			 '0.000', 1, '0.3000', '0.0500', '0.2500', '0.00', '0.00', '0.00', '', 'Umschlag DHL 2', X'0000000000000016'),

			-- Shipment #639 (company '319'): 1 Umschlag DHL with dimensions + NVE only.
			('cccc-env-1', '319', '11111111-1111-1111-1111-111111111103', '', 0, 'Umschlag DHL', 1, 0, '',
			 '0.000', 1, '0.5000', '0.0500', '0.4500', '340.00', '260.00', '20.00', '', 'Umschlag DHL 1', X'0000000000000017'),

			-- Hidden demo company '99': massive weight that must NOT appear when company 99 is excluded.
			('demo-pal-1', '99 ', '99999999-9999-9999-9999-999999999999', '', 0, 'Demo Palette', 1, 0, '',
			 '0.000', 1, '500.0000', '25.0000', '475.0000', '1200.00', '800.00', '900.00', '', 'Demo Palette 1', X'0000000000000018');

		INSERT INTO dPackingData (xidPackingData, xidPacking, sNVE, sLabel, sTrackingNumber, nNumeration, xRowVersion) VALUES
			('pd-1', 'aaaa-box-1', '', 'LBL-1', '386788142629', 1, X'0000000000000020'),
			('pd-2', 'bbbb-box-1', '00340434161094042557', '', '6290139903', 1, X'0000000000000021'),
			('pd-3', 'cccc-env-1', '00340434161094099999', '', '', 1, X'0000000000000022');
	`
	if _, err := h.Writer().ExecContext(ctx, ddl); err != nil {
		t.Fatalf("seed packing fixture: %v", err)
	}
	return h
}

func TestNormalizeParentGUID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"00000000-0000-0000-0000-000000000000", ""},
		{" 00000000-0000-0000-0000-000000000000 ", ""},
		{"00000000-0000-0000-0000-000000000000", ""},
		{"aaaa-box-1", "aaaa-box-1"},
		{"  11111111-2222-3333-4444-555555555555  ", "11111111-2222-3333-4444-555555555555"},
	}
	for _, tc := range cases {
		if got := store.NormalizeParentGUID(tc.in); got != tc.want {
			t.Errorf("NormalizeParentGUID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCountHandlingUnits(t *testing.T) {
	if got := store.CountHandlingUnits(nil); got != 0 {
		t.Fatalf("CountHandlingUnits(nil) = %d, want 0", got)
	}
	nodes := []domain.Packing{
		{GUID: "p1", Level: 0, IsPart: false, PackingCode: "Palette"},
		{GUID: "c1", Level: 1, IsPart: false, PackingCode: "Karton"},
		{GUID: "i1", Level: 2, IsPart: true, Part: "PART-1"},
		{GUID: "i2", Level: 2, IsPart: true, Part: "PART-2"},
	}
	if got := store.CountHandlingUnits(nodes); got != 2 {
		t.Fatalf("CountHandlingUnits = %d, want 2 (containers only)", got)
	}
}

func TestPackingValidationPhysicalAndPartNodes(t *testing.T) {
	dec := func(s string) domain.Decimal {
		d, err := domain.ParseDecimal(s)
		if err != nil {
			t.Fatalf("ParseDecimal(%q): %v", s, err)
		}
		return d
	}

	// Valid packed-item row with empty PackingCode and non-empty Part (standard legacy dPacking pattern).
	partNode := domain.Packing{
		Company:      "318",
		OwnerGUID:    "owner-1",
		ParentGUID:   "box-1",
		Level:        1,
		IsPart:       true,
		Part:         "SC1721BH5-10N",
		Quantity:     dec("2400"),
		QuantityUnit: "ST",
	}
	if err := partNode.Validate(); err != nil {
		t.Fatalf("expected valid part node, got %v", err)
	}

	// Invalid packed-item row with neither Part nor PackingCode.
	badPart := partNode
	badPart.Part = ""
	if err := badPart.Validate(); err == nil {
		t.Fatalf("expected error for part node missing both part and packing_code")
	}

	// Container node with negative dimension must fail validation.
	badDims := domain.Packing{
		Company:     "318",
		OwnerGUID:   "owner-1",
		PackingCode: "Karton",
		Length:      dec("-10"),
	}
	if err := badDims.Validate(); err == nil {
		t.Fatalf("expected error for negative length")
	}
}

func TestListPackingByOwnerEnrichmentAndNormalization(t *testing.T) {
	h := seedPackingOverviewFixture(t)
	ps := store.NewPackingStore(h)

	nodes, err := ps.ListPackingByOwner(context.Background(), "11111111-1111-1111-1111-111111111101")
	if err != nil {
		t.Fatalf("ListPackingByOwner: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("len(nodes) = %d, want 2", len(nodes))
	}
	if got := store.CountHandlingUnits(nodes); got != 1 {
		t.Fatalf("CountHandlingUnits = %d, want 1", got)
	}

	box := nodes[0]
	if box.IsPart {
		t.Fatalf("expected container first, got IsPart=true")
	}
	if box.Company != "318" {
		t.Errorf("box.Company = %q, want trimmed '318'", box.Company)
	}
	if box.ParentGUID != "" {
		t.Errorf("box.ParentGUID = %q, want empty (normalized from zero UUID)", box.ParentGUID)
	}
	if box.PackingCode != "Karton" || box.Description != "Karton 1" {
		t.Errorf("box labels not trimmed: code=%q desc=%q", box.PackingCode, box.Description)
	}
	if box.Length.String() != "210.0000" || box.Width.String() != "140.0000" || box.Height.String() != "40.0000" {
		t.Errorf("unexpected dims: %s x %s x %s", box.Length, box.Width, box.Height)
	}
	if box.Tare.String() != "0.1500" || box.GrossWeight.String() != "0.2000" {
		t.Errorf("unexpected weights: gross=%s tare=%s", box.GrossWeight, box.Tare)
	}
	if box.TrackingNumber != "386788142629" {
		t.Errorf("box.TrackingNumber = %q, want '386788142629'", box.TrackingNumber)
	}

	item := nodes[1]
	if !item.IsPart || item.ParentGUID != "aaaa-box-1" {
		t.Errorf("unexpected part node: isPart=%v parent=%q", item.IsPart, item.ParentGUID)
	}
	if item.Part != "SW-DSX-SUITE" || item.QuantityUnit != "ST" || item.Description != "Developer Studio Next" {
		t.Errorf("item fields not trimmed: part=%q unit=%q desc=%q", item.Part, item.QuantityUnit, item.Description)
	}
}

func TestGetPackingSummaryConformity(t *testing.T) {
	h := seedPackingOverviewFixture(t)
	ps := store.NewPackingStore(h)
	ctx := context.Background()

	// Excluding demo company '99': 4 physical units across 3 shipments (shipment #894 has both Karton and Umschlag DHL).
	summary, err := ps.GetPackingSummary(ctx, "99")
	if err != nil {
		t.Fatalf("GetPackingSummary(excl 99): %v", err)
	}
	if summary.TotalUnits != 4 {
		t.Errorf("TotalUnits = %d, want 4", summary.TotalUnits)
	}
	if summary.TotalShipments != 3 {
		t.Errorf("TotalShipments = %d, want 3 (deduplicated across package types)", summary.TotalShipments)
	}
	// Total gross = 0.2 + 3.8 + 0.3 + 0.5 = 4.8 kg
	if summary.TotalGrossWeightKg != 4.8 {
		t.Errorf("TotalGrossWeightKg = %v, want 4.8", summary.TotalGrossWeightKg)
	}
	if len(summary.Types) != 2 {
		t.Fatalf("len(Types) = %d, want 2 (Karton, Umschlag DHL)", len(summary.Types))
	}

	byType := make(map[string]store.PackingTypeSummary, len(summary.Types))
	for _, ts := range summary.Types {
		byType[ts.PackageType] = ts
	}

	karton, ok := byType["Karton"]
	if !ok {
		t.Fatalf("missing Karton in summary: %+v", summary.Types)
	}
	if karton.UnitCount != 2 || karton.ShipmentCount != 2 {
		t.Errorf("Karton counts = (%d, %d), want (2, 2)", karton.UnitCount, karton.ShipmentCount)
	}
	// Avg gross = (0.2 + 3.8)/2 = 2.0; Avg length = (210 + 410)/2 = 310
	if karton.AvgGrossWeightKg != 2.0 || karton.AvgLengthMM != 310 {
		t.Errorf("Karton metrics = (avgGross=%v, avgLen=%v), want (2.0, 310)", karton.AvgGrossWeightKg, karton.AvgLengthMM)
	}
	if karton.LastUsedDate != "2026-12-16" {
		t.Errorf("Karton LastUsedDate = %q, want '2026-12-16'", karton.LastUsedDate)
	}

	// Umschlag DHL has 1 row with 0x0x0 and 1 row with 340x260x20 -> positive-only average must be 340x260x20, NOT 170x130x10!
	env, ok := byType["Umschlag DHL"]
	if !ok {
		t.Fatalf("missing Umschlag DHL in summary")
	}
	if env.AvgLengthMM != 340 || env.AvgWidthMM != 260 || env.AvgHeightMM != 20 {
		t.Errorf("Umschlag DHL positive-only avg dims = (%v x %v x %v), want (340 x 260 x 20)", env.AvgLengthMM, env.AvgWidthMM, env.AvgHeightMM)
	}

	// Including hidden company '99' must add Demo Palette (500 kg).
	withDemo, err := ps.GetPackingSummary(ctx)
	if err != nil {
		t.Fatalf("GetPackingSummary(all): %v", err)
	}
	if withDemo.TotalUnits != 5 || withDemo.TotalShipments != 4 || withDemo.TotalGrossWeightKg != 504.8 {
		t.Errorf("withDemo totals = %+v, want units=5 shipments=4 gross=504.8", withDemo)
	}
}

func TestListHandlingUnitsFilterSearchAndPagination(t *testing.T) {
	h := seedPackingOverviewFixture(t)
	ps := store.NewPackingStore(h)
	ctx := context.Background()

	// Default listing excluding company '99', paginated.
	page1, total, err := ps.ListHandlingUnits(ctx, store.HandlingUnitFilter{Limit: 2, Offset: 0}, "99")
	if err != nil {
		t.Fatalf("ListHandlingUnits page1: %v", err)
	}
	if total != 4 || len(page1) != 2 {
		t.Fatalf("page1 = (len=%d, total=%d), want (2, 4)", len(page1), total)
	}
	// Newest shipment (#894, 2026-12-16) comes first; box 1 has 3 distinct packed parts -> "SC1721-BOARD, PWR-CABLE +1".
	first := page1[0]
	if first.ConsignmentNumber != 894 || first.PackageType != "Karton" {
		t.Errorf("first row = (#%d %q), want (#894 'Karton')", first.ConsignmentNumber, first.PackageType)
	}
	if first.TrackingNumber != "6290139903" || first.NVE != "00340434161094042557" {
		t.Errorf("first tracking/NVE = (%q, %q)", first.TrackingNumber, first.NVE)
	}
	if first.PackedItemCount != 3 || first.PackedPartsSummary != "SC1721-BOARD, PWR-CABLE +1" {
		t.Errorf("first packed summary = (%d, %q), want (3, 'SC1721-BOARD, PWR-CABLE +1')", first.PackedItemCount, first.PackedPartsSummary)
	}

	// Filter by package type.
	envs, envTotal, err := ps.ListHandlingUnits(ctx, store.HandlingUnitFilter{PackageType: "Umschlag DHL"}, "99")
	if err != nil || envTotal != 2 || len(envs) != 2 {
		t.Fatalf("PackageType filter = (len=%d, total=%d, err=%v), want (2, 2, nil)", len(envs), envTotal, err)
	}

	// Search by shipment number with leading '#'.
	byNum, numTotal, err := ps.ListHandlingUnits(ctx, store.HandlingUnitFilter{Search: "#893"}, "99")
	if err != nil || numTotal != 1 || byNum[0].ConsignmentID != 101 {
		t.Fatalf("search '#893' = (%+v, total=%d, err=%v)", byNum, numTotal, err)
	}

	// Search by packed child part code.
	byPart, partTotal, err := ps.ListHandlingUnits(ctx, store.HandlingUnitFilter{Search: "PWR-CABLE"}, "99")
	if err != nil || partTotal != 1 || byPart[0].GUID != "bbbb-box-1" {
		t.Fatalf("search 'PWR-CABLE' = (%+v, total=%d, err=%v)", byPart, partTotal, err)
	}

	// Search by parcel tracking number.
	byTrk, trkTotal, err := ps.ListHandlingUnits(ctx, store.HandlingUnitFilter{Search: "386788142629"}, "99")
	if err != nil || trkTotal != 1 || !strings.EqualFold(byTrk[0].GUID, "aaaa-box-1") {
		t.Fatalf("search tracking = (%+v, total=%d, err=%v)", byTrk, trkTotal, err)
	}

	// Search by NVE.
	byNve, nveTotal, err := ps.ListHandlingUnits(ctx, store.HandlingUnitFilter{Search: "00340434161094099999"}, "99")
	if err != nil || nveTotal != 1 || byNve[0].ConsignmentNumber != 639 {
		t.Fatalf("search NVE = (%+v, total=%d, err=%v)", byNve, nveTotal, err)
	}
}
