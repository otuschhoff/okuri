package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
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

func newTestStoreHandle(ctx context.Context, t *testing.T) *db.Handle {
	t.Helper()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{
		Path:         filepath.Join(t.TempDir(), "okuri-store.db"),
		MaxReadConns: 4,
		BusyTimeout:  2 * time.Second,
	})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if schemaErr := store.InitSQLiteSchema(ctx, h); schemaErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", schemaErr)
	}
	return h
}

func TestConsignmentCRUDOptimisticLockingAndItems(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newTestStoreHandle(ctx, t)
	cs := store.NewConsignmentStore(h)

	day := time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC)
	created, err := cs.CreateConsignment(ctx, nil, domain.Consignment{
		Company:            "001",
		ConsignmentNumber:  1001,
		ConsignmentDate:    day,
		State:              domain.StateOpen,
		DestinationCountry: "DE",
		CustomerVATNumber:  "DE123456789",
		DocumentCount:      1,
	}, "alice@example.com (oidc)")
	if err != nil || created.ID <= 0 || len(created.Audit.RowVersion) != domain.RowVersionLen {
		t.Fatalf("CreateConsignment = (%+v, %v)", created, err)
	}

	fetched, err := cs.GetConsignment(ctx, created.ID)
	if err != nil || fetched.ConsignmentNumber != 1001 || fetched.State != domain.StateOpen {
		t.Fatalf("GetConsignment = (%+v, %v)", fetched, err)
	}
	if _, notFoundErr := cs.GetConsignment(ctx, 99999); !errors.Is(notFoundErr, domain.ErrNotFound) {
		t.Fatalf("GetConsignment missing err = %v, want ErrNotFound", notFoundErr)
	}

	// Update inside transaction + append audit log atomically.
	staleCopy := fetched
	fetched.State = domain.StateReady
	if txErr := db.WithTx(ctx, h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		updated, uErr := cs.UpdateConsignment(txCtx, tx, fetched, "bob@example.com (spnego)")
		if uErr != nil {
			return fmt.Errorf("tx update consignment: %w", uErr)
		}
		fetched = updated
		if _, lErr := cs.AppendConsignmentLog(txCtx, tx, domain.ConsignmentLog{
			ConsignmentID: updated.ID,
			ActionType:    domain.ActionStateChanged,
			Info:          "O -> R",
		}, "bob@example.com (spnego)"); lErr != nil {
			return fmt.Errorf("tx append log: %w", lErr)
		}
		return nil
	}); txErr != nil {
		t.Fatalf("WithTx update+log: %v", txErr)
	}

	// Stale xRowVersion must fail with ErrConflict.
	staleCopy.State = domain.StateCancelled
	if _, conflictErr := cs.UpdateConsignment(ctx, nil, staleCopy, "eve@example.com"); !errors.Is(conflictErr, domain.ErrConflict) {
		t.Fatalf("stale update err = %v, want ErrConflict", conflictErr)
	}

	// Filter & sort list query (also tests unknown sort fallback).
	list, err := cs.ListConsignments(ctx, store.ConsignmentFilter{
		Company: "001",
		State:   domain.StateReady,
		Page:    store.PageRequest{Limit: 10, Offset: 0, SortBy: "DROP TABLE", SortDir: "desc"},
	})
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("ListConsignments = (%d rows, %v)", len(list), err)
	}

	logs, err := cs.ListConsignmentLogs(ctx, created.ID)
	if err != nil || len(logs) != 1 || logs[0].ActionType != domain.ActionStateChanged {
		t.Fatalf("ListConsignmentLogs = (%+v, %v)", logs, err)
	}
}

func TestDocumentItemsAndSerialNumbers(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newTestStoreHandle(ctx, t)
	cs := store.NewConsignmentStore(h)

	item, err := cs.CreateDocumentItem(ctx, nil, domain.DocumentItem{
		Company:       "001",
		DocumentID:    101,
		ItemNumber:    mustDec(t, "1"),
		ItemOK:        true,
		Part:          "CHIP-001",
		Quantity:      mustDec(t, "10.5000"),
		SplitQuantity: mustDec(t, "2.5000"),
		QuantityUnit:  "PCS",
	}, "alice")
	if err != nil {
		t.Fatalf("CreateDocumentItem: %v", err)
	}
	if _, snErr := cs.CreateSerialNumber(ctx, nil, domain.DocumentItemSerialNumber{
		DocumentItemGUID: item.GUID,
		SerialNumber:     "SN-2026-0001",
		CIP:              true,
	}, "alice"); snErr != nil {
		t.Fatalf("CreateSerialNumber: %v", snErr)
	}
	items, err := cs.ListDocumentItems(ctx, 101)
	if err != nil || len(items) != 1 || items[0].Quantity.String() != "10.5000" {
		t.Fatalf("ListDocumentItems = (%+v, %v)", items, err)
	}
	serials, err := cs.ListSerialNumbers(ctx, item.GUID)
	if err != nil || len(serials) != 1 || serials[0].SerialNumber != "SN-2026-0001" {
		t.Fatalf("ListSerialNumbers = (%+v, %v)", serials, err)
	}
}

func TestPackingAndTrackingOptimisticLocking(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newTestStoreHandle(ctx, t)
	ps := store.NewPackingStore(h)

	ownerGUID := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	rootPack, err := ps.CreatePacking(ctx, nil, domain.Packing{
		Company:     "001",
		OwnerGUID:   ownerGUID,
		Level:       0,
		PackingCode: "PALLET",
		Numeration:  1,
		Count:       1,
		Quantity:    mustDec(t, "1"),
		GrossWeight: mustDec(t, "42.5000"),
	}, "op")
	if err != nil {
		t.Fatalf("CreatePacking root: %v", err)
	}
	if _, childErr := ps.CreatePacking(ctx, nil, domain.Packing{
		Company:     "001",
		OwnerGUID:   ownerGUID,
		ParentGUID:  rootPack.GUID,
		Level:       1,
		PackingCode: "CARTON",
		Numeration:  1,
		Count:       2,
		Quantity:    mustDec(t, "2"),
		GrossWeight: mustDec(t, "10.2500"),
	}, "op"); childErr != nil {
		t.Fatalf("CreatePacking child: %v", childErr)
	}

	tree, err := ps.ListPackingByOwner(ctx, ownerGUID)
	if err != nil || len(tree) != 2 || tree[0].Level != 0 || tree[1].ParentGUID != rootPack.GUID {
		t.Fatalf("ListPackingByOwner = (%+v, %v)", tree, err)
	}

	pd, err := ps.CreatePackingData(ctx, nil, domain.PackingData{
		PackingGUID: rootPack.GUID,
		NVE:         "00340000000000000001",
		Numeration:  1,
	}, "op")
	if err != nil {
		t.Fatalf("CreatePackingData: %v", err)
	}
	stalePD := pd
	pd.TrackingNumber = "DHL-99887766"
	updatedPD, err := ps.UpdatePackingDataTracking(ctx, nil, pd, "op")
	if err != nil || updatedPD.TrackingNumber != "DHL-99887766" {
		t.Fatalf("UpdatePackingDataTracking = (%+v, %v)", updatedPD, err)
	}
	if _, conflictErr := ps.UpdatePackingDataTracking(ctx, nil, stalePD, "op"); !errors.Is(conflictErr, domain.ErrConflict) {
		t.Fatalf("stale packing data update err = %v, want ErrConflict", conflictErr)
	}

	pdList, err := ps.ListPackingData(ctx, rootPack.GUID)
	if err != nil || len(pdList) != 1 || pdList[0].TrackingNumber != "DHL-99887766" {
		t.Fatalf("ListPackingData = (%+v, %v)", pdList, err)
	}
}

func TestMasterDataStores(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newTestStoreHandle(ctx, t)
	ms := store.NewMasterDataStore(h)

	if _, err := ms.CreateAddress(ctx, nil, domain.Address{
		Company: "001",
		Type:    "SHP",
		Name1:   "Example Logistics GmbH",
		Zip:     "63225",
		City:    "Example City",
	}, "admin"); err != nil {
		t.Fatalf("CreateAddress: %v", err)
	}
	addrs, err := ms.ListAddresses(ctx, "001", "Logistics", store.PageRequest{Limit: 10})
	if err != nil || len(addrs) != 1 {
		t.Fatalf("ListAddresses = (%d, %v)", len(addrs), err)
	}

	if _, pErr := ms.CreatePart(ctx, nil, domain.Part{
		Company:       "001",
		PartCode:      "SOC-900",
		QuantityUnit:  "PCS",
		Weight:        mustDec(t, "0.4500"),
		CommodityCode: "85423190",
	}, "admin"); pErr != nil {
		t.Fatalf("CreatePart: %v", pErr)
	}
	part, err := ms.GetPartByCode(ctx, "001", "SOC-900")
	if err != nil || part.Weight.String() != "0.4500" {
		t.Fatalf("GetPartByCode = (%+v, %v)", part, err)
	}

	validFrom := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	if _, ccErr := ms.UpsertCommodityCode(ctx, nil, domain.CommodityCode{
		Code:      "85423190",
		ValidFrom: validFrom,
		DutyUnit:  "KG",
	}, "admin"); ccErr != nil {
		t.Fatalf("UpsertCommodityCode: %v", ccErr)
	}
	codes, err := ms.ListCommodityCodes(ctx, "85423190")
	if err != nil || len(codes) != 1 {
		t.Fatalf("ListCommodityCodes = (%d, %v)", len(codes), err)
	}

	if _, frErr := ms.CreateForwarderRouting(ctx, nil, domain.ForwarderRouting{
		Company:       "001",
		Forwarder:     "DHL",
		ValidFrom:     validFrom,
		CountryISO:    "DE",
		ZipFrom:       "60000",
		ZipTo:         "69999",
		RoutingNumber: "R-63",
	}, "admin"); frErr != nil {
		t.Fatalf("CreateForwarderRouting: %v", frErr)
	}
	routes, err := ms.ListForwarderRouting(ctx, "001", "DE")
	if err != nil || len(routes) != 1 || !routes[0].MatchesZip("63225") {
		t.Fatalf("ListForwarderRouting = (%+v, %v)", routes, err)
	}

	if _, zcErr := ms.CreateForwarderZoneCost(ctx, nil, domain.ForwarderZoneCost{
		ForwarderZoneID: 10,
		ServiceType:     "EXPRESS",
		ValueFrom:       mustDec(t, "0"),
		ValueTo:         mustDec(t, "50"),
		Price:           mustDec(t, "19.95"),
	}, "admin"); zcErr != nil {
		t.Fatalf("CreateForwarderZoneCost: %v", zcErr)
	}
	costs, err := ms.ListForwarderZoneCosts(ctx, 10, "EXPRESS")
	if err != nil || len(costs) != 1 || costs[0].Price.String() != "19.9500" {
		t.Fatalf("ListForwarderZoneCosts = (%+v, %v)", costs, err)
	}
}

func TestPrefCalcStores(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newTestStoreHandle(ctx, t)
	pcs := store.NewPrefCalcStore(h)

	pp, err := pcs.CreatePrefPart(ctx, nil, domain.PrefPart{
		Company:       "001",
		PartCode:      "ASM-100",
		CommodityCode: "85423190",
		QuantityUnit:  "PCS",
	}, "admin")
	if err != nil {
		t.Fatalf("CreatePrefPart: %v", err)
	}
	gotPP, err := pcs.GetPrefPart(ctx, pp.ID)
	if err != nil || gotPP.PartCode != "ASM-100" {
		t.Fatalf("GetPrefPart = (%+v, %v)", gotPP, err)
	}

	if _, bErr := pcs.CreateBOMLine(ctx, nil, domain.BOMLine{
		OwnerID:       pp.ID,
		Company:       "001",
		Supplier:      "FabCorp",
		CommodityCode: "85423190",
		DemandQty:     mustDec(t, "4.0000"),
		UnitPrice:     mustDec(t, "12.5000"),
		QuantityUnit:  "PCS",
	}, "admin"); bErr != nil {
		t.Fatalf("CreateBOMLine: %v", bErr)
	}
	bom, err := pcs.ListBOMLines(ctx, pp.ID, "001")
	if err != nil || len(bom) != 1 {
		t.Fatalf("ListBOMLines = (%d, %v)", len(bom), err)
	}
	lineTotal, err := bom[0].LineTotal()
	if err != nil || lineTotal.String() != "50.0000" {
		t.Fatalf("BOM LineTotal = (%v, %v), want 50.0000", lineTotal, err)
	}
}

func TestListConsignmentsMultiCompanyAndStateFilter(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newTestStoreHandle(ctx, t)
	cs := store.NewConsignmentStore(h)

	now := time.Date(2027, time.January, 2, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		company string
		num     int
		state   domain.ConsignmentState
	}{
		{"318", 1001, domain.StateOpen},
		{"319", 1002, domain.StateReady},
		{"320", 1003, domain.StateOpen},
		{"318", 1004, domain.StateShipped},
	} {
		if _, err := cs.CreateConsignment(ctx, nil, domain.Consignment{
			Company:            tc.company,
			ConsignmentNumber:  tc.num,
			ConsignmentDate:    now,
			State:              tc.state,
			DestinationCountry: "FR",
		}, "tester"); err != nil {
			t.Fatalf("CreateConsignment(%d): %v", tc.num, err)
		}
	}

	got, err := cs.ListConsignments(ctx, store.ConsignmentFilter{
		Company: "318,319",
		State:   domain.ConsignmentState("O,R"),
		Page:    store.PageRequest{Limit: 20},
	})
	if err != nil {
		t.Fatalf("ListConsignments multi-filter: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListConsignments multi-filter returned %d rows, want 2: %+v", len(got), got)
	}
	for _, c := range got {
		if c.Company != "318" && c.Company != "319" {
			t.Errorf("unexpected company %q", c.Company)
		}
		if c.State != domain.StateOpen && c.State != domain.StateReady {
			t.Errorf("unexpected state %q", c.State)
		}
	}
}
