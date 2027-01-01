package v2

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
)

func TestDetectDuplicateClusters_ObviousVsSuggestedAndNonConflict(t *testing.T) {
	t.Parallel()

	rows := []rawCustomerRow{
		// Obvious typo cluster at same postal + compatible street
		{id: 1, canonicalKey: "k1", name: "Acme Automotive Portugal S.A.", street: "Rua Principal 2", zip: "4705-820", city: "Braga", country: "PT", orderCount: 15, latestDate: "2026-10-01"},
		{id: 2, canonicalKey: "k2", name: "Acme Automotiv Portugal S.A.", street: "Rua Principal", zip: "4705-820", city: "Braga", country: "PT", orderCount: 4, latestDate: "2023-05-01"},
		{id: 3, canonicalKey: "k3", name: "Acme Automotive Portugal SA", street: "", zip: "4705-820", city: "Braga", country: "PT", orderCount: 2, latestDate: "2022-01-01"},
		// Unrelated company at same postal but different street — must NOT merge!
		{id: 4, canonicalKey: "k4", name: "Beta Logistics GmbH", street: "Industrial Ave 99", zip: "63225", city: "Langen", country: "DE", orderCount: 10, latestDate: "2025-01-01"},
		{id: 5, canonicalKey: "k5", name: "Gamma Microelectronics GmbH", street: "Main Street 12", zip: "63225", city: "Langen", country: "DE", orderCount: 10, latestDate: "2025-01-01"},
		// Legal rename at identical street + postal -> suggested (NOT obvious)
		{id: 6, canonicalKey: "k6", name: "OldName Thermocontrol GmbH", street: "Hansastr. 40", zip: "59557", city: "Lippstadt", country: "DE", orderCount: 20, latestDate: "2021-01-01"},
		{id: 7, canonicalKey: "k7", name: "NewBrand Mobility Solutions GmbH", street: "Hansastr. 40", zip: "59557", city: "Lippstadt", country: "DE", orderCount: 12, latestDate: "2026-09-01"},
		// Same company at two clearly distinct streets in same postal -> NOT merged
		{id: 8, canonicalKey: "k8", name: "Delta Instruments GmbH", street: "Ampfingstr. 1", zip: "81671", city: "Munich", country: "DE", orderCount: 8, latestDate: "2025-01-01"},
		{id: 9, canonicalKey: "k9", name: "Delta Instruments GmbH", street: "Muehldorfstrasse 15", zip: "81671", city: "Munich", country: "DE", orderCount: 6, latestDate: "2025-01-01"},
	}

	clusters := DetectDuplicateClusters(rows)
	if len(clusters) != 2 {
		t.Fatalf("expected 2 clusters (1 obvious typo, 1 suggested rename), got %d: %+v", len(clusters), clusters)
	}
	if clusters[0].Confidence != dupConfidenceObvious || clusters[0].SuggestedMaster.ID != 1 || len(clusters[0].Candidates) != 3 {
		t.Fatalf("unexpected obvious cluster: %+v", clusters[0])
	}
	if clusters[1].Confidence != dupConfidenceSuggested || clusters[1].Reason != mergeReasonRename || clusters[1].SuggestedMaster.ID != 7 {
		t.Fatalf("unexpected suggested rename cluster: %+v", clusters[1])
	}
}

func TestCustomerMergeConsolidationAndExactFilter(t *testing.T) {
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

	// Seed 2 duplicate customers + 3 consignments (2 on master, 1 on alias)
	_, err = h.Writer().ExecContext(ctx, `
		INSERT INTO customers (id, canonical_key, name, street, postal_code, city, country_code, order_count) VALUES
			(10, 'key-master', 'Acme Automotive S.A.', 'Rua Principal 2', '4705-820', 'Braga', 'PT', 2),
			(11, 'key-alias',  'Acme Automotiv S.A.',  'Rua Principal',   '4705-820', 'Braga', 'PT', 1);
		INSERT INTO consignments (id, company_code, consignment_number, consignment_date, state, customer_id) VALUES
			(101, '318', 1, '2026-01-01', 'V', 10),
			(102, '318', 2, '2026-02-01', 'V', 10),
			(103, '318', 3, '2024-03-01', 'V', 11);
		INSERT INTO customer_consignments (customer_id, consignment_id) VALUES (10, 101), (10, 102), (11, 103);
	`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	if mErr := st.MergeCustomers(ctx, 11, 10, "typo", "tester"); mErr != nil {
		t.Fatalf("merge failed: %v", mErr)
	}

	// Default listing hides alias and rolls up count to 3
	list, err := st.ListCustomers(ctx, "", 50, 0)
	if err != nil || len(list) != 1 || list[0].ID != 10 || list[0].RecordCount != 3 || list[0].AliasCount != 1 {
		t.Fatalf("unexpected merged customer list: %+v err=%v", list, err)
	}

	// Searching by legacy typo still finds the canonical master
	searchHit, err := st.ListCustomers(ctx, "Automotiv", 50, 0)
	if err != nil || len(searchHit) != 1 || searchHit[0].ID != 10 {
		t.Fatalf("search by alias typo failed: %+v err=%v", searchHit, err)
	}

	// Consolidated consignments returns all 3; exact variant filters return 2 and 1
	allCons, err := st.ListCustomerConsignments(ctx, 10, false, 0, 50)
	if err != nil || len(allCons) != 3 {
		t.Fatalf("expected 3 consolidated consignments, got %d err=%v", len(allCons), err)
	}
	masterOnly, err := st.ListCustomerConsignments(ctx, 10, true, 0, 50)
	if err != nil || len(masterOnly) != 2 {
		t.Fatalf("expected 2 exact master consignments, got %d err=%v", len(masterOnly), err)
	}
	aliasOnly, err := st.ListCustomerConsignments(ctx, 10, false, 11, 50)
	if err != nil || len(aliasOnly) != 1 || aliasOnly[0].ID != 103 {
		t.Fatalf("expected 1 exact alias consignment (#103), got %+v err=%v", aliasOnly, err)
	}

	// Unmerge restores standalone rows cleanly
	if uErr := st.UnmergeCustomer(ctx, 11); uErr != nil {
		t.Fatalf("unmerge failed: %v", uErr)
	}
	listAfter, err := st.ListCustomers(ctx, "", 50, 0)
	if err != nil || len(listAfter) != 2 {
		t.Fatalf("expected 2 standalone customers after unmerge, got %d err=%v", len(listAfter), err)
	}
}
