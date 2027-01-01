package v2

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/jobs"
)

const (
	mssqlGUIDBytes     = 16
	v2ProjectTimeout   = 3 * time.Minute
	metaProjectedAt    = "last_projected_at"
	metaCustomersRaw   = "customers_raw"
	metaCustomersClean = "customers_clean"
	metaCustomersJunk  = "customers_filtered_junk"
	metaCustomersMerge = "customers_coalesced"
	metaConsignments   = "consignments_count"
	metaNotesSparse    = "notes_sparse_count"
)

// ProjectionStats summarizes the hygiene & deduplication outcome of a v2 projection run.
type ProjectionStats struct {
	LastProjectedAt       string `json:"last_projected_at,omitempty"`
	CustomersRawRows      int64  `json:"customers_raw_rows"`
	CustomersClean        int64  `json:"customers_clean"`
	CustomersFilteredJunk int64  `json:"customers_filtered_junk"`
	CustomersCoalesced    int64  `json:"customers_coalesced"`
	ConsignmentsCount     int64  `json:"consignments_count"`
	NotesSparseCount      int64  `json:"notes_sparse_count"`
	Ready                 bool   `json:"ready"`
}

// Projector deterministically projects legacy relational tables (from MSSQL or
// 1:1 legacy SQLite) into the normalized, deduplicated v2 SQLite database.
type Projector struct {
	source *db.Handle
	target *db.Handle
	logger *slog.Logger

	mu sync.Mutex
}

// NewProjector constructs a [Projector] targeting a SQLite v2 handle.
func NewProjector(source, target *db.Handle, logger *slog.Logger) (*Projector, error) {
	if source == nil || target == nil {
		return nil, db.ErrNilDB
	}
	if target.Dialect() != db.DialectSQLite {
		return nil, fmt.Errorf("%w: v2 projector target must be sqlite", db.ErrWrongDialect)
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Projector{source: source, target: target, logger: logger}, nil
}

// NewRefreshJob returns a scheduled [jobs.Job] that periodically refreshes v2.db.
func (p *Projector) NewRefreshJob(interval time.Duration) jobs.Job {
	return jobs.Job{
		Name:     "v2-schema-projection",
		Interval: interval,
		Timeout:  v2ProjectTimeout,
		Fn: func(ctx context.Context) error {
			_, err := p.Project(ctx)
			return err
		},
	}
}

type rawCustomerAgg struct {
	canonicalKey string
	name         string
	street       string
	zip          string
	city         string
	country      string
	owners       map[string]struct{}
	companies    map[string]struct{}
	rawVariants  int64
}

type rawConsignment struct {
	id                 int
	guid               string
	tableID            string
	company            string
	number             int
	date               string
	state              string
	mainDocID          int
	customerAddrGUID   string
	destinationCountry string
	tradeType          string
	tradeCountry       string
	customerVAT        string
	supplierGR         string
	supplierDR         string
	docCount           int
	insertUser         string
	changeUser         string
}

type rawCompany struct {
	code    string
	name    string
	country string
}

type rawNote struct {
	ownerGUID string
	lang      int
	key       string
	body      string
}

// Project reads legacy operational tables from source, applies customer hygiene
// and coalescing heuristics, and atomically replaces the normalized v2 tables.
func (p *Projector) Project(ctx context.Context) (ProjectionStats, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := InitSchema(ctx, p.target); err != nil {
		return ProjectionStats{}, err
	}

	companies := p.loadCompanies(ctx)
	consignments, err := p.loadConsignments(ctx)
	if err != nil {
		return ProjectionStats{}, err
	}
	docGUIDByID := p.loadDocumentGUIDs(ctx)
	custMap, ownerToKeys, rawRows, junkRows := p.loadAndCoalesceCustomers(ctx)
	notes := p.loadSparseNotes(ctx)

	nowStr := time.Now().UTC().Format(time.RFC3339)
	cleanCount := int64(len(custMap))
	coalesced := max(rawRows-junkRows-cleanCount, 0)
	stats := ProjectionStats{
		LastProjectedAt:       nowStr,
		CustomersRawRows:      rawRows,
		CustomersClean:        cleanCount,
		CustomersFilteredJunk: junkRows,
		CustomersCoalesced:    coalesced,
		ConsignmentsCount:     int64(len(consignments)),
		NotesSparseCount:      int64(len(notes)),
		Ready:                 true,
	}

	err = db.WithTx(ctx, p.target.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		if wErr := writeV2Snapshot(txCtx, tx, companies, custMap, ownerToKeys, docGUIDByID, consignments, notes, stats); wErr != nil {
			return wErr
		}
		if _, opsErr := p.projectOperationalTables(txCtx, tx, stats.LastProjectedAt); opsErr != nil {
			return opsErr
		}
		// Build customer_orders from dDocument PO columns and extracted note POs.
		keyToID := loadCustomerKeyMap(txCtx, tx)
		return p.projectCustomerOrders(txCtx, tx, consignments, notes, docGUIDByID, ownerToKeys, keyToID)
	})
	if err != nil {
		return ProjectionStats{}, fmt.Errorf("commit native projection: %w", err)
	}

	// Populate sqlite_stat1 cardinality statistics so the query planner selects optimal indexes.
	_, _ = p.target.Writer().ExecContext(ctx, `ANALYZE`)
	_, _ = p.target.Writer().ExecContext(ctx, `PRAGMA optimize`)

	p.logger.InfoContext(
		ctx,
		"native normalized database projected",
		"customers_raw", stats.CustomersRawRows,
		"customers_clean", stats.CustomersClean,
		"customers_junk_filtered", stats.CustomersFilteredJunk,
		"customers_coalesced", stats.CustomersCoalesced,
		"consignments", stats.ConsignmentsCount,
		"notes_sparse", stats.NotesSparseCount,
	)
	return stats, nil
}

func writeV2Snapshot(
	ctx context.Context,
	tx *sql.Tx,
	companies []rawCompany,
	custMap map[string]*rawCustomerAgg,
	ownerToKeys map[string][]string,
	docGUIDByID map[int]string,
	consignments []rawConsignment,
	notes []rawNote,
	stats ProjectionStats,
) error {
	clearStmts := []string{
		`DELETE FROM customer_consignments`,
		`DELETE FROM customer_companies`,
		`DELETE FROM consignments`,
		`DELETE FROM companies`,
		`DELETE FROM notes`,
	}
	for _, stmt := range clearStmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("clear native table: %w", err)
		}
	}

	if err := insertV2Companies(ctx, tx, companies); err != nil {
		return err
	}
	keyToID, err := insertV2Customers(ctx, tx, custMap, stats.LastProjectedAt)
	if err != nil {
		return err
	}
	if err := insertV2ConsignmentsAndLinks(ctx, tx, consignments, docGUIDByID, ownerToKeys, keyToID, custMap, stats.LastProjectedAt); err != nil {
		return err
	}
	if err := insertV2Notes(ctx, tx, notes); err != nil {
		return err
	}
	return writeV2Meta(ctx, tx, stats)
}

func insertV2Companies(ctx context.Context, tx *sql.Tx, companies []rawCompany) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO companies (code, name, country_code) VALUES (?1, ?2, ?3)`)
	if err != nil {
		return fmt.Errorf("prepare companies: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, co := range companies {
		if _, eErr := stmt.ExecContext(ctx, co.code, co.name, co.country); eErr != nil {
			return fmt.Errorf("insert company %q: %w", co.code, eErr)
		}
	}
	return nil
}

func insertV2Customers(
	ctx context.Context,
	tx *sql.Tx,
	custMap map[string]*rawCustomerAgg,
	nowISO string,
) (map[string]int64, error) {
	existing := loadCustomerKeyMap(ctx, tx)
	stmt, err := tx.PrepareContext(
		ctx,
		`INSERT INTO customers (canonical_key, name, street, postal_code, city, country_code, order_count, merged_variant_count, created_at, updated_at)
		 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10)
		 ON CONFLICT(canonical_key) DO UPDATE SET
		   name = CASE WHEN customers.name = '[ANONYMIZED]' THEN customers.name ELSE excluded.name END,
		   street = CASE WHEN customers.name = '[ANONYMIZED]' THEN customers.street ELSE excluded.street END,
		   postal_code = CASE WHEN customers.name = '[ANONYMIZED]' THEN customers.postal_code ELSE excluded.postal_code END,
		   city = CASE WHEN customers.name = '[ANONYMIZED]' THEN customers.city ELSE excluded.city END,
		   country_code = CASE WHEN customers.name = '[ANONYMIZED]' THEN customers.country_code ELSE excluded.country_code END,
		   order_count = excluded.order_count,
		   merged_variant_count = excluded.merged_variant_count,
		   updated_at = excluded.updated_at`,
	)
	if err != nil {
		return nil, fmt.Errorf("prepare customers: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	ccStmt, err := tx.PrepareContext(
		ctx,
		`INSERT OR IGNORE INTO customer_companies (customer_id, company_code) VALUES (?1, ?2)`,
	)
	if err != nil {
		return nil, fmt.Errorf("prepare customer_companies: %w", err)
	}
	defer func() { _ = ccStmt.Close() }()

	keys := make([]string, 0, len(custMap))
	for k := range custMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	keyToID := make(map[string]int64, len(custMap))
	for _, k := range keys {
		agg := custMap[k]
		res, eErr := stmt.ExecContext(
			ctx, k, agg.name, agg.street, agg.zip, agg.city, agg.country, len(agg.owners), agg.rawVariants, nowISO, nowISO,
		)
		if eErr != nil {
			return nil, fmt.Errorf("upsert customer %q: %w", agg.name, eErr)
		}
		id, existed := existing[k]
		if !existed {
			id, eErr = res.LastInsertId()
			if eErr != nil {
				return nil, fmt.Errorf("customer last insert id: %w", eErr)
			}
		}
		keyToID[k] = id
		for co := range agg.companies {
			if _, cErr := ccStmt.ExecContext(ctx, id, co); cErr != nil {
				return nil, fmt.Errorf("insert customer_company (%d,%q): %w", id, co, cErr)
			}
		}
	}
	return keyToID, nil
}

func loadCustomerKeyMap(ctx context.Context, tx *sql.Tx) map[string]int64 {
	out := make(map[string]int64)
	rows, err := tx.QueryContext(ctx, `SELECT id, canonical_key FROM customers`)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var key string
		if rows.Scan(&id, &key) == nil {
			out[key] = id
		}
	}
	_ = rows.Err()
	return out
}

func insertV2ConsignmentsAndLinks(
	ctx context.Context,
	tx *sql.Tx,
	consignments []rawConsignment,
	docGUIDByID map[int]string,
	ownerToKeys map[string][]string,
	keyToID map[string]int64,
	custMap map[string]*rawCustomerAgg,
	nowISO string,
) error {
	custByID := make(map[int64]*rawCustomerAgg, len(keyToID))
	for k, id := range keyToID {
		if agg, ok := custMap[k]; ok {
			custByID[id] = agg
		}
	}

	cStmt, err := tx.PrepareContext(
		ctx,
		`INSERT INTO consignments (
			id, legacy_guid, table_id, company_code, consignment_number, consignment_date, state,
			main_document_id, customer_id, customer_address_guid,
			recipient_name, recipient_street, recipient_postal_code, recipient_city, recipient_country,
			destination_country, trade_type, trade_country, customer_vat, supplier_gr, supplier_dr,
			document_count, created_by, updated_by, created_at, updated_at
		) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15,?16,?17,?18,?19,?20,?21,?22,?23,?24,?25,?26)`,
	)
	if err != nil {
		return fmt.Errorf("prepare consignments: %w", err)
	}
	defer func() { _ = cStmt.Close() }()

	lStmt, err := tx.PrepareContext(
		ctx,
		`INSERT OR IGNORE INTO customer_consignments (customer_id, consignment_id) VALUES (?1, ?2)`,
	)
	if err != nil {
		return fmt.Errorf("prepare customer_consignments: %w", err)
	}
	defer func() { _ = lStmt.Close() }()

	for _, c := range consignments {
		matchedCustIDs := resolveConsignmentCustomerIDs(c, docGUIDByID, ownerToKeys, keyToID)
		var primaryCustID any
		var rName, rStreet, rZip, rCity, rCountry string
		if len(matchedCustIDs) > 0 {
			primaryCustID = matchedCustIDs[0]
			if agg := custByID[matchedCustIDs[0]]; agg != nil {
				rName, rStreet, rZip, rCity, rCountry = agg.name, agg.street, agg.zip, agg.city, agg.country
			}
		}
		if _, eErr := cStmt.ExecContext(
			ctx,
			c.id, c.guid, c.tableID, c.company, c.number, c.date, c.state,
			c.mainDocID, primaryCustID, c.customerAddrGUID,
			rName, rStreet, rZip, rCity, rCountry,
			NormalizeCountryISO2(c.destinationCountry), c.tradeType, NormalizeCountryISO2(c.tradeCountry),
			c.customerVAT, c.supplierGR, c.supplierDR,
			c.docCount, c.insertUser, c.changeUser, nowISO, nowISO,
		); eErr != nil {
			return fmt.Errorf("insert consignment %d: %w", c.id, eErr)
		}
		for _, cid := range matchedCustIDs {
			if _, lErr := lStmt.ExecContext(ctx, cid, c.id); lErr != nil {
				return fmt.Errorf("insert customer_consignments (%d,%d): %w", cid, c.id, lErr)
			}
		}
	}
	return nil
}

func resolveConsignmentCustomerIDs(
	c rawConsignment,
	docGUIDByID map[int]string,
	ownerToKeys map[string][]string,
	keyToID map[string]int64,
) []int64 {
	var matched []int64
	for _, owner := range []string{docGUIDByID[c.mainDocID], c.guid} {
		if owner == "" {
			continue
		}
		for _, key := range ownerToKeys[owner] {
			if cid, ok := keyToID[key]; ok {
				matched = append(matched, cid)
			}
		}
	}
	return matched
}

func insertV2Notes(ctx context.Context, tx *sql.Tx, notes []rawNote) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO notes (owner_guid, language_id, note_key, body) VALUES (?1, ?2, ?3, ?4)`)
	if err != nil {
		return fmt.Errorf("prepare notes: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, n := range notes {
		if _, eErr := stmt.ExecContext(ctx, n.ownerGUID, n.lang, n.key, n.body); eErr != nil {
			return fmt.Errorf("insert note: %w", eErr)
		}
	}
	return nil
}

func writeV2Meta(ctx context.Context, tx *sql.Tx, s ProjectionStats) error {
	kv := [][2]string{
		{metaProjectedAt, s.LastProjectedAt},
		{metaCustomersRaw, strconv.FormatInt(s.CustomersRawRows, 10)},
		{metaCustomersClean, strconv.FormatInt(s.CustomersClean, 10)},
		{metaCustomersJunk, strconv.FormatInt(s.CustomersFilteredJunk, 10)},
		{metaCustomersMerge, strconv.FormatInt(s.CustomersCoalesced, 10)},
		{metaConsignments, strconv.FormatInt(s.ConsignmentsCount, 10)},
		{metaNotesSparse, strconv.FormatInt(s.NotesSparseCount, 10)},
	}
	for _, pair := range kv {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO meta (key, value) VALUES (?1, ?2)`, pair[0], pair[1]); err != nil {
			return fmt.Errorf("write meta %q: %w", pair[0], err)
		}
	}
	return nil
}

func (p *Projector) loadCompanies(ctx context.Context) []rawCompany {
	q := `SELECT COALESCE(c.sCompany, ''), COALESCE(a.sName1, ''), COALESCE(c.sCountry, '')
		FROM bCompany c LEFT JOIN bAddress a ON c.xidAddress = a.xidAddress`
	rows, err := p.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []rawCompany
	for rows.Next() {
		var code, name, co string
		if rows.Scan(&code, &name, &co) != nil {
			continue
		}
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		out = append(out, rawCompany{
			code:    code,
			name:    collapseSpaces(name),
			country: NormalizeCountryISO2(co),
		})
	}
	_ = rows.Err()
	return out
}

func (p *Projector) loadDocumentGUIDs(ctx context.Context) map[int]string {
	out := make(map[int]string)
	rows, err := p.source.Reader().QueryContext(ctx, `SELECT idDocument, xidDocument FROM dDocument`)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var rawGUID any
		if rows.Scan(&id, &rawGUID) != nil {
			continue
		}
		if g := formatGUID(rawGUID); g != "" {
			out[id] = g
		}
	}
	_ = rows.Err()
	return out
}

func (p *Projector) loadAndCoalesceCustomers(
	ctx context.Context,
) (map[string]*rawCustomerAgg, map[string][]string, int64, int64) {
	countryCol := "''"
	if p.source.Dialect() == db.DialectMSSQL {
		countryCol = "COALESCE(sCountry, '')"
	}
	q := `SELECT xidOwner, COALESCE(sCompany, ''), COALESCE(sName1, ''), COALESCE(sStreet1, ''), COALESCE(sZip, ''), COALESCE(sCity, ''), ` +
		countryCol + ` FROM bAddress WHERE sType IN ('D', 'I')`
	rows, err := p.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return map[string]*rawCustomerAgg{}, map[string][]string{}, 0, 0
	}
	defer func() { _ = rows.Close() }()

	custMap := make(map[string]*rawCustomerAgg)
	ownerToKeys := make(map[string][]string)
	var rawRows, junkRows int64

	for rows.Next() {
		var rawOwner any
		var company, name, street, zip, city, country string
		if rows.Scan(&rawOwner, &company, &name, &street, &zip, &city, &country) != nil {
			continue
		}
		rawRows++
		if IsJunkCustomer(name, street, zip, city) {
			junkRows++
			continue
		}
		owner := formatGUID(rawOwner)
		company = strings.TrimSpace(company)
		normCountry := NormalizeCountryISO2(country)
		key := CanonicalCustomerKey(name, street, zip, city, normCountry)

		agg, ok := custMap[key]
		if !ok {
			agg = &rawCustomerAgg{
				canonicalKey: key,
				name:         collapseSpaces(name),
				street:       collapseSpaces(street),
				zip:          collapseSpaces(zip),
				city:         collapseSpaces(city),
				country:      normCountry,
				owners:       make(map[string]struct{}),
				companies:    make(map[string]struct{}),
			}
			custMap[key] = agg
		} else {
			mergeCustomerDisplay(agg, name, street, zip, city, normCountry)
		}
		if company != "" {
			agg.companies[company] = struct{}{}
		}
		agg.rawVariants++
		if owner != "" {
			if _, seen := agg.owners[owner]; !seen {
				agg.owners[owner] = struct{}{}
				ownerToKeys[owner] = append(ownerToKeys[owner], key)
			}
		}
	}
	_ = rows.Err()
	return custMap, ownerToKeys, rawRows, junkRows
}

func mergeCustomerDisplay(agg *rawCustomerAgg, name, street, zip, city, normCountry string) {
	agg.name = ChoosePreferredDisplay(agg.name, name)
	agg.street = ChoosePreferredDisplay(agg.street, street)
	agg.zip = ChoosePreferredDisplay(agg.zip, zip)
	agg.city = ChoosePreferredDisplay(agg.city, city)
	if agg.country == "" && normCountry != "" {
		agg.country = normCountry
	}
}

func (p *Projector) loadConsignments(ctx context.Context) ([]rawConsignment, error) {
	q := `SELECT idConsignment, xidConsignment, COALESCE(sTableId, ''), COALESCE(sCompany, ''),
		COALESCE(nConsignmentNumber, 0), dConsignmentDate, COALESCE(sState, ''),
		COALESCE(idMainDocument, 0), COALESCE(sGRCustomerVATNumber, ''), xidGRCustomerAddress,
		COALESCE(sDestinationCountry, ''), COALESCE(sTradeType, ''), COALESCE(sTradeCountry, ''),
		COALESCE(sGRSupplierNumber, ''), COALESCE(sDRSupplierNumber, ''), COALESCE(nDocuments, 0),
		COALESCE(xsInsertUser, ''), COALESCE(xsChangeUser, '')
		FROM dConsignment`
	rows, err := p.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("load source consignments: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []rawConsignment
	for rows.Next() {
		var rc rawConsignment
		var rawGUID, rawDate, rawAddrGUID any
		if scanErr := rows.Scan(
			&rc.id, &rawGUID, &rc.tableID, &rc.company, &rc.number, &rawDate, &rc.state,
			&rc.mainDocID, &rc.customerVAT, &rawAddrGUID, &rc.destinationCountry,
			&rc.tradeType, &rc.tradeCountry, &rc.supplierGR, &rc.supplierDR, &rc.docCount,
			&rc.insertUser, &rc.changeUser,
		); scanErr != nil {
			return nil, fmt.Errorf("scan source consignment: %w", scanErr)
		}
		rc.guid = formatGUID(rawGUID)
		rc.customerAddrGUID = formatGUID(rawAddrGUID)
		rc.date = formatDateStr(rawDate)
		rc.company = strings.TrimSpace(rc.company)
		rc.state = strings.TrimSpace(rc.state)
		out = append(out, rc)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate source consignments: %w", rErr)
	}
	return out, nil
}

func (p *Projector) loadSparseNotes(ctx context.Context) []rawNote {
	q := `SELECT xidOwner, COALESCE(nLanguage, 0), COALESCE(sKey, ''), sText FROM dTextBlock WHERE sText IS NOT NULL`
	rows, err := p.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []rawNote
	for rows.Next() {
		var rawOwner any
		var lang int
		var key, body string
		if rows.Scan(&rawOwner, &lang, &key, &body) != nil {
			continue
		}
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		out = append(out, rawNote{
			ownerGUID: formatGUID(rawOwner),
			lang:      lang,
			key:       strings.TrimSpace(key),
			body:      body,
		})
	}
	_ = rows.Err()
	return out
}

func formatGUID(val any) string {
	switch v := val.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case []byte:
		if len(v) == mssqlGUIDBytes {
			var b [mssqlGUIDBytes]byte
			b[0], b[1], b[2], b[3] = v[3], v[2], v[1], v[0]
			b[4], b[5] = v[5], v[4]
			b[6], b[7] = v[7], v[6]
			copy(b[8:], v[8:])
			if u, err := uuid.FromBytes(b[:]); err == nil {
				return u.String()
			}
		}
		return hex.EncodeToString(v)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func formatDateStr(val any) string {
	switch v := val.(type) {
	case nil:
		return ""
	case time.Time:
		return v.UTC().Format(time.DateOnly)
	case string:
		s := strings.TrimSpace(v)
		if len(s) >= len(time.DateOnly) {
			return s[:len(time.DateOnly)]
		}
		return s
	default:
		return ""
	}
}
