package v2

import (
	"context"
	"fmt"
	"strings"

	"github.com/otuschhoff/okuri/domain"
)

const (
	actionTypeTracking     = 17
	actionTypeCarrierOrder = 20

	dhlTrackingLen    = 10
	fedexTrackingLen1 = 12
	fedexTrackingLen2 = 15
	fedexTrackingLen3 = 20
	fedexTrackingLen4 = 22
)

// CarrierOrderSummary represents a carrier/V-LOG booking order linked to a consignment.
type CarrierOrderSummary struct {
	OrderCode          string `json:"order_code"`
	ConsignmentID      int64  `json:"consignment_id"`
	ConsignmentNumber  int    `json:"consignment_number"`
	CompanyCode        string `json:"company_code"`
	DestinationCountry string `json:"destination_country"`
	CustomerID         int64  `json:"customer_id,omitempty"`
	CustomerName       string `json:"customer_name,omitempty"`
	Agent              string `json:"agent"`
	BookedAt           string `json:"booked_at"`
	TrackingID         string `json:"tracking_id,omitempty"`
}

// TrackingSummary represents a shipment/parcel tracking number linked to a consignment.
type TrackingSummary struct {
	TrackingID         string `json:"tracking_id"`
	CarrierGuess       string `json:"carrier_guess"`
	Source             string `json:"source"`
	NVE                string `json:"nve,omitempty"`
	ConsignmentID      int64  `json:"consignment_id"`
	ConsignmentNumber  int    `json:"consignment_number"`
	CompanyCode        string `json:"company_code"`
	DestinationCountry string `json:"destination_country"`
	CustomerID         int64  `json:"customer_id,omitempty"`
	CustomerName       string `json:"customer_name,omitempty"`
	Agent              string `json:"agent,omitempty"`
	LoggedAt           string `json:"logged_at"`
	CarrierOrder       string `json:"carrier_order,omitempty"`
}

// CustomerOrderSummary represents a customer PO / order number linked to consignments.
type CustomerOrderSummary struct {
	OrderNumber      string `json:"order_number"`
	Source           string `json:"source"`
	ConsignmentCount int64  `json:"consignment_count"`
	CustomerID       int64  `json:"customer_id,omitempty"`
	CustomerName     string `json:"customer_name,omitempty"`
	CompanyCode      string `json:"company_code"`
	LastOrderDate    string `json:"last_order_date"`
}

// GuessCarrier infers a carrier code ("UPS", "DHL", "FedEx") from an AWB/tracking number format.
func GuessCarrier(trackingID string) string {
	s := strings.ToUpper(strings.TrimSpace(trackingID))
	if strings.HasPrefix(s, "1Z") && len(s) >= 16 {
		return "UPS"
	}
	allDigits := len(s) > 0
	for _, r := range s {
		if r < '0' || r > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		switch len(s) {
		case dhlTrackingLen:
			return "DHL"
		case fedexTrackingLen1, fedexTrackingLen2, fedexTrackingLen3, fedexTrackingLen4:
			return "FedEx"
		}
	}
	return ""
}

// ListCarrierOrders returns carrier booking orders (action_type=20) ordered newest first.
func (s *Store) ListCarrierOrders(ctx context.Context, search string, limit, offset int, excludeCompanies ...string) ([]CarrierOrderSummary, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	offset = max(offset, 0)

	where, args := buildCarrierOrderFilter(search, excludeCompanies)
	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT TRIM(l.info) AS order_code,
			l.consignment_id,
			COALESCE(c.consignment_number, 0),
			COALESCE(c.company_code, ''),
			COALESCE(c.destination_country, ''),
			COALESCE(cu.id, 0),
			COALESCE(cu.name, ''),
			TRIM(l.username),
			MAX(l.logged_at) AS booked_at,
			COALESCE((
				SELECT TRIM(t.info) FROM consignment_logs t
				WHERE t.consignment_id = l.consignment_id AND t.action_type = %d AND LENGTH(TRIM(t.info)) >= 6
				ORDER BY t.logged_at DESC, t.id DESC LIMIT 1
			), '') AS trk
		FROM consignment_logs l
		LEFT JOIN consignments c ON c.id = l.consignment_id
		LEFT JOIN customers cu ON cu.id = c.customer_id
		%s
		GROUP BY LOWER(TRIM(l.info)), l.consignment_id
		ORDER BY booked_at DESC, l.consignment_id DESC
		LIMIT ?%d OFFSET ?%d`,
		actionTypeTracking, where, len(args)-1, len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list carrier orders: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]CarrierOrderSummary, 0, limit)
	for rows.Next() {
		var r CarrierOrderSummary
		if scanErr := rows.Scan(
			&r.OrderCode, &r.ConsignmentID, &r.ConsignmentNumber, &r.CompanyCode,
			&r.DestinationCountry, &r.CustomerID, &r.CustomerName, &r.Agent, &r.BookedAt, &r.TrackingID,
		); scanErr != nil {
			return nil, fmt.Errorf("scan carrier order: %w", scanErr)
		}
		out = append(out, r)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate carrier orders: %w", rErr)
	}
	return out, nil
}

// CountCarrierOrders returns total and search-filtered carrier order counts.
func (s *Store) CountCarrierOrders(ctx context.Context, search string, excludeCompanies ...string) (int64, int64, error) {
	baseWhere, baseArgs := buildCarrierOrderFilter("", excludeCompanies)
	where, args := buildCarrierOrderFilter(search, excludeCompanies)
	return s.countTotalAndFiltered(
		ctx,
		"carrier_orders",
		"SELECT COUNT(DISTINCT LOWER(TRIM(l.info)) || '|' || l.consignment_id) FROM consignment_logs l LEFT JOIN consignments c ON c.id = l.consignment_id LEFT JOIN customers cu ON cu.id = c.customer_id",
		baseWhere, baseArgs, search, where, args,
	)
}

func buildCarrierOrderFilter(search string, excludeCompanies []string) (string, []any) {
	args := []any{actionTypeCarrierOrder}
	conds := []string{"l.action_type = ?1", "TRIM(l.info) != ''"}
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		args = append(args, like)
		p := len(args)
		conds = append(conds, fmt.Sprintf(
			"(l.info LIKE ?%d OR l.username LIKE ?%d OR COALESCE(cu.name,'') LIKE ?%d OR CAST(COALESCE(c.consignment_number,0) AS TEXT) LIKE ?%d)",
			p, p, p, p,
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

// ListTrackingIDs returns valid tracking IDs from consignment logs (action_type=17) newest first.
func (s *Store) ListTrackingIDs(ctx context.Context, search string, limit, offset int, excludeCompanies ...string) ([]TrackingSummary, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	offset = max(offset, 0)

	where, args := buildTrackingFilter(search, excludeCompanies)
	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT TRIM(l.info) AS tracking_id,
			l.consignment_id,
			COALESCE(c.consignment_number, 0),
			COALESCE(c.company_code, ''),
			COALESCE(c.destination_country, ''),
			COALESCE(cu.id, 0),
			COALESCE(cu.name, ''),
			TRIM(l.username),
			MAX(l.logged_at) AS logged_at,
			COALESCE((
				SELECT TRIM(co.info) FROM consignment_logs co
				WHERE co.consignment_id = l.consignment_id AND co.action_type = %d AND TRIM(co.info) != ''
				ORDER BY co.logged_at DESC, co.id DESC LIMIT 1
			), '') AS carrier_order
		FROM consignment_logs l
		LEFT JOIN consignments c ON c.id = l.consignment_id
		LEFT JOIN customers cu ON cu.id = c.customer_id
		%s
		GROUP BY LOWER(TRIM(l.info)), l.consignment_id
		ORDER BY logged_at DESC, l.consignment_id DESC
		LIMIT ?%d OFFSET ?%d`,
		actionTypeCarrierOrder, where, len(args)-1, len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tracking ids: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]TrackingSummary, 0, limit)
	for rows.Next() {
		var r TrackingSummary
		if scanErr := rows.Scan(
			&r.TrackingID, &r.ConsignmentID, &r.ConsignmentNumber, &r.CompanyCode,
			&r.DestinationCountry, &r.CustomerID, &r.CustomerName, &r.Agent, &r.LoggedAt, &r.CarrierOrder,
		); scanErr != nil {
			return nil, fmt.Errorf("scan tracking id: %w", scanErr)
		}
		r.Source = "dispatch_log"
		r.CarrierGuess = GuessCarrier(r.TrackingID)
		out = append(out, r)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate tracking ids: %w", rErr)
	}
	return out, nil
}

// CountTrackingIDs returns total and search-filtered tracking ID counts.
func (s *Store) CountTrackingIDs(ctx context.Context, search string, excludeCompanies ...string) (int64, int64, error) {
	baseWhere, baseArgs := buildTrackingFilter("", excludeCompanies)
	where, args := buildTrackingFilter(search, excludeCompanies)
	return s.countTotalAndFiltered(
		ctx,
		"tracking_ids",
		"SELECT COUNT(DISTINCT LOWER(TRIM(l.info)) || '|' || l.consignment_id) FROM consignment_logs l LEFT JOIN consignments c ON c.id = l.consignment_id LEFT JOIN customers cu ON cu.id = c.customer_id",
		baseWhere, baseArgs, search, where, args,
	)
}

func buildTrackingFilter(search string, excludeCompanies []string) (string, []any) {
	args := []any{actionTypeTracking}
	// Require at least 8 chars, no spaces, and at least one digit to filter out city names/punctuation.
	conds := []string{
		"l.action_type = ?1",
		"LENGTH(TRIM(l.info)) >= 8",
		"INSTR(TRIM(l.info), ' ') = 0",
		"TRIM(l.info) GLOB '*[0-9]*'",
	}
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		args = append(args, like)
		p := len(args)
		conds = append(conds, fmt.Sprintf(
			"(l.info LIKE ?%d OR l.username LIKE ?%d OR COALESCE(cu.name,'') LIKE ?%d OR CAST(COALESCE(c.consignment_number,0) AS TEXT) LIKE ?%d)",
			p, p, p, p,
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

// ListCustomerOrdersTable returns distinct customer PO / order numbers ordered by most recent date.
func (s *Store) ListCustomerOrdersTable(ctx context.Context, search string, limit, offset int, excludeCompanies ...string) ([]CustomerOrderSummary, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	offset = max(offset, 0)

	where, args := buildCustomerOrderTableFilter(search, excludeCompanies)
	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT MIN(co.order_number) AS order_num,
			MIN(co.source) AS src,
			COUNT(DISTINCT co.consignment_id) AS cons_cnt,
			COALESCE(MAX(cu.id), 0),
			COALESCE(MAX(cu.name), ''),
			MIN(co.company_code),
			MAX(co.order_date) AS last_dt
		FROM customer_orders co
		LEFT JOIN customers cu ON cu.id = co.customer_id
		%s
		GROUP BY LOWER(co.order_number)
		ORDER BY last_dt DESC, order_num COLLATE NOCASE ASC
		LIMIT ?%d OFFSET ?%d`,
		where, len(args)-1, len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list customer orders: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]CustomerOrderSummary, 0, limit)
	for rows.Next() {
		var r CustomerOrderSummary
		if scanErr := rows.Scan(
			&r.OrderNumber, &r.Source, &r.ConsignmentCount,
			&r.CustomerID, &r.CustomerName, &r.CompanyCode, &r.LastOrderDate,
		); scanErr != nil {
			return nil, fmt.Errorf("scan customer order: %w", scanErr)
		}
		out = append(out, r)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate customer orders: %w", rErr)
	}
	return out, nil
}

// CountCustomerOrdersTable returns total and search-filtered customer order counts.
func (s *Store) CountCustomerOrdersTable(ctx context.Context, search string, excludeCompanies ...string) (int64, int64, error) {
	baseWhere, baseArgs := buildCustomerOrderTableFilter("", excludeCompanies)
	where, args := buildCustomerOrderTableFilter(search, excludeCompanies)
	return s.countTotalAndFiltered(
		ctx,
		"customer_orders",
		"SELECT COUNT(DISTINCT LOWER(co.order_number)) FROM customer_orders co LEFT JOIN customers cu ON cu.id = co.customer_id",
		baseWhere, baseArgs, search, where, args,
	)
}

// ListConsignmentsByCustomerOrder returns consignments linked to orderNumber.
func (s *Store) ListConsignmentsByCustomerOrder(ctx context.Context, orderNumber string, limit int, excludeCompanies ...string) ([]domain.Consignment, error) {
	orderNumber = strings.TrimSpace(orderNumber)
	if orderNumber == "" {
		return []domain.Consignment{}, nil
	}
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	args := []any{orderNumber}
	conds := []string{"co.order_number = ?1 COLLATE NOCASE"}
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
		FROM customer_orders co
		JOIN consignments c ON c.id = co.consignment_id
		WHERE %s
		ORDER BY c.consignment_date DESC, c.id DESC
		LIMIT ?%d`,
		strings.Join(conds, " AND "), len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list consignments by customer order: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanConsignmentRows(rows)
}

func buildCustomerOrderTableFilter(search string, excludeCompanies []string) (string, []any) {
	var args []any
	var conds []string
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		args = append(args, like)
		p := len(args)
		conds = append(conds, fmt.Sprintf("(co.order_number LIKE ?%d OR COALESCE(cu.name,'') LIKE ?%d OR co.company_code LIKE ?%d)", p, p, p))
	}
	if cleaned := cleanNonEmptyStrings(excludeCompanies); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, co := range cleaned {
			args = append(args, co)
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf("(co.company_code = '' OR co.company_code NOT IN (%s))", strings.Join(phs, ",")))
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}
