package v2

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	// ExceptionCategoryCustomsHold flags parcels delayed or held in customs clearance.
	ExceptionCategoryCustomsHold = "customs_hold"
	// ExceptionCategoryDelivery flags failed delivery attempts, address errors, or carrier delays.
	ExceptionCategoryDelivery = "delivery_exception"
	// ExceptionCategoryReturned flags undeliverable or returned-to-sender parcels.
	ExceptionCategoryReturned = "returned"
	// ExceptionCategoryStalled flags non-delivered parcels with no carrier scan for N days.
	ExceptionCategoryStalled = "stalled"

	// SeverityCritical indicates an exception requiring immediate operator intervention.
	SeverityCritical = "critical"
	// SeverityWarning indicates a delay or customs hold that should be monitored.
	SeverityWarning = "warning"

	defaultStaleDays   = 5
	defaultWindowDays  = 90
	defaultExcLimit    = 50
	maxExcLimit        = 200
	hoursPerDay        = 24.0
	eventTimePrefixLen = 19
	dateOnlyPrefixLen  = 10
)

// TrackingException describes a parcel requiring operator attention (customs hold,
// delivery exception, return-to-sender, or stalled transit with no recent scan).
type TrackingException struct {
	TrackingID         string `json:"tracking_id"`
	Carrier            string `json:"carrier"`
	ConsignmentID      int64  `json:"consignment_id"`
	ConsignmentNumber  int    `json:"consignment_number"`
	CompanyCode        string `json:"company_code"`
	RecipientID        int64  `json:"recipient_id,omitempty"`
	RecipientName      string `json:"recipient_name,omitempty"`
	DestinationCountry string `json:"destination_country,omitempty"`
	Category           string `json:"category"`
	Severity           string `json:"severity"`
	LatestStatus       string `json:"latest_status"`
	StatusCode         string `json:"status_code,omitempty"`
	Location           string `json:"location,omitempty"`
	LastEventTime      string `json:"last_event_time"`
	DaysSinceLastScan  int    `json:"days_since_last_scan"`
	Detail             string `json:"detail"`
}

// TrackingExceptionCounts summarizes active exceptions by category.
type TrackingExceptionCounts struct {
	Total             int `json:"total"`
	CustomsHold       int `json:"customs_hold"`
	DeliveryException int `json:"delivery_exception"`
	Returned          int `json:"returned"`
	Stalled           int `json:"stalled"`
}

// TrackingExceptionsResponse is returned by GET /api/tracking-ids/exceptions.
type TrackingExceptionsResponse struct {
	Items      []TrackingException     `json:"items"`
	Counts     TrackingExceptionCounts `json:"counts"`
	StaleDays  int                     `json:"stale_days"`
	WindowDays int                     `json:"window_days"`
}

// ClassifyTrackingEvent classifies a carrier tracking milestone's status code and description
// into an exception category and severity. Returns ("", "") for normal in-transit or delivered scans.
//
// Special cases documented for carrier EDI codes:
//   - "DL" / "OK" / "delivered" ALWAYS return ("", "") so resolved historical delays never re-trigger.
//   - "RT" / "RTS" / return-to-sender / refused / undeliverable -> returned (critical).
//   - "CD" / "CH" / customs / clearance hold / brokerage -> customs_hold (critical if held/seized/rejected, else warning).
//   - "DE" / "SE" / "EX" / "CA" / "NH" / "BA" / exception / incorrect address / damaged -> delivery_exception.
func ClassifyTrackingEvent(statusCode, description string) (string, string) {
	code := strings.ToUpper(strings.TrimSpace(statusCode))
	desc := strings.ToLower(strings.TrimSpace(description))

	// Delivered milestones are never active exceptions.
	if code == "DL" || code == "OK" || strings.Contains(desc, "delivered") && !strings.Contains(desc, "undeliver") && !strings.Contains(desc, "not delivered") {
		return "", ""
	}

	// Returned / undeliverable / refused.
	if code == "RT" || code == "RTS" ||
		containsAny(desc, "return to sender", "returned to shipper", "returned to sender", "undeliverable", "refused by recipient", "shipment refused", "abandoned") {
		return ExceptionCategoryReturned, SeverityCritical
	}

	// Customs holds & clearance delays.
	if code == "CD" || code == "CH" ||
		containsAny(desc, "customs", "clearance delay", "clearance event", "import hold", "brokerage", "held for duties", "unpaid duties", "commercial invoice required") {
		if containsAny(desc, "held", "seized", "rejected", "missing", "required", "delay") {
			return ExceptionCategoryCustomsHold, SeverityCritical
		}
		return ExceptionCategoryCustomsHold, SeverityWarning
	}

	// Delivery exceptions, address problems, missed attempts, damage, delays.
	if code == "DE" || code == "SE" || code == "EX" || code == "CA" || code == "NH" || code == "BA" ||
		containsAny(desc, "exception", "delivery attempted", "not home", "bad address", "incorrect address", "address correction", "unable to deliver", "damaged", "missing piece", "shipment on hold", "delay") {
		if containsAny(desc, "delay") && !containsAny(desc, "exception", "address", "damaged", "unable", "hold", "attempt") {
			return ExceptionCategoryDelivery, SeverityWarning
		}
		return ExceptionCategoryDelivery, SeverityCritical
	}

	return "", ""
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

func parseEventTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	if len(s) >= eventTimePrefixLen {
		if t, err := time.Parse("2006-01-02 15:04:05", strings.ReplaceAll(s[:eventTimePrefixLen], "T", " ")); err == nil {
			return t.UTC(), true
		}
	}
	if len(s) >= dateOnlyPrefixLen {
		if t, err := time.Parse("2006-01-02", s[:dateOnlyPrefixLen]); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// ListTrackingExceptions inspects the latest carrier tracking scan per non-delivered shipment
// within windowDays (default 90, preventing multi-year archived historical shipments from flooding
// active exception alerts) and returns parcels with customs holds, delivery exceptions, returns,
// or no scan movement for at least staleDays (default 5).
func (s *Store) ListTrackingExceptions(
	ctx context.Context,
	now time.Time,
	staleDays int,
	windowDays int,
	limit int,
	excludeCompanies ...string,
) (TrackingExceptionsResponse, error) {
	if staleDays <= 0 {
		staleDays = defaultStaleDays
	}
	if windowDays <= 0 {
		windowDays = defaultWindowDays
	}
	if limit <= 0 || limit > maxExcLimit {
		limit = defaultExcLimit
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	empty := TrackingExceptionsResponse{
		Items:      []TrackingException{},
		StaleDays:  staleDays,
		WindowDays: windowDays,
	}
	if s == nil || s.h == nil {
		return empty, nil
	}

	whereComp, args := buildCompanyExcludeWhere("c.company_code", excludeCompanies)
	extraCond := "COALESCE(es.effective_state, c.state, '') NOT IN ('D', 'X', 'C')"
	if whereComp == "" {
		whereComp = " WHERE " + extraCond
	} else {
		whereComp += " AND " + extraCond
	}

	// Pick strictly the latest tracking_events row per tracking_id so resolved historical
	// delays (followed by a normal transit or delivery scan) never generate false positives.
	query := `
		WITH latest_ev AS (
			SELECT te.tracking_id, te.carrier, te.event_time, te.status_code, te.description, te.location,
			       ROW_NUMBER() OVER (PARTITION BY te.tracking_id ORDER BY te.event_time DESC, te.id DESC) AS rn
			FROM tracking_events te
		),
		trk_map AS (
			SELECT TRIM(l.info) AS tracking_id, MAX(l.consignment_id) AS consignment_id
			FROM consignment_logs l
			WHERE l.action_type = 29 AND TRIM(l.info) != ''
			GROUP BY TRIM(l.info)
			UNION
			SELECT TRIM(a.tracking_id) AS tracking_id, MAX(a.consignment_id) AS consignment_id
			FROM archived_shipments a
			WHERE a.consignment_id > 0 AND TRIM(a.tracking_id) != ''
			GROUP BY TRIM(a.tracking_id)
		),
		trk_dedup AS (
			SELECT tracking_id, MAX(consignment_id) AS consignment_id
			FROM trk_map
			GROUP BY tracking_id
		)
		SELECT le.tracking_id,
		       COALESCE(le.carrier, ''),
		       COALESCE(c.id, 0),
		       COALESCE(c.consignment_number, 0),
		       COALESCE(c.company_code, ''),
		       COALESCE(cm_parent.id, cu.id, 0),
		       COALESCE(NULLIF(cm_parent.name, ''), NULLIF(cu.name, ''), c.recipient_name, ''),
		       COALESCE(c.destination_country, ''),
		       COALESCE(le.status_code, ''),
		       COALESCE(le.description, ''),
		       COALESCE(le.location, ''),
		       COALESCE(le.event_time, '')
		FROM latest_ev le
		LEFT JOIN trk_dedup tm ON tm.tracking_id = le.tracking_id
		LEFT JOIN consignments c ON c.id = tm.consignment_id
		LEFT JOIN consignment_effective_states es ON es.consignment_id = c.id
		LEFT JOIN customers cu ON cu.id = c.customer_id
		LEFT JOIN customer_merges cm ON cm.alias_key = cu.canonical_key
		LEFT JOIN customers cm_parent ON cm_parent.canonical_key = cm.canonical_key
		` + whereComp + ` AND le.rn = 1`

	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return empty, fmt.Errorf("query tracking exceptions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]TrackingException, 0)
	var counts TrackingExceptionCounts
	for rows.Next() {
		var ex TrackingException
		if sErr := rows.Scan(
			&ex.TrackingID, &ex.Carrier,
			&ex.ConsignmentID, &ex.ConsignmentNumber, &ex.CompanyCode,
			&ex.RecipientID, &ex.RecipientName, &ex.DestinationCountry,
			&ex.StatusCode, &ex.LatestStatus, &ex.Location, &ex.LastEventTime,
		); sErr != nil {
			return empty, fmt.Errorf("scan tracking exception: %w", sErr)
		}
		evaluated, include := evaluateTrackingException(ex, now, staleDays, windowDays)
		if !include {
			continue
		}
		incrementExceptionCount(&counts, evaluated.Category)
		items = append(items, evaluated)
	}
	if rErr := rows.Err(); rErr != nil {
		return empty, fmt.Errorf("iterate tracking exceptions: %w", rErr)
	}

	sortTrackingExceptions(items)
	if len(items) > limit {
		items = items[:limit]
	}
	return TrackingExceptionsResponse{
		Items:      items,
		Counts:     counts,
		StaleDays:  staleDays,
		WindowDays: windowDays,
	}, nil
}

func evaluateTrackingException(
	ex TrackingException,
	now time.Time,
	staleDays int,
	windowDays int,
) (TrackingException, bool) {
	evTime, okTime := parseEventTimestamp(ex.LastEventTime)
	daysSince := 0
	if okTime {
		ageDays := now.Sub(evTime).Hours() / hoursPerDay
		if ageDays > float64(windowDays) {
			return TrackingException{}, false
		}
		if ageDays > 0 {
			daysSince = int(ageDays)
		}
	}
	ex.DaysSinceLastScan = daysSince

	cat, sev := ClassifyTrackingEvent(ex.StatusCode, ex.LatestStatus)
	if cat == "" {
		if !isDeliveredScan(ex.StatusCode, ex.LatestStatus) && okTime && daysSince >= staleDays {
			ex.Category = ExceptionCategoryStalled
			ex.Severity = SeverityWarning
			ex.Detail = fmt.Sprintf("No carrier scan for %d days (last: %s)", daysSince, ex.LatestStatus)
			return ex, true
		}
		return TrackingException{}, false
	}

	ex.Category = cat
	ex.Severity = sev
	ex.Detail = ex.LatestStatus
	if ex.Location != "" {
		ex.Detail = fmt.Sprintf("%s · %s", ex.LatestStatus, ex.Location)
	}
	return ex, true
}

func isDeliveredScan(statusCode, description string) bool {
	code := strings.ToUpper(strings.TrimSpace(statusCode))
	lower := strings.ToLower(description)
	return code == "DL" || code == "OK" || (strings.Contains(lower, "delivered") && !strings.Contains(lower, "undeliver"))
}

func incrementExceptionCount(c *TrackingExceptionCounts, cat string) {
	c.Total++
	switch cat {
	case ExceptionCategoryCustomsHold:
		c.CustomsHold++
	case ExceptionCategoryDelivery:
		c.DeliveryException++
	case ExceptionCategoryReturned:
		c.Returned++
	case ExceptionCategoryStalled:
		c.Stalled++
	}
}

func sortTrackingExceptions(items []TrackingException) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Severity != items[j].Severity {
			return items[i].Severity == SeverityCritical
		}
		return items[i].LastEventTime > items[j].LastEventTime
	})
}
