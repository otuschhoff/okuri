package v2

import (
	"context"
	"fmt"

	"github.com/otuschhoff/okuri/db"
)

// InitSchema creates the normalized, STRICT, foreign-key-enforced native okuri SQLite schema idempotently.
func InitSchema(ctx context.Context, h *db.Handle) error {
	if h == nil || h.Writer() == nil {
		return db.ErrNilDB
	}
	if h.Dialect() != db.DialectSQLite {
		return fmt.Errorf("%w: native schema requires sqlite", db.ErrWrongDialect)
	}

	// Drop superseded v2_-prefixed tables from earlier pre-cutover projections if present.
	legacyPrefixed := []string{
		`DROP TABLE IF EXISTS v2_customer_doc_links`,
		`DROP TABLE IF EXISTS v2_consignments`,
		`DROP TABLE IF EXISTS v2_customers`,
		`DROP TABLE IF EXISTS v2_companies`,
		`DROP TABLE IF EXISTS v2_notes`,
		`DROP TABLE IF EXISTS v2_document_items`,
		`DROP TABLE IF EXISTS v2_serial_numbers`,
		`DROP TABLE IF EXISTS v2_packing_data`,
		`DROP TABLE IF EXISTS v2_packing`,
		`DROP TABLE IF EXISTS v2_consignment_logs`,
		`DROP TABLE IF EXISTS v2_parts`,
		`DROP TABLE IF EXISTS v2_commodity_codes`,
		`DROP TABLE IF EXISTS v2_pref_parts`,
		`DROP TABLE IF EXISTS v2_bom_lines`,
		`DROP TABLE IF EXISTS v2_zone_costs`,
		`DROP TABLE IF EXISTS v2_meta`,
	}
	for _, stmt := range legacyPrefixed {
		if _, err := h.Writer().ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("drop legacy prefixed table: %w", err)
		}
	}

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		) STRICT, WITHOUT ROWID`,

		`CREATE TABLE IF NOT EXISTS companies (
			code TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			country_code TEXT NOT NULL DEFAULT ''
		) STRICT, WITHOUT ROWID`,

		`CREATE TABLE IF NOT EXISTS customers (
			id INTEGER PRIMARY KEY,
			canonical_key TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			street TEXT NOT NULL DEFAULT '',
			postal_code TEXT NOT NULL DEFAULT '',
			city TEXT NOT NULL DEFAULT '',
			country_code TEXT NOT NULL DEFAULT '',
			order_count INTEGER NOT NULL DEFAULT 0,
			merged_variant_count INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_customers_name_orders ON customers(name COLLATE NOCASE ASC, order_count DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_customers_country ON customers(country_code)`,

		`CREATE TABLE IF NOT EXISTS consignments (
			id INTEGER PRIMARY KEY,
			legacy_guid TEXT NOT NULL DEFAULT '',
			table_id TEXT NOT NULL DEFAULT '',
			company_code TEXT NOT NULL DEFAULT '',
			consignment_number INTEGER NOT NULL DEFAULT 0,
			consignment_date TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL DEFAULT '',
			main_document_id INTEGER NOT NULL DEFAULT 0,
			customer_id INTEGER REFERENCES customers(id) ON DELETE SET NULL,
			customer_address_guid TEXT NOT NULL DEFAULT '',
			recipient_name TEXT NOT NULL DEFAULT '',
			recipient_street TEXT NOT NULL DEFAULT '',
			recipient_postal_code TEXT NOT NULL DEFAULT '',
			recipient_city TEXT NOT NULL DEFAULT '',
			recipient_country TEXT NOT NULL DEFAULT '',
			classification TEXT NOT NULL DEFAULT 'standard',
			destination_country TEXT NOT NULL DEFAULT '',
			trade_type TEXT NOT NULL DEFAULT '',
			trade_country TEXT NOT NULL DEFAULT '',
			customer_vat TEXT NOT NULL DEFAULT '',
			supplier_gr TEXT NOT NULL DEFAULT '',
			supplier_dr TEXT NOT NULL DEFAULT '',
			document_count INTEGER NOT NULL DEFAULT 0,
			created_by TEXT NOT NULL DEFAULT '',
			updated_by TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			version INTEGER NOT NULL DEFAULT 1
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_consignments_date ON consignments(consignment_date DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_consignments_customer ON consignments(customer_id)`,
		`CREATE INDEX IF NOT EXISTS idx_consignments_state ON consignments(state)`,
		`CREATE INDEX IF NOT EXISTS idx_consignments_country ON consignments(destination_country)`,
		`CREATE INDEX IF NOT EXISTS idx_consignments_number ON consignments(consignment_number)`,
		`CREATE INDEX IF NOT EXISTS idx_consignments_guid ON consignments(legacy_guid)`,
		`CREATE INDEX IF NOT EXISTS idx_consignments_main_doc ON consignments(main_document_id)`,

		`CREATE TABLE IF NOT EXISTS customer_consignments (
			customer_id INTEGER NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
			consignment_id INTEGER NOT NULL REFERENCES consignments(id) ON DELETE CASCADE,
			PRIMARY KEY (customer_id, consignment_id)
		) STRICT, WITHOUT ROWID`,

		`CREATE TABLE IF NOT EXISTS customer_companies (
			customer_id INTEGER NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
			company_code TEXT NOT NULL,
			PRIMARY KEY (customer_id, company_code)
		) STRICT, WITHOUT ROWID`,

		`CREATE TABLE IF NOT EXISTS notes (
			id INTEGER PRIMARY KEY,
			owner_guid TEXT NOT NULL,
			language_id INTEGER NOT NULL DEFAULT 0,
			note_key TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_notes_owner ON notes(owner_guid)`,

		`CREATE TABLE IF NOT EXISTS document_items (
			id INTEGER PRIMARY KEY,
			legacy_guid TEXT NOT NULL DEFAULT '',
			company_code TEXT NOT NULL DEFAULT '',
			document_id INTEGER NOT NULL DEFAULT 0,
			item_number TEXT NOT NULL DEFAULT '',
			part_code TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			quantity TEXT NOT NULL DEFAULT '',
			unit TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_document_items_document ON document_items(document_id)`,
		`CREATE INDEX IF NOT EXISTS idx_document_items_part ON document_items(part_code)`,

		`CREATE TABLE IF NOT EXISTS serial_numbers (
			id INTEGER PRIMARY KEY,
			legacy_guid TEXT NOT NULL UNIQUE,
			item_guid TEXT NOT NULL DEFAULT '',
			serial_number TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_serial_numbers_item ON serial_numbers(item_guid)`,

		`CREATE TABLE IF NOT EXISTS packing_units (
			id INTEGER PRIMARY KEY,
			legacy_guid TEXT NOT NULL UNIQUE,
			company_code TEXT NOT NULL DEFAULT '',
			owner_guid TEXT NOT NULL DEFAULT '',
			parent_guid TEXT NOT NULL DEFAULT '',
			level INTEGER NOT NULL DEFAULT 0,
			packing_code TEXT NOT NULL DEFAULT '',
			sequence_no INTEGER NOT NULL DEFAULT 0,
			count INTEGER NOT NULL DEFAULT 0,
			gross_weight TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_packing_units_owner ON packing_units(owner_guid)`,

		`CREATE TABLE IF NOT EXISTS packing_labels (
			id INTEGER PRIMARY KEY,
			legacy_guid TEXT NOT NULL DEFAULT '',
			packing_guid TEXT NOT NULL DEFAULT '',
			nve TEXT NOT NULL DEFAULT '',
			label TEXT NOT NULL DEFAULT '',
			tracking_number TEXT NOT NULL DEFAULT '',
			sequence_no INTEGER NOT NULL DEFAULT 0
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_packing_labels_unit ON packing_labels(packing_guid)`,
		`CREATE INDEX IF NOT EXISTS idx_packing_labels_tracking ON packing_labels(tracking_number)`,

		`CREATE TABLE IF NOT EXISTS consignment_logs (
			id INTEGER PRIMARY KEY,
			consignment_id INTEGER NOT NULL DEFAULT 0,
			logged_at TEXT NOT NULL DEFAULT '',
			action_type INTEGER NOT NULL DEFAULT 0,
			info TEXT NOT NULL DEFAULT '',
			username TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_consignment_logs_consignment ON consignment_logs(consignment_id)`,
		`CREATE INDEX IF NOT EXISTS idx_consignment_logs_cons_action ON consignment_logs(consignment_id, action_type)`,
		`CREATE INDEX IF NOT EXISTS idx_consignment_logs_action ON consignment_logs(action_type, logged_at DESC)`,

		`CREATE TABLE IF NOT EXISTS customer_orders (
			id INTEGER PRIMARY KEY,
			order_number TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT '',
			consignment_id INTEGER NOT NULL DEFAULT 0,
			customer_id INTEGER REFERENCES customers(id) ON DELETE SET NULL,
			company_code TEXT NOT NULL DEFAULT '',
			order_date TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_customer_orders_number ON customer_orders(order_number COLLATE NOCASE)`,
		`CREATE INDEX IF NOT EXISTS idx_customer_orders_consignment ON customer_orders(consignment_id)`,
		`CREATE INDEX IF NOT EXISTS idx_customer_orders_customer ON customer_orders(customer_id)`,

		`CREATE TABLE IF NOT EXISTS tracking_events (
			id INTEGER PRIMARY KEY,
			tracking_id TEXT NOT NULL,
			carrier TEXT NOT NULL DEFAULT '',
			event_time TEXT NOT NULL DEFAULT '',
			status_code TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			location TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'carrier_api',
			fetched_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tracking_id, event_time, status_code, description)
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_tracking_events_id ON tracking_events(tracking_id, event_time DESC)`,

		`CREATE TABLE IF NOT EXISTS tracking_sync_state (
			tracking_id TEXT PRIMARY KEY,
			carrier TEXT NOT NULL DEFAULT '',
			last_attempt_at TEXT NOT NULL DEFAULT '',
			last_status TEXT NOT NULL DEFAULT '',
			delivered INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT ''
		) STRICT, WITHOUT ROWID`,

		`CREATE TABLE IF NOT EXISTS parts (
			id INTEGER PRIMARY KEY,
			company_code TEXT NOT NULL DEFAULT '',
			part_code TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			unit TEXT NOT NULL DEFAULT '',
			weight TEXT NOT NULL DEFAULT '',
			commodity_code TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_parts_company_code ON parts(company_code, part_code)`,

		`CREATE TABLE IF NOT EXISTS commodity_codes (
			id INTEGER PRIMARY KEY,
			legacy_guid TEXT NOT NULL UNIQUE,
			code TEXT NOT NULL DEFAULT '',
			duty_unit TEXT NOT NULL DEFAULT '',
			identification TEXT NOT NULL DEFAULT '',
			valid_from TEXT NOT NULL DEFAULT '',
			valid_to TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_commodity_codes_code ON commodity_codes(code)`,

		`CREATE TABLE IF NOT EXISTS preference_parts (
			id INTEGER PRIMARY KEY,
			company_code TEXT NOT NULL DEFAULT '',
			part_code TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			commodity_code TEXT NOT NULL DEFAULT '',
			price TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_preference_parts_company_code ON preference_parts(company_code, part_code)`,

		`CREATE TABLE IF NOT EXISTS bom_lines (
			id INTEGER PRIMARY KEY,
			owner_id INTEGER NOT NULL DEFAULT 0,
			company_code TEXT NOT NULL DEFAULT '',
			supplier TEXT NOT NULL DEFAULT '',
			supplier_part TEXT NOT NULL DEFAULT '',
			commodity_code TEXT NOT NULL DEFAULT '',
			demand_qty TEXT NOT NULL DEFAULT '',
			unit_price TEXT NOT NULL DEFAULT '',
			unit TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_bom_lines_owner ON bom_lines(owner_id)`,

		`CREATE TABLE IF NOT EXISTS zone_costs (
			id INTEGER PRIMARY KEY,
			forwarder_zone_id INTEGER NOT NULL DEFAULT 0,
			service_type TEXT NOT NULL DEFAULT '',
			value_from REAL NOT NULL DEFAULT 0,
			value_to REAL NOT NULL DEFAULT 0,
			price TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_zone_costs_lookup ON zone_costs(forwarder_zone_id, service_type, value_from)`,

		`CREATE TABLE IF NOT EXISTS carrier_list_zones (
			carrier TEXT NOT NULL,
			origin_country TEXT NOT NULL,
			dest_country TEXT NOT NULL,
			service_group TEXT NOT NULL,
			zone TEXT NOT NULL,
			source_label TEXT NOT NULL DEFAULT '',
			effective_date TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (carrier, origin_country, dest_country, service_group)
		) STRICT, WITHOUT ROWID`,
		`CREATE INDEX IF NOT EXISTS idx_carrier_list_zones_lane ON carrier_list_zones(origin_country, dest_country, carrier)`,

		`CREATE TABLE IF NOT EXISTS carrier_list_rates (
			id INTEGER PRIMARY KEY,
			carrier TEXT NOT NULL,
			origin_country TEXT NOT NULL,
			service_code TEXT NOT NULL,
			service_name TEXT NOT NULL,
			service_group TEXT NOT NULL,
			zone TEXT NOT NULL,
			min_weight_kg REAL NOT NULL DEFAULT 0,
			max_weight_kg REAL NOT NULL DEFAULT 0,
			min_parcels INTEGER NOT NULL DEFAULT 0,
			max_parcels INTEGER NOT NULL DEFAULT 0,
			price REAL NOT NULL,
			per_kg INTEGER NOT NULL DEFAULT 0,
			min_price REAL NOT NULL DEFAULT 0,
			currency TEXT NOT NULL DEFAULT 'EUR',
			transit_days INTEGER NOT NULL DEFAULT 0,
			time_definite TEXT NOT NULL DEFAULT '',
			customs_included INTEGER NOT NULL DEFAULT 1,
			tracking_level TEXT NOT NULL DEFAULT 'full',
			source_label TEXT NOT NULL DEFAULT '',
			effective_date TEXT NOT NULL DEFAULT '',
			UNIQUE(carrier, origin_country, service_code, zone, min_weight_kg, max_weight_kg, min_parcels, max_parcels, per_kg)
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_carrier_list_rates_lookup ON carrier_list_rates(carrier, origin_country, service_group, zone, per_kg, max_weight_kg)`,

		`CREATE TABLE IF NOT EXISTS audit_events (
			id INTEGER PRIMARY KEY,
			timestamp_utc TEXT NOT NULL,
			actor TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL,
			resource TEXT NOT NULL DEFAULT '',
			resource_id TEXT NOT NULL DEFAULT '',
			outcome TEXT NOT NULL DEFAULT 'success',
			detail TEXT NOT NULL DEFAULT '',
			prev_hash TEXT NOT NULL,
			entry_hash TEXT NOT NULL UNIQUE
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_ts ON audit_events(timestamp_utc DESC, id DESC)`,
		`CREATE TRIGGER IF NOT EXISTS trg_audit_events_no_update
			BEFORE UPDATE ON audit_events
			BEGIN SELECT RAISE(ABORT, 'audit_events is append-only (GoBD)'); END`,
		`CREATE TRIGGER IF NOT EXISTS trg_audit_events_no_delete
			BEFORE DELETE ON audit_events
			BEGIN SELECT RAISE(ABORT, 'audit_events is append-only (GoBD)'); END`,

		`CREATE TABLE IF NOT EXISTS voucher_blobs (
			id INTEGER PRIMARY KEY,
			sha256 TEXT NOT NULL,
			entity_type TEXT NOT NULL,
			entity_id TEXT NOT NULL,
			doc_type TEXT NOT NULL DEFAULT '',
			file_name TEXT NOT NULL DEFAULT '',
			rel_path TEXT NOT NULL,
			size_bytes INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			UNIQUE(sha256, entity_type, entity_id, doc_type)
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_voucher_blobs_entity ON voucher_blobs(entity_type, entity_id)`,
		`CREATE TRIGGER IF NOT EXISTS trg_voucher_blobs_no_update
			BEFORE UPDATE ON voucher_blobs
			BEGIN SELECT RAISE(ABORT, 'voucher_blobs is immutable (HGB/GoBD)'); END`,
		`CREATE TRIGGER IF NOT EXISTS trg_voucher_blobs_no_delete
			BEFORE DELETE ON voucher_blobs
			BEGIN SELECT RAISE(ABORT, 'voucher_blobs is immutable (HGB/GoBD)'); END`,

		`CREATE TABLE IF NOT EXISTS archived_shipments (
			id INTEGER PRIMARY KEY,
			external_id TEXT NOT NULL UNIQUE,
			shipment_date TEXT NOT NULL DEFAULT '',
			mandant TEXT NOT NULL DEFAULT '',
			carrier TEXT NOT NULL DEFAULT '',
			reference_1 TEXT NOT NULL DEFAULT '',
			reference_2 TEXT NOT NULL DEFAULT '',
			tracking_id TEXT NOT NULL DEFAULT '',
			recipient_name TEXT NOT NULL DEFAULT '',
			recipient_street TEXT NOT NULL DEFAULT '',
			recipient_postal_code TEXT NOT NULL DEFAULT '',
			recipient_city TEXT NOT NULL DEFAULT '',
			recipient_country TEXT NOT NULL DEFAULT '',
			gross_weight_kg REAL NOT NULL DEFAULT 0,
			closing_id TEXT NOT NULL DEFAULT '',
			consignment_id INTEGER NOT NULL DEFAULT 0,
			imported_at TEXT NOT NULL DEFAULT ''
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_archived_shipments_tracking ON archived_shipments(tracking_id)`,
		`CREATE INDEX IF NOT EXISTS idx_archived_shipments_consignment ON archived_shipments(consignment_id)`,
		`CREATE INDEX IF NOT EXISTS idx_archived_shipments_closing ON archived_shipments(closing_id)`,
		`CREATE INDEX IF NOT EXISTS idx_archived_shipments_date ON archived_shipments(shipment_date DESC)`,

		`CREATE TABLE IF NOT EXISTS archived_packages (
			id INTEGER PRIMARY KEY,
			external_id TEXT NOT NULL UNIQUE,
			shipment_external_id TEXT NOT NULL,
			tracking_id TEXT NOT NULL DEFAULT '',
			airway_bill_id TEXT NOT NULL DEFAULT '',
			weight_kg REAL NOT NULL DEFAULT 0,
			document_count INTEGER NOT NULL DEFAULT 0
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS idx_archived_packages_shipment ON archived_packages(shipment_external_id)`,
		`CREATE INDEX IF NOT EXISTS idx_archived_packages_tracking ON archived_packages(tracking_id)`,

		`CREATE TABLE IF NOT EXISTS archived_closings (
			closing_id TEXT PRIMARY KEY,
			closing_date TEXT NOT NULL DEFAULT '',
			carrier TEXT NOT NULL DEFAULT '',
			mandant TEXT NOT NULL DEFAULT '',
			shipment_count INTEGER NOT NULL DEFAULT 0,
			document_count INTEGER NOT NULL DEFAULT 0
		) STRICT, WITHOUT ROWID`,
		`CREATE INDEX IF NOT EXISTS idx_archived_closings_date ON archived_closings(closing_date DESC)`,

		`CREATE TABLE IF NOT EXISTS agent_directory_links (
			agent_key TEXT PRIMARY KEY,
			sam_account_name TEXT NOT NULL DEFAULT '',
			user_principal_name TEXT NOT NULL DEFAULT '',
			display_name TEXT NOT NULL DEFAULT '',
			email TEXT NOT NULL DEFAULT '',
			department TEXT NOT NULL DEFAULT '',
			distinguished_name TEXT NOT NULL DEFAULT '',
			account_enabled INTEGER NOT NULL DEFAULT 1,
			match_method TEXT NOT NULL DEFAULT '',
			match_confidence TEXT NOT NULL DEFAULT '',
			synced_at TEXT NOT NULL DEFAULT ''
		) STRICT, WITHOUT ROWID`,

		`CREATE TABLE IF NOT EXISTS customer_merges (
			alias_key TEXT PRIMARY KEY,
			canonical_key TEXT NOT NULL,
			reason TEXT NOT NULL DEFAULT 'typo',
			merged_by TEXT NOT NULL DEFAULT '',
			merged_at TEXT NOT NULL DEFAULT '',
			CHECK (alias_key != canonical_key)
		) STRICT, WITHOUT ROWID`,
		`CREATE INDEX IF NOT EXISTS idx_customer_merges_canonical ON customer_merges(canonical_key)`,

		`DROP VIEW IF EXISTS consignment_effective_states`,
		`CREATE VIEW consignment_effective_states AS
		 SELECT
			c.id AS consignment_id,
			c.state AS raw_state,
			CASE
				WHEN c.state = 'X' THEN 'X'
				WHEN EXISTS (
					SELECT 1 FROM tracking_sync_state ts
					WHERE ts.delivered = 1 AND (
						LOWER(ts.tracking_id) IN (
							SELECT LOWER(a.tracking_id) FROM archived_shipments a
							WHERE a.consignment_id = c.id AND a.tracking_id != ''
						)
						OR LOWER(ts.tracking_id) IN (
							SELECT LOWER(pl.tracking_number)
							FROM packing_labels pl
							JOIN packing_units pu ON pu.legacy_guid = pl.packing_guid
							WHERE pu.owner_guid = c.legacy_guid AND pl.tracking_number != ''
						)
					)
				) THEN 'D'
				WHEN c.state IN ('C', 'E') THEN c.state
				WHEN c.state IN ('V', 'S')
					OR EXISTS (
						SELECT 1 FROM consignment_logs l
						WHERE l.consignment_id = c.id AND l.action_type IN (20, 29)
					)
					OR EXISTS (
						SELECT 1 FROM archived_shipments a
						WHERE a.consignment_id = c.id
					)
					OR EXISTS (
						SELECT 1 FROM packing_labels pl
						JOIN packing_units pu ON pu.legacy_guid = pl.packing_guid
						WHERE pu.owner_guid = c.legacy_guid AND pl.tracking_number != ''
					)
				THEN 'V'
				WHEN c.state != '' THEN c.state
				ELSE 'O'
			END AS effective_state
		 FROM consignments c`,
	}

	for _, stmt := range stmts {
		if _, err := h.Writer().ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("init native schema: %w", err)
		}
	}

	// Idempotently add newly introduced snapshot/classification columns on pre-existing okuri.db files.
	alterMigrations := []string{
		`ALTER TABLE consignments ADD COLUMN recipient_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE consignments ADD COLUMN recipient_street TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE consignments ADD COLUMN recipient_postal_code TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE consignments ADD COLUMN recipient_city TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE consignments ADD COLUMN recipient_country TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE consignments ADD COLUMN classification TEXT NOT NULL DEFAULT 'standard'`,
	}
	for _, stmt := range alterMigrations {
		_, _ = h.Writer().ExecContext(ctx, stmt)
	}
	return nil
}
