package v2

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

func TestEffectiveShipmentStatusDerivation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "okuri.db")})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = h.Close() }()
	if initErr := InitSchema(ctx, h); initErr != nil {
		t.Fatalf("init schema: %v", initErr)
	}
	st := NewStore(h)

	_, err = h.Writer().ExecContext(ctx, `
		INSERT INTO consignments (id, legacy_guid, company_code, consignment_number, consignment_date, state, destination_country) VALUES
			(1, 'g1', '318', 101, '2026-12-01', 'O', 'US'),
			(2, 'g2', '318', 102, '2026-12-02', 'O', 'JP'),
			(3, 'g3', '318', 103, '2026-12-03', 'O', 'DE'),
			(4, 'g4', '318', 104, '2026-12-04', 'E', 'JP'),
			(5, 'g5', '318', 105, '2026-12-05', 'X', 'DE');
		INSERT INTO archived_shipments (external_id, consignment_id, tracking_id, carrier) VALUES
			('s1', 1, '386788142629', 'FedEx'),
			('s2', 2, '1366852745', 'DHL');
		INSERT INTO tracking_sync_state (tracking_id, carrier, delivered) VALUES
			('386788142629', 'FedEx', 1),
			('1366852745', 'DHL', 0);
		INSERT INTO consignment_logs (consignment_id, action_type, logged_at) VALUES
			(2, 29, '2026-12-02T12:00:00Z');
	`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	items, total, filtered, err := st.ListConsignmentsByFilter(ctx, store.ConsignmentFilter{
		Page: store.PageRequest{Limit: 20, SortBy: "number", SortDir: "asc"},
	})
	if err != nil || total != 5 || filtered != 5 || len(items) != 5 {
		t.Fatalf("list failed: len=%d total=%d filtered=%d err=%v", len(items), total, filtered, err)
	}

	want := map[int]domain.ConsignmentState{
		1: domain.StateDelivered,  // O + delivered=1 -> D
		2: domain.StateDispatched, // O + archived/handover -> V
		3: domain.StateOpen,       // truly open -> O
		4: domain.StateExported,   // E -> E
		5: domain.StateCancelled,  // X -> X
	}
	for _, c := range items {
		if c.EffectiveState != want[c.ID] {
			t.Errorf("consignment %d (raw=%q): effective_state=%q, want %q", c.ID, c.State, c.EffectiveState, want[c.ID])
		}
	}

	// Filtering by effective state 'D' returns only consignment #1.
	deliveredOnly, _, fCnt, err := st.ListConsignmentsByFilter(ctx, store.ConsignmentFilter{
		State: domain.StateDelivered,
		Page:  store.PageRequest{Limit: 20},
	})
	if err != nil || fCnt != 1 || len(deliveredOnly) != 1 || deliveredOnly[0].ID != 1 {
		t.Fatalf("filter by StateDelivered failed: %+v fCnt=%d err=%v", deliveredOnly, fCnt, err)
	}

	// Add a row with normalized 'IN' and a hidden company '99' row with 'SA'.
	if _, seedErr := h.Writer().ExecContext(ctx, `
		INSERT INTO consignments (id, legacy_guid, company_code, consignment_number, consignment_date, state, destination_country) VALUES
			(6, 'g6', '318', 106, '2026-12-06', 'O', 'IN'),
			(7, 'g7', '99',  107, '2026-12-07', 'O', 'SA');
	`); seedErr != nil {
		t.Fatalf("seed extra rows: %v", seedErr)
	}

	// Filtering by legacy ISO3 code 'IND' must match normalized 'IN'.
	indRows, _, indCnt, err := st.ListConsignmentsByFilter(ctx, store.ConsignmentFilter{
		DestinationCountry: "IND",
		ExcludeCompanies:   []string{"99"},
		Page:               store.PageRequest{Limit: 20},
	})
	if err != nil || indCnt != 1 || len(indRows) != 1 || indRows[0].ID != 6 {
		t.Fatalf("filter by DestinationCountry=IND failed: %+v indCnt=%d err=%v", indRows, indCnt, err)
	}

	// GetConsignmentFacets must exclude hidden company '99' (so 'SA' does not appear).
	facets, err := st.GetConsignmentFacets(ctx, map[string]string{"318": "Main Sender"}, "99")
	if err != nil {
		t.Fatalf("GetConsignmentFacets: %v", err)
	}
	for _, b := range facets.Countries {
		if b.Code == "SA" {
			t.Errorf("hidden company country SA leaked into facets: %+v", facets.Countries)
		}
	}
	if len(facets.Companies) != 1 || facets.Companies[0].Code != "318" || facets.Companies[0].Name != "Main Sender" {
		t.Errorf("unexpected company facets: %+v", facets.Companies)
	}
}
