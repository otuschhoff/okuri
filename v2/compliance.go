package v2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
)

const (
	genesisAuditHash    = "0000000000000000000000000000000000000000000000000000000000000000"
	hgbRetentionYears   = 10
	anonymizedLabel     = "[ANONYMIZED]"
	defaultAuditListMax = 200
)

// ErrRetentionHold indicates a GDPR erasure request cannot proceed because the
// customer has commercial records within the 10-year HGB/AO statutory retention period
// (GDPR Art. 17(3)(b)).
var ErrRetentionHold = errors.New("customer has records within the 10-year statutory HGB/AO retention window")

// AuditLedgerEntry represents one tamper-evident row in the GoBD append-only audit_events table.
type AuditLedgerEntry struct {
	ID           int64  `json:"id"`
	TimestampUTC string `json:"timestamp_utc"`
	Actor        string `json:"actor"`
	Role         string `json:"role"`
	Action       string `json:"action"`
	Resource     string `json:"resource"`
	ResourceID   string `json:"resource_id"`
	Outcome      string `json:"outcome"`
	Detail       string `json:"detail"`
	PrevHash     string `json:"prev_hash"`
	EntryHash    string `json:"entry_hash"`
}

// AuditChainReport summarizes the result of verifying the SHA-256 hash chain over audit_events.
type AuditChainReport struct {
	Valid         bool   `json:"valid"`
	CheckedEvents int64  `json:"checked_events"`
	HeadHash      string `json:"head_hash"`
	BrokenAtID    int64  `json:"broken_at_id,omitempty"`
	Reason        string `json:"reason,omitempty"`
	VerifiedAt    string `json:"verified_at"`
}

// RetentionReport summarizes GDPR Art. 5(1)(e) / HGB 10-year statutory retention posture.
type RetentionReport struct {
	CutoffDate             string `json:"cutoff_date"`
	RetentionYears         int    `json:"retention_years"`
	TotalConsignments      int64  `json:"total_consignments"`
	ExpiredConsignments    int64  `json:"expired_consignments"`
	TotalCustomers         int64  `json:"total_customers"`
	AnonymizableCustomers  int64  `json:"anonymizable_customers"`
	AlreadyAnonymizedCount int64  `json:"already_anonymized_count"`
	GeneratedAt            string `json:"generated_at"`
}

func computeAuditEntryHash(prevHash, ts, actor, role, action, resource, resourceID, outcome, detail string) string {
	h := sha256.New()
	for _, field := range []string{prevHash, ts, actor, role, action, resource, resourceID, outcome, detail} {
		_, _ = h.Write([]byte(field))
		_, _ = h.Write([]byte{0x1f})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// AppendAuditEvent atomically appends one hash-chained GoBD audit record to audit_events.
func (s *Store) AppendAuditEvent(ctx context.Context, entry AuditLedgerEntry) (AuditLedgerEntry, error) {
	if s == nil || s.h == nil {
		return AuditLedgerEntry{}, db.ErrNilDB
	}
	ts := strings.TrimSpace(entry.TimestampUTC)
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339Nano)
	}
	actor := strings.TrimSpace(entry.Actor)
	if actor == "" {
		actor = "system"
	}
	outcome := strings.TrimSpace(entry.Outcome)
	if outcome == "" {
		outcome = "success"
	}

	var out AuditLedgerEntry
	err := db.WithTx(ctx, s.h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		prevHash := genesisAuditHash
		var lastHash string
		if qErr := tx.QueryRowContext(txCtx, `SELECT entry_hash FROM audit_events ORDER BY id DESC LIMIT 1`).Scan(&lastHash); qErr == nil && lastHash != "" {
			prevHash = lastHash
		}
		entryHash := computeAuditEntryHash(
			prevHash, ts, actor, entry.Role, entry.Action,
			entry.Resource, entry.ResourceID, outcome, entry.Detail,
		)
		res, eErr := tx.ExecContext(txCtx, `
			INSERT INTO audit_events
				(timestamp_utc, actor, role, action, resource, resource_id, outcome, detail, prev_hash, entry_hash)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10)`,
			ts, actor, entry.Role, entry.Action, entry.Resource, entry.ResourceID, outcome, entry.Detail, prevHash, entryHash,
		)
		if eErr != nil {
			return fmt.Errorf("insert audit_event: %w", eErr)
		}
		id, _ := res.LastInsertId()
		out = AuditLedgerEntry{
			ID:           id,
			TimestampUTC: ts,
			Actor:        actor,
			Role:         entry.Role,
			Action:       entry.Action,
			Resource:     entry.Resource,
			ResourceID:   entry.ResourceID,
			Outcome:      outcome,
			Detail:       entry.Detail,
			PrevHash:     prevHash,
			EntryHash:    entryHash,
		}
		return nil
	})
	if err != nil {
		return AuditLedgerEntry{}, fmt.Errorf("append audit event: %w", err)
	}
	return out, nil
}

// VerifyAuditChain recomputes every SHA-256 link in audit_events from genesis to head.
func (s *Store) VerifyAuditChain(ctx context.Context) (AuditChainReport, error) {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	if s == nil || s.h == nil {
		return AuditChainReport{}, db.ErrNilDB
	}
	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT id, timestamp_utc, actor, role, action, resource, resource_id, outcome, detail, prev_hash, entry_hash
		FROM audit_events
		ORDER BY id ASC`,
	)
	if err != nil {
		return AuditChainReport{}, fmt.Errorf("query audit_events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	expectedPrev := genesisAuditHash
	var count int64
	for rows.Next() {
		var e AuditLedgerEntry
		if scanErr := rows.Scan(
			&e.ID, &e.TimestampUTC, &e.Actor, &e.Role, &e.Action,
			&e.Resource, &e.ResourceID, &e.Outcome, &e.Detail, &e.PrevHash, &e.EntryHash,
		); scanErr != nil {
			return AuditChainReport{}, fmt.Errorf("scan audit_event: %w", scanErr)
		}
		count++
		if e.PrevHash != expectedPrev {
			return AuditChainReport{
				Valid:         false,
				CheckedEvents: count,
				HeadHash:      expectedPrev,
				BrokenAtID:    e.ID,
				Reason:        "prev_hash mismatch",
				VerifiedAt:    nowISO,
			}, nil
		}
		wantHash := computeAuditEntryHash(
			e.PrevHash, e.TimestampUTC, e.Actor, e.Role, e.Action,
			e.Resource, e.ResourceID, e.Outcome, e.Detail,
		)
		if e.EntryHash != wantHash {
			return AuditChainReport{
				Valid:         false,
				CheckedEvents: count,
				HeadHash:      expectedPrev,
				BrokenAtID:    e.ID,
				Reason:        "entry_hash mismatch",
				VerifiedAt:    nowISO,
			}, nil
		}
		expectedPrev = e.EntryHash
	}
	if rErr := rows.Err(); rErr != nil {
		return AuditChainReport{}, fmt.Errorf("iterate audit_events: %w", rErr)
	}
	return AuditChainReport{
		Valid:         true,
		CheckedEvents: count,
		HeadHash:      expectedPrev,
		VerifiedAt:    nowISO,
	}, nil
}

// ListAuditEvents returns the latest GoBD audit ledger rows newest first.
func (s *Store) ListAuditEvents(ctx context.Context, limit int) ([]AuditLedgerEntry, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultAuditListMax
	}
	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT id, timestamp_utc, actor, role, action, resource, resource_id, outcome, detail, prev_hash, entry_hash
		FROM audit_events
		ORDER BY id DESC
		LIMIT ?1`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list audit_events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]AuditLedgerEntry, 0, limit)
	for rows.Next() {
		var e AuditLedgerEntry
		if scanErr := rows.Scan(
			&e.ID, &e.TimestampUTC, &e.Actor, &e.Role, &e.Action,
			&e.Resource, &e.ResourceID, &e.Outcome, &e.Detail, &e.PrevHash, &e.EntryHash,
		); scanErr != nil {
			return nil, fmt.Errorf("scan audit_event: %w", scanErr)
		}
		out = append(out, e)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate audit_events: %w", rErr)
	}
	return out, nil
}

// GetRetentionReport computes GDPR Art. 5(1)(e) storage-limitation counts against
// the 10-year HGB/AO statutory retention horizon.
func (s *Store) GetRetentionReport(ctx context.Context) (RetentionReport, error) {
	now := time.Now().UTC()
	cutoff := now.AddDate(-hgbRetentionYears, 0, 0).Format(time.DateOnly)
	rep := RetentionReport{
		CutoffDate:     cutoff,
		RetentionYears: hgbRetentionYears,
		GeneratedAt:    now.Format(time.RFC3339),
	}
	_ = s.h.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM consignments`).Scan(&rep.TotalConsignments)
	_ = s.h.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM consignments WHERE consignment_date != '' AND consignment_date < ?1`, cutoff).Scan(&rep.ExpiredConsignments)
	_ = s.h.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM customers`).Scan(&rep.TotalCustomers)
	_ = s.h.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM customers WHERE name = ?1`, anonymizedLabel).Scan(&rep.AlreadyAnonymizedCount)
	_ = s.h.Reader().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM customers cu
		WHERE cu.name != ?1
		  AND NOT EXISTS (
			SELECT 1 FROM customer_consignments l
			JOIN consignments c ON c.id = l.consignment_id
			WHERE l.customer_id = cu.id AND c.consignment_date >= ?2
		  )`,
		anonymizedLabel, cutoff,
	).Scan(&rep.AnonymizableCustomers)
	return rep, nil
}

// AnonymizeCustomer pseudonymizes a customer record for GDPR Art. 17 erasure,
// refusing with [ErrRetentionHold] if any linked consignment falls within the
// 10-year HGB/AO statutory retention window (GDPR Art. 17(3)(b)).
func (s *Store) AnonymizeCustomer(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("%w: invalid customer id", domain.ErrValidation)
	}
	var exists int
	if err := s.h.Reader().QueryRowContext(ctx, `SELECT 1 FROM customers WHERE id = ?1`, id).Scan(&exists); err != nil {
		return fmt.Errorf("%w: customer %d", domain.ErrNotFound, id)
	}
	cutoff := time.Now().UTC().AddDate(-hgbRetentionYears, 0, 0).Format(time.DateOnly)
	var activeCount int64
	if err := s.h.Reader().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM customer_consignments l
		JOIN consignments c ON c.id = l.consignment_id
		WHERE l.customer_id = ?1 AND c.consignment_date >= ?2`,
		id, cutoff,
	).Scan(&activeCount); err != nil {
		return fmt.Errorf("check statutory retention: %w", err)
	}
	if activeCount > 0 {
		return fmt.Errorf("%w: %d active consignment(s) since %s", ErrRetentionHold, activeCount, cutoff)
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	anonKey := fmt.Sprintf("anonymized-%d", id)
	if _, err := s.h.Writer().ExecContext(ctx, `
		UPDATE customers
		SET canonical_key = ?1, name = ?2, street = '', postal_code = '', city = '', updated_at = ?3
		WHERE id = ?4`,
		anonKey, anonymizedLabel, nowISO, id,
	); err != nil {
		return fmt.Errorf("anonymize customer %d: %w", id, err)
	}
	return nil
}
