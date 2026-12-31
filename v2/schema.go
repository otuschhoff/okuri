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
		`CREATE TABLE IF NOT EXISTS v2_document_items (
			id INTEGER PRIMARY KEY,
			legacy_guid TEXT NOT NULL DEFAULT '',
			company_code TEXT NOT NULL DEFAULT '',
			document_id INTEGER NOT NULL DEFAULT 0,
			item_number TEXT NOT NULL DEFAULT '',
			part_code TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			quantity TEXT NOT NULL DEFAULT '',
			quantity_unit TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_doc_items_doc ON v2_document_items(document_id)`,
		`CREATE TABLE IF NOT EXISTS v2_serial_numbers (
			guid TEXT PRIMARY KEY,
			item_guid TEXT NOT NULL DEFAULT '',
			serial_number TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_serials_item ON v2_serial_numbers(item_guid)`,
		`CREATE TABLE IF NOT EXISTS v2_packing (
			guid TEXT PRIMARY KEY,
			company_code TEXT NOT NULL DEFAULT '',
			owner_guid TEXT NOT NULL DEFAULT '',
			parent_guid TEXT NOT NULL DEFAULT '',
			level INTEGER NOT NULL DEFAULT 0,
			packing_code TEXT NOT NULL DEFAULT '',
			numeration INTEGER NOT NULL DEFAULT 0,
			count INTEGER NOT NULL DEFAULT 0,
			gross_weight TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_packing_owner ON v2_packing(owner_guid)`,
		`CREATE TABLE IF NOT EXISTS v2_packing_data (
			id INTEGER PRIMARY KEY,
			guid TEXT NOT NULL DEFAULT '',
			packing_guid TEXT NOT NULL DEFAULT '',
			nve TEXT NOT NULL DEFAULT '',
			label TEXT NOT NULL DEFAULT '',
			tracking_number TEXT NOT NULL DEFAULT '',
			numeration INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_packing_data_pkg ON v2_packing_data(packing_guid)`,
		`CREATE TABLE IF NOT EXISTS v2_consignment_logs (
			id INTEGER PRIMARY KEY,
			consignment_id INTEGER NOT NULL DEFAULT 0,
			log_date TEXT NOT NULL DEFAULT '',
			action_type INTEGER NOT NULL DEFAULT 0,
			info TEXT NOT NULL DEFAULT '',
			username TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_logs_consignment ON v2_consignment_logs(consignment_id)`,
		`CREATE TABLE IF NOT EXISTS v2_parts (
			id INTEGER PRIMARY KEY,
			company_code TEXT NOT NULL DEFAULT '',
			part_code TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			quantity_unit TEXT NOT NULL DEFAULT '',
			weight TEXT NOT NULL DEFAULT '',
			commodity_code TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_parts_code ON v2_parts(company_code, part_code)`,
		`CREATE TABLE IF NOT EXISTS v2_commodity_codes (
			guid TEXT PRIMARY KEY,
			code TEXT NOT NULL DEFAULT '',
			duty_unit TEXT NOT NULL DEFAULT '',
			identification TEXT NOT NULL DEFAULT '',
			valid_from TEXT NOT NULL DEFAULT '',
			valid_to TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_commodity_code ON v2_commodity_codes(code)`,
		`CREATE TABLE IF NOT EXISTS v2_pref_parts (
			id INTEGER PRIMARY KEY,
			company_code TEXT NOT NULL DEFAULT '',
			part_code TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			commodity_code TEXT NOT NULL DEFAULT '',
			price TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS v2_bom_lines (
			id INTEGER PRIMARY KEY,
			owner_id INTEGER NOT NULL DEFAULT 0,
			company_code TEXT NOT NULL DEFAULT '',
			supplier TEXT NOT NULL DEFAULT '',
			supplier_part TEXT NOT NULL DEFAULT '',
			commodity_code TEXT NOT NULL DEFAULT '',
			demand_qty TEXT NOT NULL DEFAULT '',
			unit_price TEXT NOT NULL DEFAULT '',
			quantity_unit TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v2_bom_owner ON v2_bom_lines(owner_id)`,
		`CREATE TABLE IF NOT EXISTS v2_zone_costs (
			id INTEGER PRIMARY KEY,
			forwarder_zone_id INTEGER NOT NULL DEFAULT 0,
			service_type TEXT NOT NULL DEFAULT '',
			value_from TEXT NOT NULL DEFAULT '',
			value_to TEXT NOT NULL DEFAULT '',
			price TEXT NOT NULL DEFAULT ''
		)`,
	}

	for _, stmt := range stmts {
		if _, err := h.Writer().ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("init v2 schema: %w", err)
		}
	}
	return nil
}
