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
	sqlActionTypePred      = "l.action_type = ?1"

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
	LatestStatus       string `json:"latest_status,omitempty"`
	EventCount         int64  `json:"event_count"`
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
		return carrierUPS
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
			return carrierDHL
		case fedexTrackingLen1, fedexTrackingLen2, fedexTrackingLen3, fedexTrackingLen4:
			return carrierFedEx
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
	conds := []string{sqlActionTypePred, "TRIM(l.info) != ''"}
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
			), '') AS carrier_order,
			COALESCE((
				SELECT te.description FROM tracking_events te
				WHERE te.tracking_id = TRIM(l.info) COLLATE NOCASE
				ORDER BY te.event_time DESC, te.id DESC LIMIT 1
			), '') AS latest_status,
			(SELECT COUNT(*) FROM tracking_events te WHERE te.tracking_id = TRIM(l.info) COLLATE NOCASE) AS ev_cnt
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
			&r.DestinationCountry, &r.CustomerID, &r.CustomerName, &r.Agent,
			&r.LoggedAt, &r.CarrierOrder, &r.LatestStatus, &r.EventCount,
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
		sqlActionTypePred,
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
	out, err := scanConsignmentRows(rows)
	if err != nil {
		return nil, err
	}
	s.EnrichConsignments(ctx, out)
	return out, nil
}

// TrackingEventRow represents a cached carrier tracking milestone stored in okuri.db.
type TrackingEventRow struct {
	ID          int64  `json:"id"`
	TrackingID  string `json:"tracking_id"`
	Carrier     string `json:"carrier"`
	EventTime   string `json:"event_time"`
	StatusCode  string `json:"status_code"`
	Description string `json:"description"`
	Location    string `json:"location"`
	Source      string `json:"source"`
	FetchedAt   string `json:"fetched_at"`
}

// ListTrackingEvents returns persisted carrier tracking milestones for trackingID newest first.
func (s *Store) ListTrackingEvents(ctx context.Context, trackingID string) ([]TrackingEventRow, error) {
	id := strings.TrimSpace(trackingID)
	if id == "" {
		return []TrackingEventRow{}, nil
	}
	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT id, tracking_id, carrier, event_time, status_code, description, location, source, fetched_at
		FROM tracking_events
		WHERE tracking_id = ?1 COLLATE NOCASE
		ORDER BY event_time DESC, id DESC`,
		id,
	)
	if err != nil {
		return nil, fmt.Errorf("list tracking events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]TrackingEventRow, 0)
	for rows.Next() {
		var ev TrackingEventRow
		if scanErr := rows.Scan(
			&ev.ID, &ev.TrackingID, &ev.Carrier, &ev.EventTime,
			&ev.StatusCode, &ev.Description, &ev.Location, &ev.Source, &ev.FetchedAt,
		); scanErr != nil {
			return nil, fmt.Errorf("scan tracking event: %w", scanErr)
		}
		out = append(out, ev)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate tracking events: %w", rErr)
	}
	return out, nil
}

// UpsertTrackingEvents idempotently stores carrier tracking milestones into tracking_events.
func (s *Store) UpsertTrackingEvents(ctx context.Context, events []TrackingEventRow) (int64, error) {
	if len(events) == 0 {
		return 0, nil
	}
	var inserted int64
	for _, ev := range events {
		res, err := s.h.Writer().ExecContext(ctx, `
			INSERT OR IGNORE INTO tracking_events
				(tracking_id, carrier, event_time, status_code, description, location, source, fetched_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)`,
			strings.TrimSpace(ev.TrackingID),
			strings.TrimSpace(ev.Carrier),
			strings.TrimSpace(ev.EventTime),
			strings.TrimSpace(ev.StatusCode),
			strings.TrimSpace(ev.Description),
			strings.TrimSpace(ev.Location),
			strings.TrimSpace(ev.Source),
			strings.TrimSpace(ev.FetchedAt),
		)
		if err != nil {
			return inserted, fmt.Errorf("upsert tracking event: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			inserted += n
		}
	}
	return inserted, nil
}

// TrackingSyncCandidate is a tracking number eligible for proactive background sync.
type TrackingSyncCandidate struct {
	TrackingID string
	Carrier    string
}

// IsDeliveredStatus reports whether a carrier status code or description marks terminal delivery.
func IsDeliveredStatus(statusCode, description string) bool {
	code := strings.ToUpper(strings.TrimSpace(statusCode))
	switch code {
	case "OK", "DL", "D", "DELIVERED":
		return true
	}
	return strings.Contains(strings.ToLower(strings.TrimSpace(description)), "delivered")
}

// RecordTrackingSync persists the outcome of a carrier tracking poll so terminal
// (delivered) shipments are not re-polled and pending ones honor a cooldown window.
func (s *Store) RecordTrackingSync(
	ctx context.Context,
	trackingID, carrier, attemptAt, lastStatus string,
	delivered bool,
	lastErr string,
) error {
	delivInt := 0
	if delivered {
		delivInt = 1
	}
	_, err := s.h.Writer().ExecContext(ctx, `
		INSERT INTO tracking_sync_state (tracking_id, carrier, last_attempt_at, last_status, delivered, last_error)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6)
		ON CONFLICT(tracking_id) DO UPDATE SET
			carrier = excluded.carrier,
			last_attempt_at = excluded.last_attempt_at,
			last_status = CASE WHEN excluded.last_status != '' THEN excluded.last_status ELSE tracking_sync_state.last_status END,
			delivered = CASE WHEN excluded.delivered = 1 THEN 1 ELSE tracking_sync_state.delivered END,
			last_error = excluded.last_error`,
		strings.TrimSpace(trackingID),
		strings.TrimSpace(carrier),
		strings.TrimSpace(attemptAt),
		strings.TrimSpace(lastStatus),
		delivInt,
		strings.TrimSpace(lastErr),
	)
	if err != nil {
		return fmt.Errorf("record tracking sync %q: %w", trackingID, err)
	}
	return nil
}

// ListPendingTrackingSync returns up to limit recent tracking IDs (logged since cutoffDate)
// that are not yet marked delivered and have not been polled since cooldownBefore.
func (s *Store) ListPendingTrackingSync(
	ctx context.Context,
	cutoffDate, cooldownBefore string,
	limit int,
	excludeCompanies ...string,
) ([]TrackingSyncCandidate, error) {
	if limit <= 0 {
		limit = 25
	}
	args := []any{actionTypeTracking, cutoffDate, cooldownBefore}
	conds := []string{
		sqlActionTypePred,
		"LENGTH(TRIM(l.info)) >= 8",
		"INSTR(TRIM(l.info), ' ') = 0",
		"TRIM(l.info) GLOB '*[0-9]*'",
		"l.logged_at >= ?2",
		"COALESCE(st.delivered, 0) = 0",
		"(st.last_attempt_at IS NULL OR st.last_attempt_at < ?3)",
	}
	if cleaned := cleanNonEmptyStrings(excludeCompanies); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, co := range cleaned {
			args = append(args, co)
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf("(c.company_code IS NULL OR c.company_code = '' OR c.company_code NOT IN (%s))", strings.Join(phs, ",")))
	}
	args = append(args, limit)
	query := fmt.Sprintf(`
		SELECT TRIM(l.info) AS tid
		FROM consignment_logs l
		LEFT JOIN consignments c ON c.id = l.consignment_id
		LEFT JOIN tracking_sync_state st ON st.tracking_id = TRIM(l.info) COLLATE NOCASE
		WHERE %s
		GROUP BY LOWER(TRIM(l.info))
		ORDER BY MAX(l.logged_at) DESC
		LIMIT ?%d`,
		strings.Join(conds, " AND "), len(args),
	)
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list pending tracking sync: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []TrackingSyncCandidate
	for rows.Next() {
		var tid string
		if scanErr := rows.Scan(&tid); scanErr != nil {
			return nil, fmt.Errorf("scan pending tracking id: %w", scanErr)
		}
		if carrier := GuessCarrier(tid); carrier != "" {
			out = append(out, TrackingSyncCandidate{TrackingID: tid, Carrier: carrier})
		}
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate pending tracking sync: %w", rErr)
	}
	return out, nil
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
