package v2_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	v2 "github.com/otuschhoff/okuri/v2"
)

func openTestNativeStore(t *testing.T) (*v2.Store, *db.Handle) {
	t.Helper()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{
		Path:         filepath.Join(t.TempDir(), "okuri.db"),
		MaxReadConns: 2,
		BusyTimeout:  time.Second,
	})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if err := v2.InitSchema(ctx, h); err != nil {
		t.Fatalf("InitSchema: %v", err)
	}
	return v2.NewStore(h), h
}

func TestAuditHashChainAndAppendOnlyTriggers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, h := openTestNativeStore(t)

	e1, err := st.AppendAuditEvent(ctx, v2.AuditLedgerEntry{
		Actor: "alice", Role: "operator", Action: "consignment.create",
		Resource: "consignment", ResourceID: "100", Outcome: "success", Detail: "created",
	})
	if err != nil {
		t.Fatalf("AppendAuditEvent 1: %v", err)
	}
	e2, err := st.AppendAuditEvent(ctx, v2.AuditLedgerEntry{
		Actor: "bob", Role: "admin", Action: "settings.read_only",
		Resource: "server", ResourceID: "read_only", Outcome: "success", Detail: "disabled",
	})
	if err != nil {
		t.Fatalf("AppendAuditEvent 2: %v", err)
	}
	if e2.PrevHash != e1.EntryHash {
		t.Fatalf("expected chained prev_hash %q, got %q", e1.EntryHash, e2.PrevHash)
	}

	rep, err := st.VerifyAuditChain(ctx)
	if err != nil || !rep.Valid || rep.CheckedEvents != 2 || rep.HeadHash != e2.EntryHash {
		t.Fatalf("unexpected verify report: %+v err=%v", rep, err)
	}

	// GoBD append-only triggers must block UPDATE and DELETE.
	if _, err := h.Writer().ExecContext(ctx, `UPDATE audit_events SET detail = 'tampered' WHERE id = ?1`, e1.ID); err == nil {
		t.Fatalf("expected UPDATE on audit_events to be aborted by GoBD trigger")
	}
	if _, err := h.Writer().ExecContext(ctx, `DELETE FROM audit_events WHERE id = ?1`, e1.ID); err == nil {
		t.Fatalf("expected DELETE on audit_events to be aborted by GoBD trigger")
	}
}

func TestWORMBlobStoreAndGDPRRetentionHold(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, h := openTestNativeStore(t)

	bs, err := v2.NewBlobStore(filepath.Join(t.TempDir(), "blobs"), st)
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}
	blob, err := bs.Put(ctx, "consignment", "889", "delivery_note", "dn-889.pdf", []byte("%PDF-1.4 test payload"))
	if err != nil {
		t.Fatalf("Put blob: %v", err)
	}
	ok, err := bs.Verify(blob.RelPath, blob.SHA256)
	if err != nil || !ok {
		t.Fatalf("expected valid blob verification, got ok=%v err=%v", ok, err)
	}

	// Insert two customers: one with a recent consignment (within 10y), one with an expired 2010 consignment.
	recentDate := time.Now().UTC().AddDate(-1, 0, 0).Format(time.DateOnly)
	_, err = h.Writer().ExecContext(ctx, `
		INSERT INTO customers (id, canonical_key, name, street, postal_code, city, country_code) VALUES
			(1, 'recent-co', 'Recent Customer GmbH', 'Main St 1', '63225', 'Langen', 'DE'),
			(2, 'old-co', 'Old Customer GmbH', 'Old St 2', '80331', 'Munich', 'DE');
		INSERT INTO consignments (id, consignment_date, customer_id) VALUES
			(10, ?1, 1),
			(11, '2010-05-01', 2);
		INSERT INTO customer_consignments (customer_id, consignment_id) VALUES (1, 10), (2, 11);
	`, recentDate)
	if err != nil {
		t.Fatalf("seed customers: %v", err)
	}

	// Customer 1 must be protected by 10-year HGB/AO retention hold.
	if aErr := st.AnonymizeCustomer(ctx, 1); !errors.Is(aErr, v2.ErrRetentionHold) {
		t.Fatalf("expected ErrRetentionHold for recent customer, got %v", aErr)
	}
	// Customer 2 (2010 consignment, >10y old) must anonymize cleanly.
	if aErr := st.AnonymizeCustomer(ctx, 2); aErr != nil {
		t.Fatalf("expected expired customer to anonymize, got %v", aErr)
	}
	got, err := st.GetCustomerByID(ctx, 2)
	if err != nil || got.Name != "[ANONYMIZED]" || got.Street != "" {
		t.Fatalf("unexpected anonymized customer: %+v err=%v", got, err)
	}

	rep, err := st.GetRetentionReport(ctx)
	if err != nil || rep.ExpiredConsignments != 1 || rep.AlreadyAnonymizedCount != 1 {
		t.Fatalf("unexpected retention report: %+v err=%v", rep, err)
	}
}
