package v2_test

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
	v2 "github.com/otuschhoff/okuri/v2"
)

func TestCountryNormalizationAndJunkHeuristics(t *testing.T) {
	t.Parallel()

	countryCases := map[string]string{
		"D": "DE", "DEU": "DE", "Germany": "DE", "Deutschland": "DE",
		"A": "AT", "038": "AT", "Österreich": "AT",
		"USA": "US", "400": "US", "UK": "GB", "GB-NI": "GB",
		"PRC": "CN", "CHE": "CH", "039": "CH", "39": "CH",
		"800": "AU", "SLO": "SI", "CDN": "CA", "UAE": "AE", "ROC": "TW",
	}
	for in, want := range countryCases {
		if got := v2.NormalizeCountryISO2(in); got != want {
			t.Errorf("NormalizeCountryISO2(%q) = %q, want %q", in, got, want)
		}
	}

	if !v2.IsJunkCustomer("Testkunde", "Teststrasse", "01234", "Testort") {
		t.Error("expected Testkunde to be flagged as junk")
	}
	if !v2.IsJunkCustomer("-10", "", "plz", "Ort") {
		t.Error("expected numeric-only '-10' to be flagged as junk")
	}
	if !v2.IsJunkCustomer("TEST PARCEL", "2 OMAGH", "BT79 7SF", "CO TYRONE") {
		t.Error("expected TEST PARCEL to be flagged as junk")
	}
	if v2.IsJunkCustomer("ADVANTEST EUROPE GMBH", "Herrenberger Strasse", "71034", "Böblingen") {
		t.Error("ADVANTEST EUROPE GMBH must NOT be flagged as junk")
	}
	if v2.IsJunkCustomer("FDI", "110 rue Pierre Gilles de Gennes", "49300", "CHOLET") {
		t.Error("FDI must NOT be flagged as junk")
	}

	k1 := v2.CanonicalCustomerKey("ADVANTEST EUROPE GMBH", "Herrenberger Strasse", "71034", "Böblingen", "D")
	k2 := v2.CanonicalCustomerKey("Advantest Europe GmbH", "Herrenbergerstr.", "D-71034", "Boeblingen", "Germany")
	if k1 != k2 {
		t.Fatalf("expected identical canonical keys:\n  k1=%q\n  k2=%q", k1, k2)
	}
	if best := v2.ChoosePreferredDisplay("ADVANTEST EUROPE GMBH", "Advantest Europe GmbH"); best != "Advantest Europe GmbH" {
		t.Fatalf("ChoosePreferredDisplay = %q, want mixed-case", best)
	}
}

func TestV2ProjectorDeduplicatesAndFiltersJunk(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	src, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "legacy.db")})
	if err != nil {
		t.Fatalf("open legacy: %v", err)
	}
	defer func() { _ = src.Close() }()
	if sErr := store.InitSQLiteSchema(ctx, src); sErr != nil {
		t.Fatalf("init legacy schema: %v", sErr)
	}

	dst, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "v2.db")})
	if err != nil {
		t.Fatalf("open v2: %v", err)
	}
	defer func() { _ = dst.Close() }()

	ms := store.NewMasterDataStore(src)
	for _, a := range []domain.Address{
		{Type: "D", OwnerGUID: "doc-1", Company: "318", Name1: "ADVANTEST EUROPE GMBH", Street1: "Herrenberger Strasse", Zip: "71034", City: "Böblingen"},
		{Type: "I", OwnerGUID: "doc-1", Company: "318", Name1: "Advantest Europe GmbH", Street1: "Herrenbergerstr.", Zip: "71034", City: "Boeblingen"},
		{Type: "D", OwnerGUID: "doc-2", Company: "318", Name1: "Testkunde", Street1: "Teststrasse", Zip: "01234", City: "Testort"},
	} {
		if _, cErr := ms.CreateAddress(ctx, nil, a, "tester"); cErr != nil {
			t.Fatalf("seed address: %v", cErr)
		}
	}

	proj, err := v2.NewProjector(src, dst, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewProjector: %v", err)
	}
	stats, err := proj.Project(ctx)
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	if stats.CustomersRawRows != 3 || stats.CustomersFilteredJunk != 1 || stats.CustomersClean != 1 || stats.CustomersCoalesced != 1 {
		t.Fatalf("unexpected projection stats: %+v", stats)
	}

	v2s := v2.NewStore(dst)
	list, err := v2s.ListCustomers(ctx, "", 50, 0)
	if err != nil || len(list) != 1 || list[0].Name != "Advantest Europe GmbH" || list[0].RecordCount != 1 {
		t.Fatalf("v2 ListCustomers = (%+v, %v), want 1 coalesced mixed-case customer with 1 distinct doc", list, err)
	}
}
