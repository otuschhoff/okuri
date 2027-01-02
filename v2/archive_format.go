package v2

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	carrierDPI          = "DPI"
	carrierDPA          = "DPA"
	minDateLen          = 10
	minDateTimeLn       = 19
	regexDateTimeGroups = 7
	regexDateOnlyGroups = 4
)

var (
	reUUIDStem        = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	reHashDateTime    = regexp.MustCompile(`#(\d{4})(\d{2})(\d{2})-(\d{2})(\d{2})(\d{2})\d*(?:-\d+)?`)
	reISODate         = regexp.MustCompile(`\b(\d{4})[-_.](\d{2})[-_.](\d{2})\b`)
	reCompactDate8    = regexp.MustCompile(`(?:^|[_\-\s])(20\d{2})(\d{2})(\d{2})(?:$|[_\-\s])`)
	reTrailingDate6   = regexp.MustCompile(`(?:^|[_\-\s])?(2[0-9])(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])$`)
	reATLASExportCode = regexp.MustCompile(`(?i)(?:^|[-_])(?:0?exp-\d+-)?de\d{5,}-\d{4}-de\d{4,}_[0-9a-z-]+`)
	reCopySuffix      = regexp.MustCompile(`\s*\(\d{3}\)\s*$`)
	reMultiSep        = regexp.MustCompile(`[\s_]+`)
)

// ConsignmentCarrierInfo summarizes the carrier, tracking numbers, carrier order,
// weight, service level, and shipping cost associated with a consignment.
type ConsignmentCarrierInfo struct {
	Carrier         string   `json:"carrier,omitempty"`
	Service         string   `json:"service,omitempty"`
	TrackingIDs     []string `json:"tracking_ids,omitempty"`
	CarrierOrder    string   `json:"carrier_order,omitempty"`
	GrossWeightKG   float64  `json:"gross_weight_kg,omitempty"`
	FreightCost     string   `json:"freight_cost,omitempty"`
	FreightCurrency string   `json:"freight_currency,omitempty"`
}

// GetConsignmentCarrierInfo resolves the carrier hint, tracking IDs, and carrier order
// linked to consignmentID.
func (s *Store) GetConsignmentCarrierInfo(ctx context.Context, consignmentID int64) ConsignmentCarrierInfo {
	info := ConsignmentCarrierInfo{}
	if s == nil || s.h == nil || consignmentID <= 0 {
		return info
	}
	seenTrack := make(map[string]struct{})
	addTrack := func(t string) {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			return
		}
		k := strings.ToLower(trimmed)
		if _, dup := seenTrack[k]; dup {
			return
		}
		seenTrack[k] = struct{}{}
		info.TrackingIDs = append(info.TrackingIDs, trimmed)
		if info.Carrier == "" {
			info.Carrier = GuessCarrier(trimmed)
		}
	}

	s.populateCarrierFromArchive(ctx, consignmentID, &info, addTrack)
	s.populateTrackingFromPacking(ctx, consignmentID, addTrack)
	s.populateCarrierFromLogs(ctx, consignmentID, &info)
	return info
}

func (s *Store) populateCarrierFromArchive(
	ctx context.Context,
	consignmentID int64,
	info *ConsignmentCarrierInfo,
	addTrack func(string),
) {
	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT carrier, tracking_id, gross_weight_kg
		FROM archived_shipments
		WHERE consignment_id = ?1
		ORDER BY shipment_date DESC, id DESC`, consignmentID)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var car, tid string
		var wt float64
		if rows.Scan(&car, &tid, &wt) == nil {
			if info.Carrier == "" && strings.TrimSpace(car) != "" {
				info.Carrier = normalizeCarrierDisplay(car)
			}
			if info.GrossWeightKG == 0 && wt > 0 {
				info.GrossWeightKG = wt
			}
			addTrack(tid)
		}
	}
	_ = rows.Err()
}

func (s *Store) populateTrackingFromPacking(
	ctx context.Context,
	consignmentID int64,
	addTrack func(string),
) {
	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT DISTINCT pl.tracking_number
		FROM packing_labels pl
		JOIN packing_units pu ON pu.legacy_guid = pl.packing_guid
		JOIN consignments c ON c.legacy_guid = pu.owner_guid
		WHERE c.id = ?1 AND TRIM(pl.tracking_number) != ''
		ORDER BY pl.id ASC`, consignmentID)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var tid string
		if rows.Scan(&tid) == nil {
			addTrack(tid)
		}
	}
	_ = rows.Err()
}

func (s *Store) populateCarrierFromLogs(
	ctx context.Context,
	consignmentID int64,
	info *ConsignmentCarrierInfo,
) {
	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT info FROM consignment_logs
		WHERE consignment_id = ?1 AND action_type = 20 AND TRIM(info) != ''
		ORDER BY logged_at DESC, id DESC LIMIT 5`, consignmentID)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var logInfo string
		if rows.Scan(&logInfo) != nil {
			continue
		}
		trimmed := strings.TrimSpace(logInfo)
		if info.CarrierOrder == "" {
			info.CarrierOrder = trimmed
		}
		if info.Carrier == "" {
			info.Carrier = detectCarrierFromText(trimmed)
		}
	}
	_ = rows.Err()
}

// EnrichVoucherBlobs populates DisplayName, DocLabel, Carrier, and EventTime on each blob
// using archived_shipments / archived_closings metadata without mutating immutable DB records.
func (s *Store) EnrichVoucherBlobs(ctx context.Context, blobs []VoucherBlob) []VoucherBlob {
	for i := range blobs {
		blobs[i] = s.EnrichVoucherBlob(ctx, blobs[i])
	}
	return blobs
}

// EnrichVoucherBlob enriches a single [VoucherBlob] with event timestamp, carrier, and readable name.
func (s *Store) EnrichVoucherBlob(ctx context.Context, b VoucherBlob) VoucherBlob {
	eventTime, carrier := s.resolveBlobContext(ctx, b)
	b.EventTime = eventTime
	b.Carrier = carrier
	b.DisplayName, b.DocLabel = FormatVoucherBlobDisplayName(b, eventTime, carrier)
	return b
}

func (s *Store) resolveBlobContext(ctx context.Context, b VoucherBlob) (string, string) {
	if s == nil || s.h == nil {
		return "", ""
	}
	r := s.h.Reader()
	var ts, car string
	switch b.EntityType {
	case "tracking":
		_ = r.QueryRowContext(ctx, `
			SELECT shipment_date, carrier FROM archived_shipments
			WHERE LOWER(tracking_id) = LOWER(?1)
			ORDER BY shipment_date DESC LIMIT 1`, b.EntityID).Scan(&ts, &car)
		if car == "" {
			car = GuessCarrier(b.EntityID)
		}
	case "package":
		_ = r.QueryRowContext(ctx, `
			SELECT s.shipment_date, s.carrier
			FROM archived_packages p
			JOIN archived_shipments s ON s.external_id = p.shipment_external_id
			WHERE UPPER(p.external_id) = UPPER(?1)
			LIMIT 1`, b.EntityID).Scan(&ts, &car)
	case "closing":
		_ = r.QueryRowContext(ctx, `
			SELECT closing_date, carrier FROM archived_closings
			WHERE UPPER(closing_id) = UPPER(?1)
			LIMIT 1`, b.EntityID).Scan(&ts, &car)
	}
	if car == "" {
		car = detectCarrierFromText(b.FileName)
	}
	return strings.TrimSpace(ts), normalizeCarrierDisplay(car)
}

// FormatVoucherBlobDisplayName produces a human-readable, date/time-prefixed filename
// ("YYYY-MM-DD - HH-MM-SS - <Description>.<ext>" or "YYYY-MM-DD - <Description>.<ext>")
// with embedded UUIDs and redundant date tokens removed.
func FormatVoucherBlobDisplayName(b VoucherBlob, eventTime, carrier string) (string, string) {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(b.FileName)))
	if ext == "" {
		ext = defaultBlobExt
	}
	stem := strings.TrimSuffix(filepath.Base(strings.TrimSpace(b.FileName)), filepath.Ext(strings.TrimSpace(b.FileName)))

	prefix, embeddedDate := buildDateTimePrefix(eventTime, b.FileName)
	car := normalizeCarrierDisplay(carrier)
	if car == "" {
		car = detectCarrierFromText(b.FileName)
	}

	title, docLabel := classifyBlobTitle(b.DocType, stem, car)
	if title == "" {
		title = cleanCustomStem(stem, embeddedDate)
		if title == "" {
			title = docLabel
		}
	}

	name := prefix + title + ext
	return name, docLabel
}

func classifyBlobTitle(docType, stem, carrier string) (string, string) {
	withCarrier := func(base string) string {
		if carrier != "" {
			return carrier + " " + base
		}
		return base
	}
	switch docType {
	case "closing_manifest":
		return withCarrier("Handover Manifest"), "Handover Manifest"
	case "closing_shipments":
		return withCarrier("Closing Shipments"), "Closing Shipments"
	case "closing_workitem":
		return withCarrier("Closing Summary"), "Closing Summary"
	case "closing_edi":
		return withCarrier("EDI Transmission"), "EDI Transmission"
	case "carrier_customs_doc":
		return withCarrier("Export Customs Declaration"), "Export Customs Declaration"
	}

	if reATLASExportCode.MatchString(stem) {
		return withCarrier("Export Customs Declaration"), "Export Customs Declaration"
	}
	if reUUIDStem.MatchString(strings.TrimSpace(stem)) {
		return withCarrier("Shipping Label"), "Shipping Label"
	}
	// Custom attached PDF (e.g. customs invoice or packing attachment)
	return "", "Customs / Shipping Document"
}

func buildDateTimePrefix(eventTime, rawFileName string) (string, bool) {
	if p := formatEventTimestampPrefix(eventTime); p != "" {
		return p, false
	}
	if m := reHashDateTime.FindStringSubmatch(rawFileName); len(m) == regexDateTimeGroups {
		return m[1] + "-" + m[2] + "-" + m[3] + " - " + m[4] + "-" + m[5] + "-" + m[6] + " - ", true
	}
	if m := reISODate.FindStringSubmatch(rawFileName); len(m) == regexDateOnlyGroups {
		return m[1] + "-" + m[2] + "-" + m[3] + " - ", true
	}
	if m := reCompactDate8.FindStringSubmatch(rawFileName); len(m) == regexDateOnlyGroups {
		return m[1] + "-" + m[2] + "-" + m[3] + " - ", true
	}
	return "", false
}

func formatEventTimestampPrefix(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < minDateLen || s[4] != '-' || s[7] != '-' {
		return ""
	}
	datePart := s[:10]
	if len(s) >= minDateTimeLn && (s[10] == ' ' || s[10] == 'T') && s[13] == ':' && s[16] == ':' {
		timePart := s[11:19]
		if timePart != "00:00:00" {
			return datePart + " - " + strings.ReplaceAll(timePart, ":", "-") + " - "
		}
	}
	return datePart + " - "
}

func cleanCustomStem(stem string, _ bool) string {
	s := reHashDateTime.ReplaceAllString(stem, "")
	s = reISODate.ReplaceAllString(s, " ")
	s = reCompactDate8.ReplaceAllString(s, " ")
	s = reCopySuffix.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	s = reTrailingDate6.ReplaceAllString(s, "")
	s = reMultiSep.ReplaceAllString(s, " ")
	s = strings.Trim(s, " -_#.")
	return s
}

func normalizeCarrierDisplay(raw string) string {
	u := strings.ToUpper(strings.TrimSpace(raw))
	switch u {
	case "FED", "FDX", "FEDEX":
		return carrierFedEx
	case carrierDHL, "DHLX", "DHLE":
		return carrierDHL
	case carrierUPS:
		return carrierUPS
	case carrierDPI:
		return carrierDPI
	case carrierDPA:
		return carrierDPA
	default:
		return strings.TrimSpace(raw)
	}
}

func detectCarrierFromText(raw string) string {
	u := strings.ToUpper(raw)
	switch {
	case strings.Contains(u, "_FED_") || strings.Contains(u, "_FDX_") || strings.Contains(u, "FEDEX"):
		return carrierFedEx
	case strings.Contains(u, "_DHL_") || strings.Contains(u, "DHL"):
		return carrierDHL
	case strings.Contains(u, "_UPS_") || strings.Contains(u, "UPS"):
		return carrierUPS
	case strings.Contains(u, "_DPI_"):
		return carrierDPI
	case strings.Contains(u, "_DPA_"):
		return carrierDPA
	default:
		return ""
	}
}
