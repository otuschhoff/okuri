package prefcalc_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/prefcalc"
	"github.com/otuschhoff/okuri/store"
)

func mustDec(t *testing.T, s string) domain.Decimal {
	t.Helper()
	d, err := domain.ParseDecimal(s)
	if err != nil {
		t.Fatalf("ParseDecimal(%q): %v", s, err)
	}
	return d
}

func TestEngineComputeRollupAndThreshold(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{
		Path:         filepath.Join(t.TempDir(), "okuri-prefcalc.db"),
		MaxReadConns: 2,
		BusyTimeout:  time.Second,
	})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if schemaErr := store.InitSQLiteSchema(ctx, h); schemaErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", schemaErr)
	}

	pcs := store.NewPrefCalcStore(h)
	pp, err := pcs.CreatePrefPart(ctx, nil, domain.PrefPart{
		Company: "001", PartCode: "BOARD-X", CommodityCode: "85423190", QuantityUnit: "PCS",
	}, "admin")
	if err != nil {
		t.Fatalf("CreatePrefPart: %v", err)
	}

	lines := []domain.BOMLine{
		{OwnerID: pp.ID, Company: "001", CommodityCode: "85423190", DemandQty: mustDec(t, "10"), UnitPrice: mustDec(t, "6.00"), QuantityUnit: "PCS"},
		{OwnerID: pp.ID, Company: "001", CommodityCode: "85423190", DemandQty: mustDec(t, "5"), UnitPrice: mustDec(t, "2.00"), QuantityUnit: "PCS"},
		{OwnerID: pp.ID, Company: "001", CommodityCode: "85322400", DemandQty: mustDec(t, "100"), UnitPrice: mustDec(t, "0.20"), QuantityUnit: "PCS"},
		{OwnerID: pp.ID, Company: "001", CommodityCode: "", DemandQty: mustDec(t, "2"), UnitPrice: mustDec(t, "5.00"), QuantityUnit: "PCS"},
	}
	for _, l := range lines {
		if _, cErr := pcs.CreateBOMLine(ctx, nil, l, "admin"); cErr != nil {
			t.Fatalf("CreateBOMLine: %v", cErr)
		}
	}

	eng := prefcalc.NewEngine(pcs)
	rollup, err := eng.ComputeRollup(ctx, pp.ID, "001")
	if err != nil {
		t.Fatalf("ComputeRollup: %v", err)
	}

	// Totals: 85423190 = 70.0000 (70%), 85322400 = 20.0000 (20%), UNSPECIFIED = 10.0000 (10%) -> Grand = 100.0000
	if rollup.TotalValue.String() != "100.0000" {
		t.Fatalf("TotalValue = %s, want 100.0000", rollup.TotalValue.String())
	}
	if len(rollup.Groups) != 3 {
		t.Fatalf("Groups len = %d, want 3", len(rollup.Groups))
	}
	if rollup.Groups[0].CommodityCode != "85423190" || rollup.Groups[0].SharePercent.String() != "70.0000" {
		t.Fatalf("Group[0] = %+v, want 85423190 @ 70%%", rollup.Groups[0])
	}
	if rollup.Groups[2].CommodityCode != prefcalc.UnspecifiedCommodityCode || rollup.Groups[2].SharePercent.String() != "10.0000" {
		t.Fatalf("Group[2] = %+v, want UNSPECIFIED @ 10%%", rollup.Groups[2])
	}

	ok, combined, err := prefcalc.EvaluateThreshold(rollup, []string{"85423190"}, mustDec(t, "60"))
	if err != nil || !ok || combined.String() != "70.0000" {
		t.Fatalf("EvaluateThreshold(60%%) = (%v, %v, %v), want (true, 70.0000)", ok, combined, err)
	}
	ok, _, err = prefcalc.EvaluateThreshold(rollup, []string{"85322400"}, mustDec(t, "50"))
	if err != nil || ok {
		t.Fatalf("EvaluateThreshold(50%% on 20%%) = (%v, %v), want false", ok, err)
	}
}

func TestRollupBOMEmpty(t *testing.T) {
	t.Parallel()

	rollup, err := prefcalc.RollupBOM(domain.PrefPart{ID: 1, PartCode: "EMPTY"}, nil)
	if err != nil || !rollup.TotalValue.IsZero() || len(rollup.Groups) != 0 {
		t.Fatalf("empty rollup = (%+v, %v)", rollup, err)
	}
}
