package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

func TestBrowseTablePaginationSearchAndDashboardStats(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "explorer.db")})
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

	for i := range 5 {
		dest := "DE"
		if i%2 == 1 {
			dest = "JP"
		}
		if _, cErr := cs.CreateConsignment(ctx, nil, domain.Consignment{
			Company:            "318",
			ConsignmentNumber:  2000 + i,
			ConsignmentDate:    day,
			State:              domain.StateOpen,
			DestinationCountry: dest,
		}, "tester"); cErr != nil {
			t.Fatalf("create consignment %d: %v", i, cErr)
		}
	}

	// Page 1 (limit=2, offset=0) -> HasMore=true, NextOffset=2, TotalRows=5.
	p1, err := ms.BrowseTable(ctx, store.TableBrowseRequest{
		TableName: "dConsignment",
		Limit:     2,
		Offset:    0,
	})
	if err != nil {
		t.Fatalf("BrowseTable page 1: %v", err)
	}
	if len(p1.Rows) != 2 || !p1.HasMore || p1.NextOffset != 2 || p1.TotalRows != 5 {
		t.Fatalf("unexpected page 1: rows=%d hasMore=%v next=%d total=%d", len(p1.Rows), p1.HasMore, p1.NextOffset, p1.TotalRows)
	}

	// Server-side search filters cleanly.
	pSearch, err := ms.BrowseTable(ctx, store.TableBrowseRequest{
		TableName: "dConsignment",
		Limit:     10,
		Search:    "JP",
	})
	if err != nil || pSearch.TotalRows != 2 || pSearch.HasMore {
		t.Fatalf("BrowseTable search JP = (total=%d, hasMore=%v, err=%v), want 2", pSearch.TotalRows, pSearch.HasMore, err)
	}

	// SQL injection table name rejected via catalog validation.
	if _, badErr := ms.BrowseTable(ctx, store.TableBrowseRequest{
		TableName: "dConsignment; DROP TABLE dConsignment",
	}); badErr == nil {
		t.Fatal("expected error for unknown/injected table name")
	}

	// Dashboard aggregate stats.
	stats, err := ms.GetDashboardStats(ctx)
	if err != nil {
		t.Fatalf("GetDashboardStats: %v", err)
	}
	if stats.TotalConsignments != 5 || len(stats.ByCountry) != 2 || len(stats.ByCompany) != 1 {
		t.Fatalf("unexpected dashboard stats: %+v", stats)
	}

	// Stacked timeline with country filter.
	tl, err := ms.GetConsignmentTimeline(ctx, []string{"JP"}, []string{"O"})
	if err != nil || len(tl) != 1 || tl[0].Period != "2026-12" || tl[0].Total != 2 || tl[0].Counts["O"] != 2 {
		t.Fatalf("unexpected timeline: %+v, err=%v", tl, err)
	}
}
