package v2

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

const (
	defaultV2Limit = 100
	maxV2Limit     = 500
)

// Store serves fast, normalized read queries directly from okuri-v2.db.
type Store struct {
	h *db.Handle
}

// NewStore constructs a v2 [Store] backed by a SQLite handle.
func NewStore(h *db.Handle) *Store {
	return &Store{h: h}
}

// QueryRaw executes a read-only SQL query against the native SQLite reader pool.
func (s *Store) QueryRaw(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if s == nil || s.h == nil {
		return nil, db.ErrNilDB
	}
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("native query: %w", err)
	}
	return rows, nil
}

// Status returns projection metadata and whether v2.db has been populated.
func (s *Store) Status(ctx context.Context) ProjectionStats {
	if s == nil || s.h == nil {
		return ProjectionStats{}
	}
	rows, err := s.h.Reader().QueryContext(ctx, `SELECT key, value FROM meta`)
	if err != nil {
		return ProjectionStats{}
	}
	defer func() { _ = rows.Close() }()
	var st ProjectionStats
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) != nil {
			continue
		}
		switch k {
		case metaProjectedAt:
			st.LastProjectedAt = v
			st.Ready = v != ""
		case metaCustomersRaw:
			st.CustomersRawRows, _ = strconv.ParseInt(v, 10, 64)
		case metaCustomersClean:
			st.CustomersClean, _ = strconv.ParseInt(v, 10, 64)
		case metaCustomersJunk:
			st.CustomersFilteredJunk, _ = strconv.ParseInt(v, 10, 64)
		case metaCustomersMerge:
			st.CustomersCoalesced, _ = strconv.ParseInt(v, 10, 64)
		case metaConsignments:
			st.ConsignmentsCount, _ = strconv.ParseInt(v, 10, 64)
		case metaNotesSparse:
			st.NotesSparseCount, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	_ = rows.Err()
	return st
}

// Ready reports whether v2.db has completed at least one projection.
func (s *Store) Ready(ctx context.Context) bool {
	return s != nil && s.Status(ctx).Ready
}

// ListCustomers returns canonical (non-alias) deduplicated customers with rolled-up order counts,
// optionally excluding customers belonging exclusively to excludeCompanies.
func (s *Store) ListCustomers(ctx context.Context, search string, limit, offset int, excludeCompanies ...string) ([]store.CustomerSummary, error) {
	return s.ListCustomersMerged(ctx, search, false, limit, offset, excludeCompanies...)
}

// CountCustomers returns the unfiltered total canonical customer count (respecting excludeCompanies)
// and the count matching search.
func (s *Store) CountCustomers(ctx context.Context, search string, excludeCompanies ...string) (int64, int64, error) {
	return s.CountCustomersMerged(ctx, search, false, excludeCompanies...)
}

func (s *Store) countTotalAndFiltered(
	ctx context.Context,
	label, selectFrom, baseWhere string,
	baseArgs []any,
	search, filteredWhere string,
	filteredArgs []any,
) (int64, int64, error) {
	var total int64
	if err := s.h.Reader().QueryRowContext(ctx, selectFrom+baseWhere, baseArgs...).Scan(&total); err != nil {
		return 0, 0, fmt.Errorf("count %s: %w", label, err)
	}
	if strings.TrimSpace(search) == "" {
		return total, total, nil
	}
	var matched int64
	if err := s.h.Reader().QueryRowContext(ctx, selectFrom+filteredWhere, filteredArgs...).Scan(&matched); err != nil {
		return total, 0, fmt.Errorf("count filtered %s: %w", label, err)
	}
	return total, matched, nil
}

func buildCustomerFilter(search string, excludeCompanies []string, includeAliases bool) (string, []any) {
	var args []any
	var conds []string
	if !includeAliases {
		conds = append(conds, `NOT EXISTS (SELECT 1 FROM customer_merges cm WHERE cm.alias_key = cu.canonical_key)`)
	}
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		args = append(args, like)
		p := len(args)
		conds = append(conds, fmt.Sprintf(
			`(cu.name LIKE ?%d OR cu.street LIKE ?%d OR cu.postal_code LIKE ?%d OR cu.city LIKE ?%d OR cu.country_code LIKE ?%d
			  OR EXISTS (
				SELECT 1 FROM customer_merges cm_s
				JOIN customers ca ON ca.canonical_key = cm_s.alias_key
				WHERE cm_s.canonical_key = cu.canonical_key
				  AND (ca.name LIKE ?%d OR ca.street LIKE ?%d OR ca.postal_code LIKE ?%d OR ca.city LIKE ?%d)
			  ))`,
			p, p, p, p, p, p, p, p, p,
		))
	}
	if cleaned := cleanNonEmptyStrings(excludeCompanies); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, co := range cleaned {
			args = append(args, co)
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf(
			`(NOT EXISTS (SELECT 1 FROM customer_companies cc WHERE cc.customer_id = cu.id) OR EXISTS (SELECT 1 FROM customer_companies cc WHERE cc.customer_id = cu.id AND cc.company_code NOT IN (%s)))`,
			strings.Join(phs, ","),
		))
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func cleanNonEmptyStrings(vals []string) []string {
	var out []string
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// GetCustomerByID returns a single normalized customer by primary key ID,
// enriched with alias count and canonical master metadata if it is a merged alias.
func (s *Store) GetCustomerByID(ctx context.Context, id int64) (store.CustomerSummary, error) {
	if id <= 0 {
		return store.CustomerSummary{}, fmt.Errorf("%w: invalid customer id", domain.ErrValidation)
	}
	var cs store.CustomerSummary
	var rolled int64
	err := s.h.Reader().QueryRowContext(
		ctx,
		`SELECT cu.id, cu.name, cu.street, cu.postal_code, cu.city, cu.country_code, cu.order_count,
			MAX(
				cu.order_count + COALESCE((
					SELECT SUM(a2.order_count)
					FROM customer_merges m2
					JOIN customers a2 ON a2.canonical_key = m2.alias_key
					WHERE m2.canonical_key = cu.canonical_key
				), 0),
				(
					SELECT COUNT(DISTINCT l.consignment_id)
					FROM customer_consignments l
					JOIN customers c2 ON c2.id = l.customer_id
					WHERE c2.canonical_key = cu.canonical_key
					   OR c2.canonical_key IN (SELECT alias_key FROM customer_merges WHERE canonical_key = cu.canonical_key)
				)
			),
			(SELECT COUNT(*) FROM customer_merges m2 JOIN customers a2 ON a2.canonical_key = m2.alias_key WHERE m2.canonical_key = cu.canonical_key),
			COALESCE(cm_parent.id, 0),
			COALESCE(cm_parent.name, ''),
			COALESCE(cm_self.reason, '')
		FROM customers cu
		LEFT JOIN customer_merges cm_self ON cm_self.alias_key = cu.canonical_key
		LEFT JOIN customers cm_parent ON cm_parent.canonical_key = cm_self.canonical_key
		WHERE cu.id = ?1`,
		id,
	).Scan(&cs.ID, &cs.Name, &cs.Street, &cs.Zip, &cs.City, &cs.Country, &cs.ExactOrderCount, &rolled, &cs.AliasCount, &cs.CanonicalID, &cs.CanonicalName, &cs.AliasReason)
	if err != nil {
		return store.CustomerSummary{}, fmt.Errorf("%w: customer %d", domain.ErrNotFound, id)
	}
	if cs.CanonicalID > 0 {
		cs.RecordCount = cs.ExactOrderCount
	} else {
		cs.RecordCount = rolled
	}
	return cs, nil
}

// EnrichConsignmentRecipients populates RecipientID and canonical RecipientName on
// each consignment in items via a single batched okuri.db lookup.
func (s *Store) EnrichConsignmentRecipients(ctx context.Context, items []domain.Consignment) {
	if s == nil || s.h == nil || len(items) == 0 {
		return
	}
	phs := make([]string, len(items))
	args := make([]any, len(items))
	for i, c := range items {
		phs[i] = fmt.Sprintf("?%d", i+1)
		args[i] = c.ID
	}
	q := fmt.Sprintf(`
		SELECT c.id,
		       COALESCE(cm_parent.id, cu.id, 0),
		       COALESCE(NULLIF(cm_parent.name, ''), NULLIF(cu.name, ''), c.recipient_name, '')
		FROM consignments c
		LEFT JOIN customers cu ON cu.id = c.customer_id
		LEFT JOIN customer_merges cm ON cm.alias_key = cu.canonical_key
		LEFT JOIN customers cm_parent ON cm_parent.canonical_key = cm.canonical_key
		WHERE c.id IN (%s)`, strings.Join(phs, ","))

	rows, err := s.h.Reader().QueryContext(ctx, q, args...)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()

	type recInfo struct {
		id   int64
		name string
	}
	byID := make(map[int]recInfo, len(items))
	for rows.Next() {
		var cid int
		var rid int64
		var rname string
		if rows.Scan(&cid, &rid, &rname) == nil {
			byID[cid] = recInfo{id: rid, name: strings.TrimSpace(rname)}
		}
	}
	_ = rows.Err()

	for i := range items {
		if hit, ok := byID[items[i].ID]; ok {
			items[i].RecipientID = hit.id
			items[i].RecipientName = hit.name
		}
	}
}

// GetCustomerForConsignment returns the customer linked to consignmentID,
// annotated with CanonicalID/CanonicalName when the consignment used a merged legacy alias.
func (s *Store) GetCustomerForConsignment(ctx context.Context, consignmentID int) (store.CustomerSummary, bool) {
	if consignmentID <= 0 {
		return store.CustomerSummary{}, false
	}
	var cs store.CustomerSummary
	err := s.h.Reader().QueryRowContext(ctx, `
		SELECT cu.id, cu.name, cu.street, cu.postal_code, cu.city, cu.country_code, cu.order_count,
		       COALESCE(cm_parent.id, 0), COALESCE(cm_parent.name, ''), COALESCE(cm_self.reason, '')
		FROM customers cu
		LEFT JOIN customer_merges cm_self ON cm_self.alias_key = cu.canonical_key
		LEFT JOIN customers cm_parent ON cm_parent.canonical_key = cm_self.canonical_key
		WHERE cu.id = (
			SELECT COALESCE(
				(SELECT customer_id FROM consignments WHERE id = ?1 AND customer_id IS NOT NULL),
				(SELECT customer_id FROM customer_consignments WHERE consignment_id = ?1 LIMIT 1)
			)
		)`,
		consignmentID,
	).Scan(&cs.ID, &cs.Name, &cs.Street, &cs.Zip, &cs.City, &cs.Country, &cs.RecordCount, &cs.CanonicalID, &cs.CanonicalName, &cs.AliasReason)
	if err != nil {
		return store.CustomerSummary{}, false
	}
	return cs, true
}

// CreateCustomer inserts a new normalized customer row into customers.
func (s *Store) CreateCustomer(ctx context.Context, in store.CustomerSummary) (store.CustomerSummary, error) {
	name := collapseSpaces(in.Name)
	if name == "" {
		return store.CustomerSummary{}, fmt.Errorf("%w: customer name is required", domain.ErrValidation)
	}
	street := collapseSpaces(in.Street)
	zip := collapseSpaces(in.Zip)
	city := collapseSpaces(in.City)
	country := NormalizeCountryISO2(in.Country)
	key := CanonicalCustomerKey(name, street, zip, city, country)
	nowISO := time.Now().UTC().Format(time.RFC3339)

	res, err := s.h.Writer().ExecContext(ctx,
		`INSERT INTO customers (canonical_key, name, street, postal_code, city, country_code, order_count, merged_variant_count, created_at, updated_at)
		 VALUES (?1, ?2, ?3, ?4, ?5, ?6, 0, 1, ?7, ?8)`,
		key, name, street, zip, city, country, nowISO, nowISO,
	)
	if err != nil {
		return store.CustomerSummary{}, fmt.Errorf("create customer: %w", err)
	}
	id, _ := res.LastInsertId()
	return store.CustomerSummary{
		ID:          id,
		Name:        name,
		Street:      street,
		Zip:         zip,
		City:        city,
		Country:     country,
		RecordCount: 0,
	}, nil
}

// UpdateCustomer updates an existing customer's name/address in customers.
func (s *Store) UpdateCustomer(ctx context.Context, id int64, in store.CustomerSummary) (store.CustomerSummary, error) {
	if id <= 0 {
		return store.CustomerSummary{}, fmt.Errorf("%w: invalid customer id", domain.ErrValidation)
	}
	name := collapseSpaces(in.Name)
	if name == "" {
		return store.CustomerSummary{}, fmt.Errorf("%w: customer name is required", domain.ErrValidation)
	}
	street := collapseSpaces(in.Street)
	zip := collapseSpaces(in.Zip)
	city := collapseSpaces(in.City)
	country := NormalizeCountryISO2(in.Country)
	key := CanonicalCustomerKey(name, street, zip, city, country)
	nowISO := time.Now().UTC().Format(time.RFC3339)

	res, err := s.h.Writer().ExecContext(ctx,
		`UPDATE customers
		 SET canonical_key = ?1, name = ?2, street = ?3, postal_code = ?4, city = ?5, country_code = ?6, updated_at = ?7
		 WHERE id = ?8`,
		key, name, street, zip, city, country, nowISO, id,
	)
	if err != nil {
		return store.CustomerSummary{}, fmt.Errorf("update customer: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return store.CustomerSummary{}, fmt.Errorf("%w: customer %d", domain.ErrNotFound, id)
	}
	var orderCount int64
	_ = s.h.Reader().QueryRowContext(ctx, `SELECT order_count FROM customers WHERE id = ?1`, id).Scan(&orderCount)
	return store.CustomerSummary{
		ID:          id,
		Name:        name,
		Street:      street,
		Zip:         zip,
		City:        city,
		Country:     country,
		RecordCount: orderCount,
	}, nil
}

// ListCustomerOrders returns consignments linked to a normalized customer.
func (s *Store) ListCustomerOrders(ctx context.Context, name, city, zip string, limit int) ([]domain.Consignment, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	args := []any{strings.TrimSpace(name)}
	conds := []string{"cu.name = ?1 COLLATE NOCASE"}
	if c := strings.TrimSpace(city); c != "" {
		args = append(args, c)
		conds = append(conds, fmt.Sprintf("cu.city = ?%d", len(args)))
	}
	if z := strings.TrimSpace(zip); z != "" {
		args = append(args, z)
		conds = append(conds, fmt.Sprintf("cu.postal_code = ?%d", len(args)))
	}
	args = append(args, limit)
	query := fmt.Sprintf(`SELECT DISTINCT c.id, c.legacy_guid, c.company_code, c.consignment_number, c.consignment_date,
		c.state, c.main_document_id, c.destination_country, c.customer_vat, c.document_count
		FROM customers cu
		JOIN customer_consignments l ON l.customer_id = cu.id
		JOIN consignments c ON c.id = l.consignment_id
		WHERE %s
		ORDER BY c.consignment_date DESC, c.id DESC
		LIMIT ?%d`, strings.Join(conds, " AND "), len(args))

	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("v2 customer orders: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanConsignmentRows(rows)
}

func scanConsignmentRows(rows *sql.Rows) ([]domain.Consignment, error) {
	var out []domain.Consignment
	for rows.Next() {
		var c domain.Consignment
		var dtStr, stStr string
		if scanErr := rows.Scan(
			&c.ID, &c.GUID, &c.Company, &c.ConsignmentNumber, &dtStr,
			&stStr, &c.MainDocumentID, &c.DestinationCountry, &c.CustomerVATNumber, &c.DocumentCount,
		); scanErr != nil {
			return nil, fmt.Errorf("scan consignment row: %w", scanErr)
		}
		if parsed, pErr := time.Parse(time.DateOnly, dtStr); pErr == nil {
			c.ConsignmentDate = parsed
		}
		c.State = domain.ConsignmentState(stStr)
		out = append(out, c)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate consignment rows: %w", rErr)
	}
	return out, nil
}

// ProductSummary represents a catalog product (part) with its known metadata
// and count of consignments referencing it.
type ProductSummary struct {
	ID               int64  `json:"id"`
	PartCode         string `json:"part_code"`
	CompanyCode      string `json:"company_code"`
	Description      string `json:"description"`
	Unit             string `json:"unit"`
	Weight           string `json:"weight"`
	CommodityCode    string `json:"commodity_code"`
	ConsignmentCount int64  `json:"consignment_count"`
}

// ListProducts returns catalog products sorted by referencing consignment count descending
// (then part_code alphabetically), with optional search, company, referencedOnly, and excludeCompanies filters.
func (s *Store) ListProducts(ctx context.Context, search, company string, referencedOnly bool, limit, offset int, excludeCompanies ...string) ([]ProductSummary, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	offset = max(offset, 0)

	where, args := buildProductFilter(search, company, excludeCompanies)
	having := ""
	if referencedOnly {
		having = " HAVING COUNT(DISTINCT c.id) > 0"
	}
	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT p.id, p.part_code, p.company_code, p.description, p.unit, p.weight, p.commodity_code,
			COUNT(DISTINCT c.id) AS consignment_cnt
		FROM parts p
		LEFT JOIN document_items di ON di.part_code = p.part_code
			AND (di.company_code = '' OR di.company_code = p.company_code)
		LEFT JOIN consignments c ON c.main_document_id = di.document_id
		%s
		GROUP BY p.id
		%s
		ORDER BY consignment_cnt DESC, p.part_code COLLATE NOCASE ASC, p.company_code ASC
		LIMIT ?%d OFFSET ?%d`,
		where, having, len(args)-1, len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list products: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]ProductSummary, 0, limit)
	for rows.Next() {
		var p ProductSummary
		if scanErr := rows.Scan(
			&p.ID, &p.PartCode, &p.CompanyCode, &p.Description,
			&p.Unit, &p.Weight, &p.CommodityCode, &p.ConsignmentCount,
		); scanErr != nil {
			return nil, fmt.Errorf("scan product: %w", scanErr)
		}
		out = append(out, p)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate products: %w", rErr)
	}
	return out, nil
}

// CountProducts returns the total product count (respecting excludeCompanies)
// and the count matching search/company/referencedOnly.
func (s *Store) CountProducts(ctx context.Context, search, company string, referencedOnly bool, excludeCompanies ...string) (int64, int64, error) {
	baseWhere, baseArgs := buildProductFilter("", "", excludeCompanies)
	var total int64
	if err := s.h.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM parts p"+baseWhere, baseArgs...).Scan(&total); err != nil {
		return 0, 0, fmt.Errorf("count products: %w", err)
	}
	if strings.TrimSpace(search) == "" && strings.TrimSpace(company) == "" && !referencedOnly {
		return total, total, nil
	}
	where, args := buildProductFilter(search, company, excludeCompanies)
	var countSQL string
	if referencedOnly {
		countSQL = `SELECT COUNT(DISTINCT p.id) FROM parts p
			JOIN document_items di ON di.part_code = p.part_code
				AND (di.company_code = '' OR di.company_code = p.company_code)
			JOIN consignments c ON c.main_document_id = di.document_id` + where
	} else {
		countSQL = `SELECT COUNT(*) FROM parts p` + where
	}
	var matched int64
	if err := s.h.Reader().QueryRowContext(ctx, countSQL, args...).Scan(&matched); err != nil {
		return total, 0, fmt.Errorf("count filtered products: %w", err)
	}
	return total, matched, nil
}

func buildProductFilter(search, company string, excludeCompanies []string) (string, []any) {
	var args []any
	var conds []string
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		args = append(args, like)
		p := len(args)
		conds = append(conds, fmt.Sprintf("(p.part_code LIKE ?%d OR p.description LIKE ?%d OR p.commodity_code LIKE ?%d OR p.company_code LIKE ?%d)", p, p, p, p))
	}
	if co := strings.TrimSpace(company); co != "" {
		args = append(args, co)
		conds = append(conds, fmt.Sprintf("p.company_code = ?%d", len(args)))
	}
	if cleaned := cleanNonEmptyStrings(excludeCompanies); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, co := range cleaned {
			args = append(args, co)
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf("p.company_code NOT IN (%s)", strings.Join(phs, ",")))
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// GetProductByCode returns a single product by exact part_code (case-insensitive).
func (s *Store) GetProductByCode(ctx context.Context, code string) (ProductSummary, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return ProductSummary{}, fmt.Errorf("%w: product code is required", domain.ErrValidation)
	}
	var p ProductSummary
	err := s.h.Reader().QueryRowContext(ctx, `
		SELECT p.id, p.part_code, p.company_code, p.description, p.unit, p.weight, p.commodity_code,
			COUNT(DISTINCT c.id) AS consignment_cnt
		FROM parts p
		LEFT JOIN document_items di ON di.part_code = p.part_code
			AND (di.company_code = '' OR di.company_code = p.company_code)
		LEFT JOIN consignments c ON c.main_document_id = di.document_id
		WHERE p.part_code = ?1 COLLATE NOCASE
		GROUP BY p.id
		ORDER BY consignment_cnt DESC
		LIMIT 1`,
		code,
	).Scan(&p.ID, &p.PartCode, &p.CompanyCode, &p.Description, &p.Unit, &p.Weight, &p.CommodityCode, &p.ConsignmentCount)
	if err != nil {
		return ProductSummary{}, fmt.Errorf("%w: product %q", domain.ErrNotFound, code)
	}
	return p, nil
}

// ListProductConsignments returns consignments whose line items reference partCode,
// respecting optional companyCode and excludeCompanies filters.
func (s *Store) ListProductConsignments(ctx context.Context, partCode, companyCode string, limit int, excludeCompanies ...string) ([]domain.Consignment, error) {
	partCode = strings.TrimSpace(partCode)
	if partCode == "" {
		return []domain.Consignment{}, nil
	}
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	args := []any{partCode}
	conds := []string{"di.part_code = ?1 COLLATE NOCASE"}
	if co := strings.TrimSpace(companyCode); co != "" {
		args = append(args, co)
		conds = append(conds, fmt.Sprintf("(c.company_code = ?%d)", len(args)))
	}
	if cleaned := cleanNonEmptyStrings(excludeCompanies); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, co := range cleaned {
			args = append(args, co)
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf("c.company_code NOT IN (%s)", strings.Join(phs, ",")))
	}
	args = append(args, limit)
	query := fmt.Sprintf(`
		SELECT DISTINCT c.id, c.legacy_guid, c.company_code, c.consignment_number, c.consignment_date,
			c.state, c.main_document_id, c.destination_country, c.customer_vat, c.document_count
		FROM document_items di
		JOIN consignments c ON c.main_document_id = di.document_id
		WHERE %s
		ORDER BY c.consignment_date DESC, c.id DESC
		LIMIT ?%d`,
		strings.Join(conds, " AND "), len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list product consignments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanConsignmentRows(rows)
}

// AgentSummary represents a shipping/customs operator (handling agent) who
// performed logged actions on consignments, enriched with optional AD/Entra identity match.
type AgentSummary struct {
	Username          string `json:"username"`
	ActionCount       int64  `json:"action_count"`
	ConsignmentCount  int64  `json:"consignment_count"`
	FirstActionAt     string `json:"first_action_at"`
	LastActionAt      string `json:"last_action_at"`
	ADDisplayName     string `json:"ad_display_name,omitempty"`
	ADUPN             string `json:"ad_upn,omitempty"`
	ADEmail           string `json:"ad_email,omitempty"`
	ADSAMAccountName  string `json:"ad_sam_account_name,omitempty"`
	ADDepartment      string `json:"ad_department,omitempty"`
	ADEnabled         *bool  `json:"ad_enabled,omitempty"`
	MatchMethod       string `json:"match_method,omitempty"`
	MatchConfidence   string `json:"match_confidence,omitempty"`
	DirectorySyncedAt string `json:"directory_synced_at,omitempty"`
}

// AgentAction represents a single logged action taken by an agent on a consignment.
type AgentAction struct {
	ID                 int64  `json:"id"`
	ConsignmentID      int64  `json:"consignment_id"`
	ConsignmentNumber  int    `json:"consignment_number"`
	CompanyCode        string `json:"company_code"`
	DestinationCountry string `json:"destination_country"`
	LoggedAt           string `json:"logged_at"`
	ActionType         int    `json:"action_type"`
	Info               string `json:"info"`
	Username           string `json:"username"`
}

// ListAgents returns case-coalesced handling agents ordered by action count descending,
// optionally filtered by search and excluding actions on excludeCompanies.
func (s *Store) ListAgents(ctx context.Context, search string, limit, offset int, excludeCompanies ...string) ([]AgentSummary, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	offset = max(offset, 0)

	where, args := buildAgentFilter(search, excludeCompanies)
	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT MIN(CASE WHEN SUBSTR(TRIM(l.username),1,1) = UPPER(SUBSTR(TRIM(l.username),1,1)) THEN TRIM(l.username) ELSE TRIM(l.username) END) AS display_user,
			COUNT(*) AS action_cnt,
			COUNT(DISTINCT l.consignment_id) AS cons_cnt,
			MIN(l.logged_at) AS first_at,
			MAX(l.logged_at) AS last_at,
			COALESCE(MAX(adl.display_name), ''),
			COALESCE(MAX(adl.user_principal_name), ''),
			COALESCE(MAX(adl.email), ''),
			COALESCE(MAX(adl.sam_account_name), ''),
			COALESCE(MAX(adl.department), ''),
			COALESCE(MAX(adl.account_enabled), -1),
			COALESCE(MAX(adl.match_method), ''),
			COALESCE(MAX(adl.match_confidence), ''),
			COALESCE(MAX(adl.synced_at), '')
		FROM consignment_logs l
		LEFT JOIN consignments c ON c.id = l.consignment_id
		LEFT JOIN agent_directory_links adl ON adl.agent_key = LOWER(TRIM(l.username))
		%s
		GROUP BY LOWER(TRIM(l.username))
		ORDER BY action_cnt DESC, display_user COLLATE NOCASE ASC
		LIMIT ?%d OFFSET ?%d`,
		where, len(args)-1, len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]AgentSummary, 0, limit)
	for rows.Next() {
		var a AgentSummary
		var enabledInt int
		if scanErr := rows.Scan(
			&a.Username, &a.ActionCount, &a.ConsignmentCount, &a.FirstActionAt, &a.LastActionAt,
			&a.ADDisplayName, &a.ADUPN, &a.ADEmail, &a.ADSAMAccountName, &a.ADDepartment,
			&enabledInt, &a.MatchMethod, &a.MatchConfidence, &a.DirectorySyncedAt,
		); scanErr != nil {
			return nil, fmt.Errorf("scan agent: %w", scanErr)
		}
		if enabledInt >= 0 && a.ADSAMAccountName != "" {
			en := enabledInt == 1
			a.ADEnabled = &en
		}
		out = append(out, a)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate agents: %w", rErr)
	}
	return out, nil
}

// CountAgents returns the total distinct agent count (respecting excludeCompanies)
// and the count matching search.
func (s *Store) CountAgents(ctx context.Context, search string, excludeCompanies ...string) (int64, int64, error) {
	baseWhere, baseArgs := buildAgentFilter("", excludeCompanies)
	where, args := buildAgentFilter(search, excludeCompanies)
	return s.countTotalAndFiltered(
		ctx,
		"agents",
		"SELECT COUNT(DISTINCT LOWER(TRIM(l.username))) FROM consignment_logs l LEFT JOIN consignments c ON c.id = l.consignment_id LEFT JOIN agent_directory_links adl ON adl.agent_key = LOWER(TRIM(l.username))",
		baseWhere, baseArgs, search, where, args,
	)
}

// GetAgentByUsername returns summary stats for a single case-insensitive agent username.
func (s *Store) GetAgentByUsername(ctx context.Context, username string, excludeCompanies ...string) (AgentSummary, error) {
	u := strings.TrimSpace(username)
	if u == "" {
		return AgentSummary{}, fmt.Errorf("%w: agent username is required", domain.ErrValidation)
	}
	where, args := buildAgentFilter("", excludeCompanies)
	args = append(args, strings.ToLower(u))
	where += fmt.Sprintf(" AND LOWER(TRIM(l.username)) = ?%d", len(args))

	var a AgentSummary
	var enabledInt int
	err := s.h.Reader().QueryRowContext(ctx, `
		SELECT MIN(TRIM(l.username)), COUNT(*), COUNT(DISTINCT l.consignment_id), MIN(l.logged_at), MAX(l.logged_at),
			COALESCE(MAX(adl.display_name), ''),
			COALESCE(MAX(adl.user_principal_name), ''),
			COALESCE(MAX(adl.email), ''),
			COALESCE(MAX(adl.sam_account_name), ''),
			COALESCE(MAX(adl.department), ''),
			COALESCE(MAX(adl.account_enabled), -1),
			COALESCE(MAX(adl.match_method), ''),
			COALESCE(MAX(adl.match_confidence), ''),
			COALESCE(MAX(adl.synced_at), '')
		FROM consignment_logs l
		LEFT JOIN consignments c ON c.id = l.consignment_id
		LEFT JOIN agent_directory_links adl ON adl.agent_key = LOWER(TRIM(l.username))`+where,
		args...,
	).Scan(
		&a.Username, &a.ActionCount, &a.ConsignmentCount, &a.FirstActionAt, &a.LastActionAt,
		&a.ADDisplayName, &a.ADUPN, &a.ADEmail, &a.ADSAMAccountName, &a.ADDepartment,
		&enabledInt, &a.MatchMethod, &a.MatchConfidence, &a.DirectorySyncedAt,
	)
	if err != nil || a.Username == "" {
		return AgentSummary{}, fmt.Errorf("%w: agent %q", domain.ErrNotFound, username)
	}
	if enabledInt >= 0 && a.ADSAMAccountName != "" {
		en := enabledInt == 1
		a.ADEnabled = &en
	}
	return a, nil
}

// ListAgentActions returns recent logged actions performed by username (case-insensitive).
func (s *Store) ListAgentActions(ctx context.Context, username string, limit int, excludeCompanies ...string) ([]AgentAction, error) {
	u := strings.TrimSpace(username)
	if u == "" {
		return []AgentAction{}, nil
	}
	if limit <= 0 || limit > maxV2Limit {
		limit = 200
	}
	where, args := buildAgentFilter("", excludeCompanies)
	args = append(args, strings.ToLower(u))
	where += fmt.Sprintf(" AND LOWER(TRIM(l.username)) = ?%d", len(args))
	args = append(args, limit)

	query := fmt.Sprintf(`
		SELECT l.id, l.consignment_id, COALESCE(c.consignment_number, 0),
			COALESCE(c.company_code, ''), COALESCE(c.destination_country, ''),
			l.logged_at, l.action_type, l.info, TRIM(l.username)
		FROM consignment_logs l
		LEFT JOIN consignments c ON c.id = l.consignment_id
		%s
		ORDER BY l.logged_at DESC, l.id DESC
		LIMIT ?%d`,
		where, len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list agent actions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]AgentAction, 0, limit)
	for rows.Next() {
		var act AgentAction
		if scanErr := rows.Scan(
			&act.ID, &act.ConsignmentID, &act.ConsignmentNumber,
			&act.CompanyCode, &act.DestinationCountry,
			&act.LoggedAt, &act.ActionType, &act.Info, &act.Username,
		); scanErr != nil {
			return nil, fmt.Errorf("scan agent action: %w", scanErr)
		}
		out = append(out, act)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate agent actions: %w", rErr)
	}
	return out, nil
}

func buildAgentFilter(search string, excludeCompanies []string) (string, []any) {
	var args []any
	conds := []string{"TRIM(l.username) != ''"}
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		args = append(args, like)
		p := len(args)
		conds = append(conds, fmt.Sprintf(
			"(l.username LIKE ?%d OR COALESCE(adl.display_name,'') LIKE ?%d OR COALESCE(adl.user_principal_name,'') LIKE ?%d OR COALESCE(adl.email,'') LIKE ?%d OR COALESCE(adl.sam_account_name,'') LIKE ?%d OR COALESCE(adl.department,'') LIKE ?%d)",
			p, p, p, p, p, p,
		))
	}
	if cleaned := cleanNonEmptyStrings(excludeCompanies); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, co := range cleaned {
			args = append(args, co)
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf("(c.company_code IS NULL OR c.company_code = '' OR c.company_code NOT IN (%s))", strings.Join(phs, ",")))
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}
