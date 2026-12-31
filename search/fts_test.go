package search_test

import (
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/search"
	"github.com/otuschhoff/okuri/store"
)

func TestFTS5RebuildAndBM25Query(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "fts.db")})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = h.Close() }()
	if sErr := store.InitSQLiteSchema(ctx, h); sErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", sErr)
	}

	cs := store.NewConsignmentStore(h)
	ms := store.NewMasterDataStore(h)
	day := time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC)

	if _, cErr := cs.CreateConsignment(ctx, nil, domain.Consignment{
		Company:            "318",
		ConsignmentNumber:  894,
		ConsignmentDate:    day,
		State:              domain.StateOpen,
		DestinationCountry: "FR",
		CustomerVATNumber:  "FR123456789",
	}, "tester"); cErr != nil {
		t.Fatalf("create consignment: %v", cErr)
	}
	if _, aErr := ms.CreateAddress(ctx, nil, domain.Address{
		Type:    "D",
		Company: "318",
		Name1:   "Marelli France S.a.s.",
		Street1: "Allee D Argenson",
		Zip:     "86100",
		City:    "Chatellerault",
	}, "tester"); aErr != nil {
		t.Fatalf("create address: %v", aErr)
	}

	idx, err := search.NewIndex(h, h, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewIndex: %v", err)
	}
	count, err := idx.Rebuild(ctx)
	if err != nil || count < 2 {
		t.Fatalf("Rebuild = (%d, %v), want >= 2", count, err)
	}

	res, err := idx.Query(ctx, "Marell Chatel", 10)
	if err != nil || len(res.Hits) != 1 || res.Hits[0].EntityType != "customer" {
		t.Fatalf("Query('Marell Chatel') = (%+v, %v)", res, err)
	}

	// Special FTS5 characters must be safely sanitized without syntax error.
	res2, err := idx.Query(ctx, `"894" (FR12345*)`, 10)
	if err != nil || len(res2.Hits) == 0 {
		t.Fatalf("Query with special chars = (%+v, %v)", res2, err)
	}
}
