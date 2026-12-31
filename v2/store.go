package v2

import (
	"context"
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

// Status returns projection metadata and whether v2.db has been populated.
func (s *Store) Status(ctx context.Context) ProjectionStats {
	if s == nil || s.h == nil {
		return ProjectionStats{}
	}
	rows, err := s.h.Reader().QueryContext(ctx, `SELECT key, value FROM v2_meta`)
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

// ListCustomers returns deduplicated, junk-filtered customers sorted alphabetically by name.
func (s *Store) ListCustomers(ctx context.Context, search string, limit, offset int) ([]store.CustomerSummary, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	offset = max(offset, 0)

	var args []any
	where := ""
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		args = append(args, like, like, like, like, like)
		where = ` WHERE name LIKE ?1 OR street LIKE ?2 OR zip LIKE ?3 OR city LIKE ?4 OR country_iso2 LIKE ?5`
	}
	args = append(args, limit, offset)
	query := fmt.Sprintf(
		`SELECT id, name, street, zip, city, country_iso2, doc_count FROM v2_customers%s ORDER BY name COLLATE NOCASE ASC, doc_count DESC LIMIT ?%d OFFSET ?%d`,
		where, len(args)-1, len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("v2 list customers: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]store.CustomerSummary, 0, limit)
	for rows.Next() {
		var cs store.CustomerSummary
		if scanErr := rows.Scan(&cs.ID, &cs.Name, &cs.Street, &cs.Zip, &cs.City, &cs.Country, &cs.RecordCount); scanErr != nil {
			return nil, fmt.Errorf("v2 scan customer: %w", scanErr)
		}
		out = append(out, cs)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("v2 iterate customers: %w", rErr)
	}
	return out, nil
}

// CreateCustomer inserts a new normalized customer row into v2_customers.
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

	res, err := s.h.Writer().ExecContext(ctx,
		`INSERT INTO v2_customers (canonical_key, name, street, zip, city, country_iso2, doc_count, raw_variant_count)
		 VALUES (?1, ?2, ?3, ?4, ?5, ?6, 0, 1)`,
		key, name, street, zip, city, country,
	)
	if err != nil {
		return store.CustomerSummary{}, fmt.Errorf("v2 create customer: %w", err)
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

// UpdateCustomer updates an existing customer's name/address in v2_customers.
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

	res, err := s.h.Writer().ExecContext(ctx,
		`UPDATE v2_customers
		 SET canonical_key = ?1, name = ?2, street = ?3, zip = ?4, city = ?5, country_iso2 = ?6
		 WHERE id = ?7`,
		key, name, street, zip, city, country, id,
	)
	if err != nil {
		return store.CustomerSummary{}, fmt.Errorf("v2 update customer: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return store.CustomerSummary{}, fmt.Errorf("%w: customer %d", domain.ErrNotFound, id)
	}
	var docCount int64
	_ = s.h.Reader().QueryRowContext(ctx, `SELECT doc_count FROM v2_customers WHERE id = ?1`, id).Scan(&docCount)
	return store.CustomerSummary{
		ID:          id,
		Name:        name,
		Street:      street,
		Zip:         zip,
		City:        city,
		Country:     country,
		RecordCount: docCount,
	}, nil
}

// ListCustomerOrders returns consignments linked to a normalized customer.
func (s *Store) ListCustomerOrders(ctx context.Context, name, city, zip string, limit int) ([]domain.Consignment, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	args := []any{strings.TrimSpace(name)}
	conds := []string{"cu.name = ?1"}
	if c := strings.TrimSpace(city); c != "" {
		args = append(args, c)
		conds = append(conds, fmt.Sprintf("cu.city = ?%d", len(args)))
	}
	if z := strings.TrimSpace(zip); z != "" {
		args = append(args, z)
		conds = append(conds, fmt.Sprintf("cu.zip = ?%d", len(args)))
	}
	args = append(args, limit)
	query := fmt.Sprintf(`SELECT DISTINCT c.id, c.legacy_guid, c.company_code, c.consignment_number, c.consignment_date,
		c.state, c.main_document_id, c.destination_country, c.customer_vat, c.document_count
		FROM v2_consignments c
		JOIN v2_customer_doc_links l ON l.consignment_id = c.id
		JOIN v2_customers cu ON cu.id = l.customer_id
		WHERE %s
		ORDER BY c.consignment_date DESC, c.id DESC
		LIMIT ?%d`, strings.Join(conds, " AND "), len(args))

	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("v2 customer orders: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []domain.Consignment
	for rows.Next() {
		var c domain.Consignment
		var dtStr, stStr string
		if scanErr := rows.Scan(
			&c.ID, &c.GUID, &c.Company, &c.ConsignmentNumber, &dtStr,
			&stStr, &c.MainDocumentID, &c.DestinationCountry, &c.CustomerVATNumber, &c.DocumentCount,
		); scanErr != nil {
			return nil, fmt.Errorf("v2 scan customer order: %w", scanErr)
		}
		if parsed, pErr := time.Parse(time.DateOnly, dtStr); pErr == nil {
			c.ConsignmentDate = parsed
		}
		c.State = domain.ConsignmentState(stStr)
		out = append(out, c)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("v2 iterate customer orders: %w", rErr)
	}
	return out, nil
}
