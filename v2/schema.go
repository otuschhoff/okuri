package v2

import (
	"context"
	"fmt"

	"github.com/otuschhoff/okuri/db"
)

// InitSchema creates the normalized, foreign-key-enforced okuri v2 SQLite schema idempotently.
func InitSchema(ctx context.Context, h *db.Handle) error {
	if h == nil || h.Writer() == nil {
		return db.ErrNilDB
	}
	if h.Dialect() != db.DialectSQLite {
		return fmt.Errorf("%w: v2 schema requires sqlite", db.ErrWrongDialect)
	}

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS v2_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS v2_companies (
			code TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			country_iso2 TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS v2_customers (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			canonical_key TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			street TEXT NOT NULL DEFAULT '',
			zip TEXT NOT NULL DEFAULT '',
			city TEXT NOT NULL DEFAULT '',
			country_iso2 TEXT NOT NULL DEFAULT '',
			doc_count INTEGER NOT NULL DEFAULT 0,
			raw_variant_count INTEGER NOT NULL DEFAULT 1
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_customers_name ON v2_customers(name COLLATE NOCASE)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_customers_country ON v2_customers(country_iso2)`,
		`CREATE TABLE IF NOT EXISTS v2_consignments (
			id INTEGER PRIMARY KEY,
			legacy_guid TEXT NOT NULL DEFAULT '',
			table_id TEXT NOT NULL DEFAULT '',
			company_code TEXT NOT NULL DEFAULT '',
			consignment_number INTEGER NOT NULL DEFAULT 0,
			consignment_date TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL DEFAULT '',
			main_document_id INTEGER NOT NULL DEFAULT 0,
			customer_id INTEGER REFERENCES v2_customers(id),
			customer_address_guid TEXT NOT NULL DEFAULT '',
			destination_country TEXT NOT NULL DEFAULT '',
			trade_type TEXT NOT NULL DEFAULT '',
			trade_country TEXT NOT NULL DEFAULT '',
			customer_vat TEXT NOT NULL DEFAULT '',
			supplier_gr TEXT NOT NULL DEFAULT '',
			supplier_dr TEXT NOT NULL DEFAULT '',
			document_count INTEGER NOT NULL DEFAULT 0,
			insert_user TEXT NOT NULL DEFAULT '',
			change_user TEXT NOT NULL DEFAULT '',
			version INTEGER NOT NULL DEFAULT 1
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_consignments_date ON v2_consignments(consignment_date DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_consignments_customer ON v2_consignments(customer_id)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_consignments_state ON v2_consignments(state)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_consignments_country ON v2_consignments(destination_country)`,
		`CREATE TABLE IF NOT EXISTS v2_customer_doc_links (
			customer_id INTEGER NOT NULL REFERENCES v2_customers(id),
			consignment_id INTEGER NOT NULL REFERENCES v2_consignments(id),
			PRIMARY KEY (customer_id, consignment_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_cdl_customer ON v2_customer_doc_links(customer_id)`,
		`CREATE TABLE IF NOT EXISTS v2_notes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			owner_guid TEXT NOT NULL,
			lang INTEGER NOT NULL DEFAULT 0,
			note_key TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_notes_owner ON v2_notes(owner_guid)`,
	}

	for _, stmt := range stmts {
		if _, err := h.Writer().ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("init v2 schema: %w", err)
		}
	}
	return nil
}
