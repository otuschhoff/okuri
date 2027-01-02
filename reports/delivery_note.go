package reports

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/otuschhoff/okuri/domain"
)

// DeliveryNoteInput supplies domain, document, packing, carrier, and corporate
// letterhead metadata for rendering a B2B Delivery Note (Lieferschein).
type DeliveryNoteInput struct {
	Consignment      domain.Consignment
	Document         *ConsignmentDocumentMeta
	Recipient        domain.Address
	Items            []domain.DocumentItem
	SerialsByItem    map[string][]domain.DocumentItemSerialNumber
	PackingSummary   string
	PackingDims      string
	GrossWeight      string
	NetWeight        string
	TrackingNumbers  []string
	LegalFooterLines []string
}

// BuildDeliveryNotePayload converts domain entities into template source data for [DocDeliveryNote].
// Kept for backwards compatibility with callers that do not pass extended logistics metadata.
func BuildDeliveryNotePayload(
	c domain.Consignment,
	recipient domain.Address,
	items []domain.DocumentItem,
	serialsByItemGUID map[string][]domain.DocumentItemSerialNumber,
) map[string]any {
	return BuildDeliveryNotePayloadWithMeta(DeliveryNoteInput{
		Consignment:   c,
		Recipient:     recipient,
		Items:         items,
		SerialsByItem: serialsByItemGUID,
	})
}

type resolvedDeliveryMeta struct {
	deliveryNoteNo string
	orderNumber    string
	incoterm       string
	forwarderName  string
	contactName    string
	grossWeight    string
}

func resolveDeliveryNoteMeta(c domain.Consignment, doc *ConsignmentDocumentMeta, packGross string) resolvedDeliveryMeta {
	meta := resolvedDeliveryMeta{
		deliveryNoteNo: strconv.Itoa(c.ConsignmentNumber),
		grossWeight:    strings.TrimSpace(packGross),
	}
	if doc == nil {
		return meta
	}
	if dn := strings.TrimSpace(doc.DeliveryNoteNo); dn != "" {
		meta.deliveryNoteNo = dn
	} else if docNo := strings.TrimSpace(doc.DocNumber); docNo != "" && strings.EqualFold(strings.TrimSpace(doc.DocumentType), "LS") {
		meta.deliveryNoteNo = docNo
	}
	meta.orderNumber = strings.TrimSpace(doc.CustomerOrderNr)
	if meta.orderNumber == "" {
		meta.orderNumber = strings.TrimSpace(doc.OrderNumber)
	}
	meta.incoterm = NormalizeIncoterm(doc.Incoterm)
	meta.forwarderName = strings.TrimSpace(doc.ForwarderName)
	meta.contactName = strings.TrimSpace(doc.SalesExecutive)
	if meta.grossWeight == "" {
		meta.grossWeight = parseFallbackGrossWeight(doc.GrossWeight)
	}
	return meta
}

// NormalizeIncoterm trims and uppercases an Incoterm code while suppressing
// legacy ERP placeholder values (such as "XXX", "---", "N/A", "NONE", "-")
// that represent an unset delivery term on internal/sample shipments.
func NormalizeIncoterm(raw string) string {
	cleaned := strings.ToUpper(strings.TrimSpace(raw))
	switch cleaned {
	case "", "-", "--", "---", "?", "N/A", "NA", "NONE", "NULL", "X", "XX", "XXX":
		return ""
	default:
		return cleaned
	}
}

func parseFallbackGrossWeight(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "0.000000" {
		return ""
	}
	dec, err := domain.ParseDecimal(trimmed)
	if err != nil || dec.IsZero() {
		return ""
	}
	return FormatQuantityGrouped(dec) + " kg"
}

func deduplicateTrimmedStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func combineDeliveryItemDescription(part, desc1, desc2 string) string {
	d1 := strings.TrimSpace(desc1)
	d2 := strings.TrimSpace(desc2)
	var combined string
	switch {
	case d1 != "" && d2 != "":
		combined = d1 + " " + d2
	case d1 != "":
		combined = d1
	default:
		combined = d2
	}
	if combined != "" && strings.EqualFold(combined, strings.TrimSpace(part)) {
		return ""
	}
	return combined
}

func buildDeliveryNoteRows(items []domain.DocumentItem, serialsByItem map[string][]domain.DocumentItemSerialNumber) ([]map[string]any, bool) {
	rows := make([]map[string]any, 0, len(items))
	hasSerials := false
	for _, it := range items {
		snList := serialsByItem[it.GUID]
		snCodes := make([]string, 0, len(snList))
		for _, sn := range snList {
			if code := strings.TrimSpace(sn.SerialNumber); code != "" {
				snCodes = append(snCodes, code)
			}
		}
		if len(snCodes) > 0 {
			hasSerials = true
		}
		part := strings.TrimSpace(it.Part)
		rows = append(rows, map[string]any{
			"ItemNumber":    formatInvoicePos(it.ItemNumber),
			keyPart:         part,
			keyDescription:  combineDeliveryItemDescription(part, it.Description1, it.Description2),
			"Description2":  "",
			keyQuantity:     FormatQuantityGrouped(it.Quantity),
			keyQuantityUnit: formatUnitEN(it.QuantityUnit),
			"Serials":       strings.Join(snCodes, ", "),
		})
	}
	return rows, hasSerials
}

// BuildDeliveryNotePayloadWithMeta builds a B2B Delivery Note (Lieferschein) payload
// adhering to DIN 5008 / European receiving-dock standards:
//   - Omits internal ERP workflow statuses (such as "Open") from customer-facing output.
//   - Conditionally hides the Serial Numbers column when no line item carries serials.
//   - Formats quantities with thousands separators and computes unit-aware totals.
//   - Filters financial bank/IBAN lines from the statutory § 35a GmbHG footer.
func BuildDeliveryNotePayloadWithMeta(in DeliveryNoteInput) map[string]any {
	rows, hasSerials := buildDeliveryNoteRows(in.Items, in.SerialsByItem)
	meta := resolveDeliveryNoteMeta(in.Consignment, in.Document, in.GrossWeight)
	trackingClean := deduplicateTrimmedStrings(in.TrackingNumbers)

	destDisplay := FormatCountryName(in.Consignment.DestinationCountry)
	recipientName := strings.TrimSpace(in.Recipient.Name1)
	if recipientName == "" {
		recipientName = strings.TrimSpace(in.Consignment.RecipientName)
	}

	contTitle := fmt.Sprintf("Delivery Note %s · Consignment #%d", meta.deliveryNoteNo, in.Consignment.ConsignmentNumber)
	if recipientName != "" {
		contTitle += " — " + recipientName
	}

	packingSummary := strings.TrimSpace(in.PackingSummary)
	packingDims := strings.TrimSpace(in.PackingDims)
	netWeight := strings.TrimSpace(in.NetWeight)
	hasShipping := meta.forwarderName != "" || meta.incoterm != "" || len(trackingClean) > 0
	hasPackaging := packingSummary != "" || packingDims != "" || meta.grossWeight != "" || netWeight != ""
	hasLogistics := hasShipping || hasPackaging

	out := map[string]any{
		keyConsignmentNumber:  in.Consignment.ConsignmentNumber,
		keyCompany:            strings.TrimSpace(in.Consignment.Company),
		keyConsignmentDate:    in.Consignment.ConsignmentDate.UTC().Format(dateDisplayLayout),
		keyDestinationCountry: destDisplay,
		"DeliveryNoteNo":      meta.deliveryNoteNo,
		"OrderNumber":         meta.orderNumber,
		"ContactName":         meta.contactName,
		"ContinuationTitle":   contTitle,
		"RecipientName":       recipientName,
		"RecipientName2":      strings.TrimSpace(in.Recipient.Name2),
		"RecipientStreet":     strings.TrimSpace(strings.TrimSpace(in.Recipient.Street1) + " " + strings.TrimSpace(in.Recipient.HouseNumber)),
		"RecipientCityLine":   strings.TrimSpace(strings.TrimSpace(in.Recipient.Zip) + " " + strings.TrimSpace(in.Recipient.City)),
		"RecipientAddress":    formatAddressLine(in.Recipient),
		"Items":               rows,
		"ItemCount":           len(rows),
		"HasSerialNumbers":    hasSerials,
		"TotalQuantity":       SummarizeDeliveryQuantities(in.Items),
		"HasLogistics":        hasLogistics,
		"HasShipping":         hasShipping,
		"HasPackaging":        hasPackaging,
		"ForwarderName":       meta.forwarderName,
		"Incoterm":            meta.incoterm,
		"PackingSummary":      packingSummary,
		"PackingDims":         packingDims,
		keyGrossWeight:        meta.grossWeight,
		"NetWeight":           netWeight,
		"TrackingSummary":     strings.Join(trackingClean, ", "),
		"LegalFooterLines":    FilterNonFinancialFooterLines(in.LegalFooterLines),
	}
	initLetterheadDefaults(out)
	return out
}

// FormatQuantityGrouped formats a fixed-point quantity cleanly with thousands
// grouping and stripped trailing fractional zeros (e.g. 2400.0000 -> "2,400",
// 12.5000 -> "12.5", 0.2500 -> "0.25").
func FormatQuantityGrouped(d domain.Decimal) string {
	clean := formatCleanDecimal(d)
	if clean == "" {
		return "0"
	}
	neg := strings.HasPrefix(clean, "-")
	body := strings.TrimPrefix(clean, "-")
	intPart, fracPart, hasDot := strings.Cut(body, ".")
	grouped := groupIntegerDigits(intPart)
	if hasDot && fracPart != "" {
		grouped += "." + fracPart
	}
	if neg {
		return "-" + grouped
	}
	return grouped
}

func groupIntegerDigits(digits string) string {
	const groupSize = 3
	n := len(digits)
	if n <= groupSize {
		return digits
	}
	var b strings.Builder
	b.Grow(n + n/groupSize)
	rem := n % groupSize
	if rem > 0 {
		b.WriteString(digits[:rem])
		if n > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < n; i += groupSize {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(digits[i : i+groupSize])
	}
	return b.String()
}

// SummarizeDeliveryQuantities totals line item quantities per normalized unit
// in stable first-seen order (e.g. "25,161 pcs" or "10 pcs, 2.5 m").
func SummarizeDeliveryQuantities(items []domain.DocumentItem) string {
	if len(items) == 0 {
		return ""
	}
	totals := make(map[string]domain.Decimal)
	order := make([]string, 0, 2)
	for _, it := range items {
		if it.Quantity.IsZero() {
			continue
		}
		unit := formatUnitEN(it.QuantityUnit)
		prev, exists := totals[unit]
		if !exists {
			order = append(order, unit)
		}
		sum, err := prev.Add(it.Quantity)
		if err != nil {
			continue
		}
		totals[unit] = sum
	}
	if len(order) == 0 {
		return ""
	}
	parts := make([]string, 0, len(order))
	for _, unit := range order {
		val := FormatQuantityGrouped(totals[unit])
		if unit != "" {
			parts = append(parts, val+" "+unit)
		} else {
			parts = append(parts, val)
		}
	}
	return strings.Join(parts, ", ")
}

// FilterNonFinancialFooterLines strips payment/bank-account lines (IBAN, SWIFT,
// BIC, Bank code) from corporate legal footers when rendering non-financial
// shipping documents (Delivery Notes and Packing Lists), while preserving
// mandatory § 35a GmbHG statutory lines (Managing Directors, Seat, Register, VAT ID).
func FilterNonFinancialFooterLines(lines []string) []string {
	if len(lines) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		upper := strings.ToUpper(trimmed)
		if strings.Contains(upper, "IBAN") ||
			strings.Contains(upper, "SWIFT") ||
			strings.Contains(upper, "BIC:") ||
			strings.Contains(upper, "BANK CODE") ||
			strings.Contains(upper, "BLZ") {
			continue
		}
		out = append(out, trimmed)
	}
	return out
}

// FormatCountryNamePlain returns the full English country name for an ISO 3166-1
// alpha-2 code (e.g. "DE" -> "Germany") without the parenthesized ISO suffix.
// Unknown codes are returned trimmed and uppercased.
func FormatCountryNamePlain(iso2 string) string {
	code := strings.ToUpper(strings.TrimSpace(iso2))
	if code == "" {
		return ""
	}
	if name, ok := countryDisplayName(code); ok {
		return name
	}
	return code
}

// FormatCountryName expands common ISO 3166-1 alpha-2 country codes into a
// human-readable "Country (ISO)" label for shipping documents (e.g. "JP" ->
// "Japan (JP)"). Unknown or already-formatted values are returned trimmed as-is.
func FormatCountryName(iso2 string) string {
	code := strings.ToUpper(strings.TrimSpace(iso2))
	if code == "" {
		return ""
	}
	if name, ok := countryDisplayName(code); ok {
		return fmt.Sprintf("%s (%s)", name, code)
	}
	return code
}

func countryDisplayName(code string) (string, bool) {
	switch code {
	case "AE":
		return "United Arab Emirates", true
	case "AR":
		return "Argentina", true
	case "AT":
		return "Austria", true
	case "AU":
		return "Australia", true
	case "BE":
		return "Belgium", true
	case "BG":
		return "Bulgaria", true
	case "BR":
		return "Brazil", true
	case "CA":
		return "Canada", true
	case "CH":
		return "Switzerland", true
	case "CN":
		return "China", true
	case "CY":
		return "Cyprus", true
	case "CZ":
		return "Czechia", true
	case "DE":
		return "Germany", true
	case "DK":
		return "Denmark", true
	case "EE":
		return "Estonia", true
	case "ES":
		return "Spain", true
	case "FI":
		return "Finland", true
	case "FR":
		return "France", true
	case "GB", "UK":
		return "United Kingdom", true
	case "GR":
		return "Greece", true
	case "HK":
		return "Hong Kong", true
	case "HR":
		return "Croatia", true
	case "HU":
		return "Hungary", true
	case "ID":
		return "Indonesia", true
	case "IE":
		return "Ireland", true
	case "IL":
		return "Israel", true
	case "IN":
		return "India", true
	case "IS":
		return "Iceland", true
	case "IT":
		return "Italy", true
	case "JP":
		return "Japan", true
	case "KR":
		return "South Korea", true
	case "LI":
		return "Liechtenstein", true
	case "LT":
		return "Lithuania", true
	case "LU":
		return "Luxembourg", true
	case "LV":
		return "Latvia", true
	case "MC":
		return "Monaco", true
	case "MT":
		return "Malta", true
	case "MX":
		return "Mexico", true
	case "MY":
		return "Malaysia", true
	case "NL":
		return "Netherlands", true
	case "NO":
		return "Norway", true
	case "NZ":
		return "New Zealand", true
	case "PH":
		return "Philippines", true
	case "PL":
		return "Poland", true
	case "PT":
		return "Portugal", true
	case "RO":
		return "Romania", true
	case "RS":
		return "Serbia", true
	case "SA":
		return "Saudi Arabia", true
	case "SE":
		return "Sweden", true
	case "SG":
		return "Singapore", true
	case "SI":
		return "Slovenia", true
	case "SK":
		return "Slovakia", true
	case "TH":
		return "Thailand", true
	case "TR":
		return "Turkey", true
	case "TW":
		return "Taiwan", true
	case "UA":
		return "Ukraine", true
	case "US":
		return "United States", true
	case "VN":
		return "Vietnam", true
	case "XI":
		return "Northern Ireland", true
	case "ZA":
		return "South Africa", true
	default:
		return "", false
	}
}
