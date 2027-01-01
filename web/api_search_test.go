package web

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/search"
	v2 "github.com/otuschhoff/okuri/v2"
)

func TestEnrichGlobalSearchHits_SuppressesMergedCustomerAliases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "okuri.db")})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = h.Close() }()
	if initErr := v2.InitSchema(ctx, h); initErr != nil {
		t.Fatalf("init schema: %v", initErr)
	}
	st := v2.NewStore(h)

	_, err = h.Writer().ExecContext(ctx, `
		INSERT INTO customers (id, canonical_key, name, street, postal_code, city, country_code, order_count) VALUES
			(10, 'key-master', 'Acme Automotive Portugal S.A.', 'Rua Max 2', '4705-820', 'Braga', 'PT', 10),
			(11, 'key-alias',  'Acme Automotiv Portugal S.A.',  'Rua Max',   '4705-820', 'Braga', 'PT', 4);
		INSERT INTO meta (key, value) VALUES ('last_projected_at', '2027-01-01T00:00:00Z');
	`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if mErr := st.MergeCustomers(ctx, 11, 10, "typo", "tester"); mErr != nil {
		t.Fatalf("merge: %v", mErr)
	}

	srv := NewServer(Dependencies{V2Store: st})

	// Simulate raw FTS5 returning both raw bAddress duplicates + a consignment hit.
	rawFTS := []search.Hit{
		{EntityType: "customer", EntityID: "Acme Automotive Portugal S.A.", Title: "Acme Automotive Portugal S.A."},
		{EntityType: "customer", EntityID: "Acme Automotiv Portugal S.A.", Title: "Acme Automotiv Portugal S.A."},
		{EntityType: "consignment", EntityID: "3031", Title: "Consignment #893"},
	}

	// Searching by the canonical name returns ONLY the canonical master (#10) + consignment.
	hits := srv.enrichGlobalSearchHits(ctx, "Acme", rawFTS, nil, false)
	var custHits []search.Hit
	for _, hit := range hits {
		if hit.EntityType == "customer" {
			custHits = append(custHits, hit)
		}
	}
	if len(custHits) != 1 || custHits[0].EntityID != "10" {
		t.Fatalf("expected single canonical customer hit #10, got %+v", custHits)
	}

	// Searching by the legacy typo ("Automotiv") still resolves to canonical master #10, not alias #11.
	typoHits := srv.enrichGlobalSearchHits(ctx, "Automotiv", nil, nil, false)
	if len(typoHits) != 1 || typoHits[0].EntityType != "customer" || typoHits[0].EntityID != "10" {
		t.Fatalf("expected typo search to resolve to canonical master #10, got %+v", typoHits)
	}
}
