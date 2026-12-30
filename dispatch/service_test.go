package dispatch_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/dispatch"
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

func newTestService(ctx context.Context, t *testing.T) (*dispatch.Service, *db.Handle, *bytes.Buffer) {
	t.Helper()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{
		Path:         filepath.Join(t.TempDir(), "okuri-dispatch.db"),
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
	var logBuf bytes.Buffer
	al := audit.NewLogger(slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	return dispatch.NewService(h, al), h, &logBuf
}

func TestConsignmentLifecycleAndAuditLogging(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	svc, h, logBuf := newTestService(ctx, t)
	cs := store.NewConsignmentStore(h)

	created, err := svc.CreateConsignment(ctx, domain.Consignment{
		Company:            "001",
		ConsignmentNumber:  2001,
		ConsignmentDate:    time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC),
		DestinationCountry: "DE",
	}, "alice@example.com (oidc)")
	if err != nil || created.State != domain.StateOpen {
		t.Fatalf("CreateConsignment = (%+v, %v)", created, err)
	}

	// Illegal jump Open -> Shipped must fail without mutating state.
	if _, badErr := svc.TransitionState(ctx, created.ID, created.Audit.RowVersion, domain.StateShipped, "skip", "alice"); !errors.Is(badErr, domain.ErrInvalidStateTransition) {
		t.Fatalf("Open->Shipped err = %v, want ErrInvalidStateTransition", badErr)
	}

	// Valid Open -> Ready transition.
	ready, err := svc.TransitionState(ctx, created.ID, created.Audit.RowVersion, domain.StateReady, "packed", "bob@example.com (spnego)")
	if err != nil || ready.State != domain.StateReady {
		t.Fatalf("Open->Ready = (%+v, %v)", ready, err)
	}

	// Stale rowversion must fail with ErrConflict.
	if _, staleErr := svc.TransitionState(ctx, created.ID, created.Audit.RowVersion, domain.StateCancelled, "stale", "eve"); !errors.Is(staleErr, domain.ErrConflict) {
		t.Fatalf("stale transition err = %v, want ErrConflict", staleErr)
	}

	logs, err := cs.ListConsignmentLogs(ctx, created.ID)
	if err != nil || len(logs) != 2 {
		t.Fatalf("ListConsignmentLogs = (%d rows, %v), want 2", len(logs), err)
	}
	if logBuf.Len() == 0 {
		t.Fatal("expected structured audit log output")
	}
}

func TestBulkSerialNumbersAndPackingTreeInvariants(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	svc, _, _ := newTestService(ctx, t)

	itemGUID := "11111111-1111-1111-1111-111111111111"
	added, err := svc.BulkAddSerialNumbers(ctx, itemGUID, "SN-001\nSN-002, SN-003;", true, "op")
	if err != nil || len(added) != 3 {
		t.Fatalf("BulkAddSerialNumbers = (%d, %v), want 3", len(added), err)
	}

	// Duplicate within batch rejected.
	if _, dupErr := svc.BulkAddSerialNumbers(ctx, itemGUID, "SN-004\nsn-004", false, "op"); !errors.Is(dupErr, domain.ErrConflict) {
		t.Fatalf("in-batch dup err = %v, want ErrConflict", dupErr)
	}

	// Duplicate against persisted serial rejected.
	if _, dupErr := svc.BulkAddSerialNumbers(ctx, itemGUID, "SN-005\nSN-002", false, "op"); !errors.Is(dupErr, domain.ErrConflict) {
		t.Fatalf("existing dup err = %v, want ErrConflict", dupErr)
	}

	// Packing tree invariants: root -> child OK; orphan or skipped level rejected.
	owner := "22222222-2222-2222-2222-222222222222"
	root, err := svc.AddPackingNode(ctx, domain.Packing{
		Company: "001", OwnerGUID: owner, Level: 0, PackingCode: "PALLET", Count: 1, Quantity: mustDec(t, "1"),
	}, "op")
	if err != nil {
		t.Fatalf("AddPackingNode root: %v", err)
	}
	if _, cErr := svc.AddPackingNode(ctx, domain.Packing{
		Company: "001", OwnerGUID: owner, ParentGUID: root.GUID, Level: 1, PackingCode: "BOX", Count: 2, Quantity: mustDec(t, "2"),
	}, "op"); cErr != nil {
		t.Fatalf("AddPackingNode child: %v", cErr)
	}
	if _, badErr := svc.AddPackingNode(ctx, domain.Packing{
		Company: "001", OwnerGUID: owner, ParentGUID: root.GUID, Level: 2, PackingCode: "BAD", Count: 1, Quantity: mustDec(t, "1"),
	}, "op"); !errors.Is(badErr, domain.ErrValidation) {
		t.Fatalf("skipped level err = %v, want ErrValidation", badErr)
	}
	if _, orphanErr := svc.AddPackingNode(ctx, domain.Packing{
		Company: "001", OwnerGUID: owner, ParentGUID: "missing-parent", Level: 1, PackingCode: "ORPHAN", Count: 1, Quantity: mustDec(t, "1"),
	}, "op"); !errors.Is(orphanErr, domain.ErrValidation) {
		t.Fatalf("orphan parent err = %v, want ErrValidation", orphanErr)
	}
}

type countingRoutingReader struct {
	rules        []domain.ForwarderRouting
	tiers        []domain.ForwarderZoneCost
	routingCalls atomic.Int32
	costCalls    atomic.Int32
}

func (r *countingRoutingReader) ListForwarderRouting(_ context.Context, _, _ string) ([]domain.ForwarderRouting, error) {
	r.routingCalls.Add(1)
	time.Sleep(15 * time.Millisecond)
	return r.rules, nil
}

func (r *countingRoutingReader) ListForwarderZoneCosts(_ context.Context, _ int, _ string) ([]domain.ForwarderZoneCost, error) {
	r.costCalls.Add(1)
	return r.tiers, nil
}

func TestRoutingCacheSingleflightSpecificityAndInvalidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	validFrom := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	reader := &countingRoutingReader{
		rules: []domain.ForwarderRouting{
			{GUID: "g-broad", Company: "001", Forwarder: "DHL", CountryISO: "DE", ValidFrom: validFrom, ZipFrom: "60000", ZipTo: "69999", RoutingNumber: "BROAD"},
			{GUID: "g-narrow", Company: "001", Forwarder: "DHL", CountryISO: "DE", ValidFrom: validFrom, ZipFrom: "63200", ZipTo: "63299", RoutingNumber: "NARROW"},
		},
		tiers: []domain.ForwarderZoneCost{
			{ID: 1, ForwarderZoneID: 10, ServiceType: "EXPRESS", ValueFrom: mustDec(t, "0"), ValueTo: mustDec(t, "50"), Price: mustDec(t, "15.00"), PriceAdd: mustDec(t, "2.50")},
		},
	}

	cache := dispatch.NewRoutingCache(reader, time.Minute, nil)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			got, err := cache.ResolveRouting(ctx, "001", "DE", "63225", time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC))
			if err != nil || len(got) != 2 || got[0].RoutingNumber != "NARROW" {
				t.Errorf("ResolveRouting = (%+v, %v)", got, err)
			}
		})
	}
	wg.Wait()

	if calls := reader.routingCalls.Load(); calls != 1 {
		t.Fatalf("routing reader calls = %d, want 1 (singleflight + cache)", calls)
	}

	cache.InvalidateRouting("001", "DE")
	if _, err := cache.ResolveRouting(ctx, "001", "DE", "63225", time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("ResolveRouting after invalidate: %v", err)
	}
	if calls := reader.routingCalls.Load(); calls != 2 {
		t.Fatalf("routing reader calls after invalidate = %d, want 2", calls)
	}

	tier, total, err := cache.ResolveZoneCost(ctx, 10, "EXPRESS", mustDec(t, "25"), mustDec(t, "0"))
	if err != nil || tier.ID != 1 || total.String() != "17.5000" {
		t.Fatalf("ResolveZoneCost = (%+v, %v, %v), want 17.5000", tier, total, err)
	}
}

func TestServiceWriteThroughCacheInvalidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	svc, _, _ := newTestService(ctx, t)
	day := time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC)

	// Populate empty cache entry first.
	initial, err := svc.RoutingCache().ResolveRouting(ctx, "001", "DE", "63225", day)
	if err != nil || len(initial) != 0 {
		t.Fatalf("initial ResolveRouting = (%d, %v), want 0", len(initial), err)
	}

	// Write through Service -> must invalidate cache immediately.
	if _, cErr := svc.CreateForwarderRouting(ctx, domain.ForwarderRouting{
		Company: "001", Forwarder: "DHL", CountryISO: "DE",
		ValidFrom: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC),
		ZipFrom:   "63000", ZipTo: "63999", RoutingNumber: "R-63",
	}, "admin"); cErr != nil {
		t.Fatalf("CreateForwarderRouting: %v", cErr)
	}

	after, err := svc.RoutingCache().ResolveRouting(ctx, "001", "DE", "63225", day)
	if err != nil || len(after) != 1 || after[0].RoutingNumber != "R-63" {
		t.Fatalf("after write-through ResolveRouting = (%+v, %v)", after, err)
	}

	if _, zErr := svc.CreateForwarderZoneCost(ctx, domain.ForwarderZoneCost{
		ForwarderZoneID: 7, ServiceType: "STD", ValueFrom: mustDec(t, "0"), ValueTo: mustDec(t, "100"), Price: mustDec(t, "12.00"),
	}, "admin"); zErr != nil {
		t.Fatalf("CreateForwarderZoneCost: %v", zErr)
	}
	_, total, err := svc.RoutingCache().ResolveZoneCost(ctx, 7, "STD", mustDec(t, "10"), mustDec(t, "0"))
	if err != nil || total.String() != "12.0000" {
		t.Fatalf("ResolveZoneCost after create = (%v, %v)", total, err)
	}
}
