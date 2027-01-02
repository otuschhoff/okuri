package reports

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/otuschhoff/zugferd-go"

	"github.com/otuschhoff/okuri/domain"
)

const (
	// DefaultZUGFeRDProfile is the default Factur-X / ZUGFeRD conformance level
	// used when generating hybrid PDF/A-3 commercial e-invoices.
	DefaultZUGFeRDProfile = zugferd.ConformanceLevelEN16931
	// DefaultInvoiceCurrency is the fallback ISO 4217 currency code.
	DefaultInvoiceCurrency = "EUR"
	// DefaultDomesticVATRate is the default standard VAT rate (%) for domestic German B2B invoices.
	DefaultDomesticVATRate = 19.0
	// DefaultPaymentDueDays is the default invoice payment term in calendar days.
	DefaultPaymentDueDays = 30

	vatCategoryStandard = "S"
	vatCategoryZero     = "Z"
	vatCategoryIntraEU  = "K"
	vatCategoryExport   = "G"

	vatExemptionIntraEUCode = "VATEX-EU-IC"
	vatExemptionIntraEUText = "Intra-Community supply exempt from VAT (Art. 138 Directive 2006/112/EC)"
	vatExemptionExportCode  = "VATEX-EU-G"
	vatExemptionExportText  = "Export outside the European Union exempt from VAT"

	moneyRoundFactor     = 100.0
	percentDivisor       = 100.0
	maxSummaryNamedParts = 4
)

func roundMoney(v float64) float64 {
	return math.Round(v*moneyRoundFactor) / moneyRoundFactor
}

// SellerInfo holds SellerTradeParty (BG-4) and payment metadata for ZUGFeRD invoices.
type SellerInfo struct {
	ID                      string
	Name                    string
	Description             string
	LegalRegistrationID     string
	LegalRegistrationScheme string
	Street                  string
	Postcode                string
	City                    string
	CountryCode             string
	SubDivision             string
	VATID                   string
	TaxNumber               string
	ElectronicAddress       string
	ElectronicAddressScheme string
	ContactName             string
	ContactPhone            string
	ContactEmail            string
	Fax                     string
	Website                 string
	LogoText                string
	LogoTagline             string
	LogoDataURI             string
	Signatory               string
	TermsText               string
	LegalFooterLines        []string
	IBAN                    string
	AccountName             string
	BIC                     string
}

// ConsignmentDocumentMeta captures invoice-relevant header metadata from dDocument.
type ConsignmentDocumentMeta struct {
	DocumentType    string
	DocNumber       string
	DocDate         string
	OrderNumber     string
	CustomerOrderNr string
	DeliveryNoteNo  string
	InvoiceNumber   string
	ReferenceNumber string
	Incoterm        string
	ForwarderName   string
	SalesExecutive  string
	GrossWeight     string
	Currency        string
	TotalSum        string
}

// ZUGFeRDInvoiceInput supplies all domain and configuration data required to
// build a Factur-X / ZUGFeRD / XRechnung CII invoice and matching visual PDF.
type ZUGFeRDInvoiceInput struct {
	Consignment      domain.Consignment
	Document         *ConsignmentDocumentMeta
	Seller           SellerInfo
	Buyer            domain.Address
	BuyerCountry     string
	BuyerEmail       string
	ShippingDelivery string
	PackingSummary   string
	PackingDims      string
	GrossWeight      string
	NetWeight        string
	Signatory        string
	Lines            []InvoiceLine
	Profile          zugferd.ConformanceLevel
	Currency         string
	VATRatePercent   float64
	PaymentDays      int
	PaymentTermsText string
}

// ZUGFeRDValidationReport summarizes CII XML and XRechnung 3.0 readiness for a consignment.
type ZUGFeRDValidationReport struct {
	Profile            string   `json:"profile"`
	GuidelineID        string   `json:"guideline_id"`
	AttachmentFileName string   `json:"attachment_filename"`
	InvoiceID          string   `json:"invoice_id"`
	Currency           string   `json:"currency"`
	VATCategory        string   `json:"vat_category"`
	VATRatePercent     float64  `json:"vat_rate_percent"`
	LineCount          int      `json:"line_count"`
	NetTotal           string   `json:"net_total"`
	TaxTotal           string   `json:"tax_total"`
	GrossTotal         string   `json:"gross_total"`
	ValidCII           bool     `json:"valid_cii"`
	CIIError           string   `json:"cii_error,omitempty"`
	ValidXRechnung     bool     `json:"valid_xrechnung"`
	XRechnungIssues    []string `json:"xrechnung_issues,omitempty"`
}

type vatClassification struct {
	categoryCode string
	ratePercent  float64
	exemptCode   string
	exemptText   string
}

// euMemberStates contains ISO 3166-1 alpha-2 codes for current EU member states
// (used to distinguish domestic, Intra-Community B2B, and third-country exports).
func isEUMemberState(iso2 string) bool {
	switch strings.ToUpper(strings.TrimSpace(iso2)) {
	case "AT", "BE", "BG", "HR", "CY", "CZ", "DK", "EE", "FI", "FR", "DE",
		"GR", "HU", "IE", "IT", "LV", "LT", "LU", "MT", "NL", "PL", "PT",
		"RO", "SK", "SI", "ES", "SE":
		return true
	default:
		return false
	}
}

// ParseZUGFeRDProfile parses a user- or config-supplied ZUGFeRD / Factur-X profile string
// into a validated [zugferd.ConformanceLevel], defaulting to [DefaultZUGFeRDProfile] when empty.
func ParseZUGFeRDProfile(raw string) (zugferd.ConformanceLevel, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultZUGFeRDProfile, nil
	}
	upper := strings.ToUpper(trimmed)
	switch upper {
	case "EN16931", "EN 16931", "COMFORT":
		return zugferd.ConformanceLevelEN16931, nil
	case "BASIC":
		return zugferd.ConformanceLevelBasic, nil
	case "BASIC WL", "BASICWL", "BASIC-WL":
		return zugferd.ConformanceLevelBasicWL, nil
	case "MINIMUM":
		return zugferd.ConformanceLevelMinimum, nil
	case "EXTENDED":
		return zugferd.ConformanceLevelExtended, nil
	case "XRECHNUNG", "XRECHNUNG 3.0":
		return zugferd.ConformanceLevelXRechnung, nil
	default:
		lvl := zugferd.ConformanceLevel(upper)
		if zugferd.IsValidConformanceLevel(lvl) {
			return lvl, nil
		}
		return "", fmt.Errorf("unsupported ZUGFeRD profile %q", raw)
	}
}

// ResolveVATClassification determines the EN 16931 UNTDID 5305 VAT category and
// applicable rate from seller country, buyer country, buyer VAT ID, and default rate.
func resolveVATClassification(sellerCountry, buyerCountry, buyerVAT string, defaultRate float64) vatClassification {
	sCC := zugferd.NormalizeCountryCode(sellerCountry)
	bCC := zugferd.NormalizeCountryCode(buyerCountry)
	if defaultRate < 0 || math.IsNaN(defaultRate) || math.IsInf(defaultRate, 0) {
		defaultRate = 0
	}

	// Third-country export outside the EU -> Category G (0%, export exempt).
	if isEUMemberState(sCC) && !isEUMemberState(bCC) {
		return vatClassification{
			categoryCode: vatCategoryExport,
			ratePercent:  0,
			exemptCode:   vatExemptionExportCode,
			exemptText:   vatExemptionExportText,
		}
	}
	// Cross-border Intra-EU B2B with buyer VAT ID -> Category K (0%, Intra-Community supply).
	if isEUMemberState(sCC) && isEUMemberState(bCC) && sCC != bCC && strings.TrimSpace(buyerVAT) != "" {
		return vatClassification{
			categoryCode: vatCategoryIntraEU,
			ratePercent:  0,
			exemptCode:   vatExemptionIntraEUCode,
			exemptText:   vatExemptionIntraEUText,
		}
	}
	if defaultRate <= 0 {
		return vatClassification{
			categoryCode: vatCategoryZero,
			ratePercent:  0,
		}
	}
	return vatClassification{
		categoryCode: vatCategoryStandard,
		ratePercent:  roundMoney(defaultRate),
	}
}

// MapUNECERec20Unit converts legacy ERP / okuri quantity units into UN/ECE
// Recommendation 20 unit codes required by EN 16931 / Factur-X BT-130.
func MapUNECERec20Unit(raw string) string {
	s := strings.ToUpper(strings.TrimRight(strings.TrimSpace(raw), "."))
	switch s {
	case "", "0", "000", "001", "002", "005", "010", "036", "047", "092", "765",
		"ST", "STK", "STM", "EA", "PC", "PCS", "PIECE", "PIECES", "STÜCK", "STUECK", "C62", "H87":
		return zugferd.DefaultUnitCode // C62 (one / piece)
	case "10", "KG", "KILOGRAM", "KILOGRAMM", "KGM":
		return "KGM"
	case "011", "G", "GRAM", "GRAMM", "GRM":
		return "GRM"
	case "003", "004", "006", "008", "020", "20", "M", "METER", "METRE", "MTR":
		return "MTR"
	case "L", "LITER", "LITRE", "LTR":
		return "LTR"
	case "026", "ML", "MILLILITER", "MLT":
		return "MLT"
	case "025", "080", "PCK", "PKG", "PACK", "PACKUNG", "PK":
		return "PK"
	case "070", "KRT", "KT", "CRT", "KTN", "KARTON", "BOX", "CT":
		return "CT"
	case "091", "PAL", "PALETTE", "PALETTE(N)", "PF":
		return "PF"
	case "012", "BTL", "BEUTEL", "BAG", "BG":
		return "BG"
	case "009", "FL", "BO", "FLASCHE", "BOTTLE":
		return "BO"
	case "013", "SAT", "SATZ", unitCodeSet:
		return unitCodeSet
	case "030", "PA", "PAAR", "PAIR", "PR":
		return "PR"
	case "140", "KAN", "KANISTER", "CANISTER", "CA":
		return "CA"
	default:
		return zugferd.DefaultUnitCode
	}
}

type resolvedInvoiceMeta struct {
	profile   zugferd.ConformanceLevel
	invoiceID string
	issueDate time.Time
	currency  string
	buyerRef  string
	sellerCC  string
	buyerCC   string
	vatClass  vatClassification
	lines     []InvoiceLine
}

func resolveInvoiceMetadata(in ZUGFeRDInvoiceInput) (resolvedInvoiceMeta, error) {
	profile, err := ParseZUGFeRDProfile(string(in.Profile))
	if err != nil {
		return resolvedInvoiceMeta{}, err
	}
	sellerCC := zugferd.NormalizeCountryCode(in.Seller.CountryCode)
	buyerCC := in.BuyerCountry
	if strings.TrimSpace(buyerCC) == "" {
		buyerCC = in.Consignment.DestinationCountry
	}
	if strings.TrimSpace(buyerCC) == "" {
		buyerCC = in.Consignment.TradeCountry
	}
	buyerCC = zugferd.NormalizeCountryCode(buyerCC)

	return resolvedInvoiceMeta{
		profile:   profile,
		invoiceID: resolveInvoiceNumber(in.Consignment, in.Document),
		issueDate: resolveIssueDate(in.Consignment, in.Document),
		currency:  resolveInvoiceCurrency(in.Currency, in.Document),
		buyerRef:  resolveBuyerReference(in.Consignment, in.Document),
		sellerCC:  sellerCC,
		buyerCC:   buyerCC,
		vatClass:  resolveVATClassification(sellerCC, buyerCC, in.Consignment.CustomerVATNumber, in.VATRatePercent),
		lines:     reconcileInvoiceLines(in.Consignment, in.Document, in.Lines),
	}, nil
}

func resolveInvoiceNumber(c domain.Consignment, doc *ConsignmentDocumentMeta) string {
	if doc != nil {
		if s := strings.TrimSpace(doc.InvoiceNumber); s != "" {
			return s
		}
		if s := strings.TrimSpace(doc.DocNumber); s != "" {
			return s
		}
	}
	if c.ConsignmentNumber > 0 {
		return fmt.Sprintf("INV-%d", c.ConsignmentNumber)
	}
	return fmt.Sprintf("INV-%d", c.ID)
}

func resolveIssueDate(c domain.Consignment, doc *ConsignmentDocumentMeta) time.Time {
	if doc != nil && strings.TrimSpace(doc.DocDate) != "" {
		if parsed, err := time.Parse(dateDisplayLayout, strings.TrimSpace(doc.DocDate)); err == nil {
			return parsed.UTC()
		}
	}
	if !c.ConsignmentDate.IsZero() {
		return c.ConsignmentDate.UTC()
	}
	return time.Now().UTC()
}

func resolveInvoiceCurrency(explicit string, doc *ConsignmentDocumentMeta) string {
	for _, cand := range []string{
		explicit,
		func() string {
			if doc != nil {
				return doc.Currency
			}
			return ""
		}(),
		DefaultInvoiceCurrency,
	} {
		c := strings.ToUpper(strings.TrimSpace(cand))
		if len(c) == 3 && isASCIIAlphaCode(c) {
			return c
		}
	}
	return DefaultInvoiceCurrency
}

func isASCIIAlphaCode(s string) bool {
	for i := range len(s) {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return len(s) > 0
}

func resolveBuyerReference(c domain.Consignment, doc *ConsignmentDocumentMeta) string {
	if doc != nil {
		for _, cand := range []string{doc.CustomerOrderNr, doc.OrderNumber, doc.ReferenceNumber, doc.DeliveryNoteNo} {
			if s := strings.TrimSpace(cand); s != "" {
				return s
			}
		}
	}
	if c.ConsignmentNumber > 0 {
		return fmt.Sprintf("CON-%d", c.ConsignmentNumber)
	}
	return fmt.Sprintf("CON-%d", c.ID)
}

func reconcileInvoiceLines(c domain.Consignment, doc *ConsignmentDocumentMeta, lines []InvoiceLine) []InvoiceLine {
	out := make([]InvoiceLine, 0, max(len(lines), 1))
	hasAnyPrice := false
	for _, l := range lines {
		if !l.UnitPrice.IsZero() {
			hasAnyPrice = true
		}
		out = append(out, l)
	}

	if !hasAnyPrice {
		out = applyDocumentHeaderTotal(c, doc, out)
	}
	if len(out) == 0 {
		return []InvoiceLine{defaultShipmentSummaryLine(c, fmt.Sprintf("Consignment #%d", c.ConsignmentNumber), domain.Decimal{}, false)}
	}
	return out
}

func applyDocumentHeaderTotal(c domain.Consignment, doc *ConsignmentDocumentMeta, lines []InvoiceLine) []InvoiceLine {
	if doc == nil || strings.TrimSpace(doc.TotalSum) == "" {
		return lines
	}
	totalDec, err := domain.ParseDecimal(strings.TrimSpace(doc.TotalSum))
	if err != nil || totalDec.IsZero() || totalDec.IsNegative() {
		return lines
	}
	switch {
	case len(lines) == 1 && !lines[0].Quantity.IsZero() && !lines[0].Quantity.IsNegative():
		totF, _ := strconv.ParseFloat(totalDec.String(), 64)
		qtyF, _ := strconv.ParseFloat(lines[0].Quantity.String(), 64)
		if qtyF > 0 {
			unitPrice := roundMoney(totF / qtyF)
			if upDec, pErr := domain.ParseDecimal(fmt.Sprintf("%.2f", unitPrice)); pErr == nil {
				lines[0].UnitPrice = upDec
				lines[0].ExplicitLineTotal = &totalDec
			}
		}
		return lines
	case len(lines) == 0:
		return []InvoiceLine{defaultShipmentSummaryLine(c, fmt.Sprintf("Consignment #%d", c.ConsignmentNumber), totalDec, true)}
	default:
		return []InvoiceLine{defaultShipmentSummaryLine(c, summarizeLineParts(c, lines), totalDec, true)}
	}
}

func summarizeLineParts(c domain.Consignment, lines []InvoiceLine) string {
	parts := make([]string, 0, len(lines))
	for _, l := range lines {
		if p := strings.TrimSpace(l.Part); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) > 0 && len(parts) <= maxSummaryNamedParts {
		return fmt.Sprintf("Consignment #%d: %s", c.ConsignmentNumber, strings.Join(parts, ", "))
	}
	return fmt.Sprintf("Consignment #%d (%d items)", c.ConsignmentNumber, len(lines))
}

func defaultShipmentSummaryLine(c domain.Consignment, desc string, amount domain.Decimal, explicitTotal bool) InvoiceLine {
	one, _ := domain.ParseDecimal("1")
	line := InvoiceLine{
		ItemNumber:  one,
		Part:        fmt.Sprintf("SHIPMENT-%d", c.ConsignmentNumber),
		Description: desc,
		Quantity:    one,
		UnitCode:    zugferd.DefaultUnitCode,
		UnitPrice:   amount,
	}
	if explicitTotal {
		line.ExplicitLineTotal = &amount
	}
	return line
}

func buildSellerParty(in ZUGFeRDInvoiceInput, sellerCC string) zugferd.Party {
	sellerName := strings.TrimSpace(in.Seller.Name)
	if sellerName == "" {
		sellerName = strings.TrimSpace(in.Consignment.Company)
	}
	if sellerName == "" {
		sellerName = "Sender"
	}
	seller := zugferd.Party{
		ID:                      strings.TrimSpace(in.Seller.ID),
		Name:                    sellerName,
		Description:             strings.TrimSpace(in.Seller.Description),
		LegalRegistrationID:     strings.TrimSpace(in.Seller.LegalRegistrationID),
		LegalRegistrationScheme: strings.TrimSpace(in.Seller.LegalRegistrationScheme),
		Address: zugferd.PostalAddress{
			Postcode:    strings.TrimSpace(in.Seller.Postcode),
			LineOne:     strings.TrimSpace(in.Seller.Street),
			City:        strings.TrimSpace(in.Seller.City),
			CountryCode: sellerCC,
			SubDivision: strings.TrimSpace(in.Seller.SubDivision),
		},
		ElectronicAddress:       strings.TrimSpace(in.Seller.ElectronicAddress),
		ElectronicAddressScheme: strings.TrimSpace(in.Seller.ElectronicAddressScheme),
		TaxNumber:               strings.TrimSpace(in.Seller.TaxNumber),
		VATID:                   zugferd.NormalizeVATIdentifier(in.Seller.VATID, sellerCC),
	}
	if strings.TrimSpace(in.Seller.ContactName) != "" ||
		strings.TrimSpace(in.Seller.ContactPhone) != "" ||
		strings.TrimSpace(in.Seller.ContactEmail) != "" {
		seller.Contact = &zugferd.Contact{
			PersonName: strings.TrimSpace(in.Seller.ContactName),
			Phone:      strings.TrimSpace(in.Seller.ContactPhone),
			Email:      strings.TrimSpace(in.Seller.ContactEmail),
		}
	}
	return seller
}

func buildBuyerParty(in ZUGFeRDInvoiceInput, buyerCC string) zugferd.Party {
	buyerName := strings.TrimSpace(in.Buyer.Name1)
	if buyerName == "" {
		buyerName = strings.TrimSpace(in.Consignment.RecipientName)
	}
	if buyerName == "" {
		buyerName = "Customer"
	}
	buyerStreet := strings.TrimSpace(strings.TrimSpace(in.Buyer.Street1) + " " + strings.TrimSpace(in.Buyer.HouseNumber))
	return zugferd.Party{
		Name: buyerName,
		Address: zugferd.PostalAddress{
			Postcode:    strings.TrimSpace(in.Buyer.Zip),
			LineOne:     buyerStreet,
			City:        strings.TrimSpace(in.Buyer.City),
			CountryCode: buyerCC,
		},
		ElectronicAddress: strings.TrimSpace(in.BuyerEmail),
		VATID:             zugferd.NormalizeVATIdentifier(in.Consignment.CustomerVATNumber, buyerCC),
	}
}

func buildZUGFeRDLineItems(lines []InvoiceLine, vatClass vatClassification) ([]zugferd.LineItem, float64) {
	zLines := make([]zugferd.LineItem, 0, len(lines))
	var netSum float64
	for i, l := range lines {
		lineID := formatCleanDecimal(l.ItemNumber)
		if lineID == "" || lineID == "0" {
			lineID = strconv.Itoa(i + 1)
		}
		qty, _ := strconv.ParseFloat(l.Quantity.String(), 64)
		if math.IsNaN(qty) || math.IsInf(qty, 0) {
			qty = 1
		}
		unitPrice, _ := strconv.ParseFloat(l.UnitPrice.String(), 64)
		if math.IsNaN(unitPrice) || math.IsInf(unitPrice, 0) || unitPrice < 0 {
			unitPrice = 0
		}
		var lineTotal float64
		if l.ExplicitLineTotal != nil {
			lineTotal, _ = strconv.ParseFloat(l.ExplicitLineTotal.String(), 64)
			qty = zugferd.ReconcileQuantity(lineTotal, unitPrice, qty)
		} else {
			lineTotal = roundMoney(qty * unitPrice)
		}
		netSum += lineTotal

		name, desc := formatZUGFeRDLineLabel(lineID, l)
		unitCode := strings.TrimSpace(l.UnitCode)
		if unitCode == "" {
			unitCode = MapUNECERec20Unit(l.QuantityUnit)
		}
		zLines = append(zLines, zugferd.LineItem{
			ID:              lineID,
			Name:            name,
			Description:     desc,
			UnitPrice:       roundMoney(unitPrice),
			UnitCode:        unitCode,
			BilledQuantity:  qty,
			TaxTypeCode:     zugferd.DefaultTaxTypeCode,
			TaxCategoryCode: vatClass.categoryCode,
			TaxRatePercent:  vatClass.ratePercent,
			LineTotal:       roundMoney(lineTotal),
		})
	}
	return zLines, roundMoney(netSum)
}

func formatZUGFeRDLineLabel(lineID string, l InvoiceLine) (string, string) {
	name := strings.TrimSpace(l.Part)
	desc := strings.TrimSpace(l.Description)
	hs := strings.TrimSpace(l.CommodityCode)
	switch {
	case name == "":
		name = desc
		desc = ""
	case desc != "" && hs != "":
		desc = fmt.Sprintf("%s (HS %s)", desc, hs)
	case desc == "" && hs != "":
		desc = "HS " + hs
	}
	if name == "" {
		name = "Item " + lineID
	}
	return name, desc
}

func buildInvoiceNotes(in ZUGFeRDInvoiceInput, vatClass vatClassification) []string {
	var notes []string
	if in.Document != nil && strings.TrimSpace(in.Document.Incoterm) != "" {
		notes = append(notes, "Incoterm: "+strings.TrimSpace(in.Document.Incoterm))
	}
	if in.Consignment.ConsignmentNumber > 0 {
		notes = append(notes, fmt.Sprintf("Consignment #%d", in.Consignment.ConsignmentNumber))
	}
	if vatClass.exemptText != "" {
		notes = append(notes, vatClass.exemptText)
	}
	return notes
}

// BuildZUGFeRDInvoice converts okuri domain/document data into a validated [zugferd.Invoice].
func BuildZUGFeRDInvoice(in ZUGFeRDInvoiceInput) (zugferd.Invoice, error) {
	meta, err := resolveInvoiceMetadata(in)
	if err != nil {
		return zugferd.Invoice{}, err
	}

	zLines, netSum := buildZUGFeRDLineItems(meta.lines, meta.vatClass)
	taxAmount := roundMoney(netSum * (meta.vatClass.ratePercent / percentDivisor))
	grandTotal := roundMoney(netSum + taxAmount)

	typeCode := zugferd.DefaultTypeCode
	if in.Document != nil && strings.EqualFold(strings.TrimSpace(in.Document.DocumentType), "RF") &&
		meta.profile != zugferd.ConformanceLevelXRechnung {
		typeCode = "325" // Proforma invoice
	}

	paymentDays := in.PaymentDays
	if paymentDays <= 0 {
		paymentDays = DefaultPaymentDueDays
	}
	dueDate := meta.issueDate.AddDate(0, 0, paymentDays)
	termsText := strings.TrimSpace(in.PaymentTermsText)
	if termsText == "" {
		termsText = fmt.Sprintf("Payable within %d days net (%s)", paymentDays, dueDate.Format(dateDisplayLayout))
	}

	inv := zugferd.Invoice{
		GuidelineID:      zugferd.GuidelineForConformanceLevel(meta.profile),
		ID:               meta.invoiceID,
		TypeCode:         typeCode,
		IssueDate:        meta.issueDate,
		Notes:            buildInvoiceNotes(in, meta.vatClass),
		BuyerReference:   meta.buyerRef,
		PaymentReference: meta.invoiceID,
		Currency:         meta.currency,
		DeliveryDate:     in.Consignment.ConsignmentDate.UTC(),
		Seller:           buildSellerParty(in, meta.sellerCC),
		Buyer:            buildBuyerParty(in, meta.buyerCC),
		LineItems:        zLines,
		PaymentTerms: &zugferd.PaymentTerms{
			Description: termsText,
			DueDate:     dueDate,
		},
		Taxes: []zugferd.TradeTax{{
			CalculatedAmount:    taxAmount,
			BasisAmount:         netSum,
			TypeCode:            zugferd.DefaultTaxTypeCode,
			CategoryCode:        meta.vatClass.categoryCode,
			RatePercent:         meta.vatClass.ratePercent,
			ExemptionReason:     meta.vatClass.exemptText,
			ExemptionReasonCode: meta.vatClass.exemptCode,
		}},
		Totals: &zugferd.MonetaryTotals{
			LineTotal:     netSum,
			TaxBasisTotal: netSum,
			TaxTotal:      taxAmount,
			GrandTotal:    grandTotal,
			DuePayable:    grandTotal,
		},
	}

	if meta.profile == zugferd.ConformanceLevelXRechnung {
		inv.BusinessProcess = zugferd.BusinessProcessPeppolBilling
	}
	if iban := strings.TrimSpace(in.Seller.IBAN); iban != "" {
		inv.PaymentMeans = &zugferd.PaymentMeans{
			TypeCode:    zugferd.DefaultPaymentMeansTypeCode,
			IBAN:        iban,
			AccountName: strings.TrimSpace(in.Seller.AccountName),
			BIC:         strings.TrimSpace(in.Seller.BIC),
		}
	}
	if meta.profile == zugferd.ConformanceLevelMinimum || meta.profile == zugferd.ConformanceLevelBasicWL {
		inv.LineItems = nil
	}
	return inv, nil
}

// BuildZUGFeRDXML builds the Factur-X / ZUGFeRD / XRechnung CrossIndustryInvoice XML bytes.
func BuildZUGFeRDXML(in ZUGFeRDInvoiceInput) ([]byte, zugferd.Invoice, error) {
	inv, err := BuildZUGFeRDInvoice(in)
	if err != nil {
		return nil, zugferd.Invoice{}, err
	}
	xmlBytes, err := zugferd.BuildXML(inv)
	if err != nil {
		return nil, inv, fmt.Errorf("build zugferd XML: %w", err)
	}
	return xmlBytes, inv, nil
}

// ValidateZUGFeRDInvoice builds the invoice and evaluates both core CII XML
// generation and XRechnung 3.0.2 business rules (`BR-DE-*`, `BR-CO-25/26`, etc.).
func ValidateZUGFeRDInvoice(in ZUGFeRDInvoiceInput) (ZUGFeRDValidationReport, error) {
	profile, err := ParseZUGFeRDProfile(string(in.Profile))
	if err != nil {
		return ZUGFeRDValidationReport{}, err
	}
	inv, err := BuildZUGFeRDInvoice(in)
	if err != nil {
		return ZUGFeRDValidationReport{}, err
	}
	rep := ZUGFeRDValidationReport{
		Profile:            string(profile),
		GuidelineID:        inv.GuidelineID,
		AttachmentFileName: zugferd.DefaultAttachmentFileName(profile),
		InvoiceID:          inv.ID,
		Currency:           inv.Currency,
		LineCount:          len(inv.LineItems),
	}
	if len(inv.Taxes) > 0 {
		rep.VATCategory = inv.Taxes[0].CategoryCode
		rep.VATRatePercent = inv.Taxes[0].RatePercent
	}
	if inv.Totals != nil {
		rep.NetTotal = fmt.Sprintf("%.2f", inv.Totals.TaxBasisTotal)
		rep.TaxTotal = fmt.Sprintf("%.2f", inv.Totals.TaxTotal)
		rep.GrossTotal = fmt.Sprintf("%.2f", inv.Totals.GrandTotal)
	}
	if _, xmlErr := zugferd.BuildXML(inv); xmlErr != nil {
		rep.ValidCII = false
		rep.CIIError = xmlErr.Error()
	} else {
		rep.ValidCII = true
	}

	xrInv := inv
	xrInv.GuidelineID = zugferd.GuidelineXRechnung3p0
	xrInv.BusinessProcess = zugferd.BusinessProcessPeppolBilling
	if xrErr := zugferd.ValidateXRechnung(xrInv); xrErr != nil {
		rep.ValidXRechnung = false
		for line := range strings.SplitSeq(xrErr.Error(), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				rep.XRechnungIssues = append(rep.XRechnungIssues, trimmed)
			}
		}
	} else {
		rep.ValidXRechnung = true
	}
	return rep, nil
}

// BuildCommercialInvoicePayloadFromZUGFeRD constructs the visual PDF template
// source map so that human-readable invoice numbers, seller/buyer details,
// line items, VAT breakdown, and totals match the embedded ZUGFeRD XML 1:1.
func BuildCommercialInvoicePayloadFromZUGFeRD(
	in ZUGFeRDInvoiceInput,
	inv zugferd.Invoice,
) (map[string]any, error) {
	meta, err := resolveInvoiceMetadata(in)
	if err != nil {
		return nil, err
	}
	base, err := BuildCommercialInvoicePayload(in.Consignment, in.Buyer, inv.Currency, meta.lines)
	if err != nil {
		return nil, err
	}
	invoiceTitle := "COMMERCIAL INVOICE:"
	if in.Document != nil && strings.EqualFold(strings.TrimSpace(in.Document.DocumentType), "RF") {
		invoiceTitle = "CUSTOMS INVOICE:"
	}
	base["InvoiceTitle"] = invoiceTitle
	base["InvoiceNumber"] = inv.ID
	base["InvoiceDate"] = inv.IssueDate.UTC().Format(dateDisplayLayout)
	base["BuyerReference"] = inv.BuyerReference
	base["SellerName"] = inv.Seller.Name
	base["SellerStreet"] = strings.TrimSpace(inv.Seller.Address.LineOne)
	base["SellerCityLine"] = formatCityCountryLine(inv.Seller.Address.Postcode, inv.Seller.Address.City, inv.Seller.Address.CountryCode)
	base["SellerAddress"] = formatPostalAddress(inv.Seller.Address)
	base["SellerPhone"] = strings.TrimSpace(in.Seller.ContactPhone)
	base["SellerFax"] = strings.TrimSpace(in.Seller.Fax)
	base["SellerEmail"] = strings.TrimSpace(in.Seller.ContactEmail)
	base["SellerWebsite"] = strings.TrimSpace(in.Seller.Website)
	base["LogoText"] = strings.TrimSpace(in.Seller.LogoText)
	base["LogoTagline"] = strings.TrimSpace(in.Seller.LogoTagline)
	base["LogoDataURI"] = strings.TrimSpace(in.Seller.LogoDataURI)
	logoMIME, logoB64 := splitLogoDataURI(in.Seller.LogoDataURI)
	base["LogoMIME"] = logoMIME
	base["LogoBase64"] = logoB64
	base["SellerVAT"] = inv.Seller.VATID
	base["SellerTaxNumber"] = inv.Seller.TaxNumber
	base["BuyerCountry"] = inv.Buyer.Address.CountryCode
	base["ShippingCountry"] = inv.Buyer.Address.CountryCode
	base["ZUGFeRDProfile"] = string(meta.profile)
	base["ZUGFeRDAttachment"] = zugferd.DefaultAttachmentFileName(meta.profile)
	base["ShippingDelivery"] = strings.TrimSpace(in.ShippingDelivery)
	base["PackingSummary"] = strings.TrimSpace(in.PackingSummary)
	base["PackingDims"] = strings.TrimSpace(in.PackingDims)
	base["GrossWeight"] = strings.TrimSpace(in.GrossWeight)
	base["NetWeight"] = strings.TrimSpace(in.NetWeight)
	base["TermsText"] = strings.TrimSpace(in.Seller.TermsText)
	signatory := strings.TrimSpace(in.Signatory)
	if signatory == "" {
		signatory = strings.TrimSpace(in.Seller.Signatory)
	}
	base["Signatory"] = signatory
	base["LegalFooterLines"] = in.Seller.LegalFooterLines
	applyDocumentMetaToPayload(base, in.Document)
	applyPaymentAndTotalsToPayload(base, inv)
	base["VATCategory"] = meta.vatClass.categoryCode
	base["VATRatePercent"] = fmt.Sprintf("%.2f", meta.vatClass.ratePercent)
	base["VATExemptionReason"] = meta.vatClass.exemptText
	return base, nil
}

func applyDocumentMetaToPayload(base map[string]any, doc *ConsignmentDocumentMeta) {
	if doc == nil {
		return
	}
	base["DeliveryNoteNo"] = strings.TrimSpace(doc.DeliveryNoteNo)
	orderNr := strings.TrimSpace(doc.CustomerOrderNr)
	if orderNr == "" {
		orderNr = strings.TrimSpace(doc.OrderNumber)
	}
	base["OrderNumber"] = orderNr
	if fwd := strings.TrimSpace(doc.ForwarderName); fwd != "" {
		base["ForwarderName"] = fwd
	}
	if inc := strings.TrimSpace(doc.Incoterm); inc != "" {
		base["Incoterm"] = inc
	}
	if base["GrossWeight"] == "" && strings.TrimSpace(doc.GrossWeight) != "" {
		base["GrossWeight"] = strings.TrimSpace(doc.GrossWeight)
	}
}

func applyPaymentAndTotalsToPayload(base map[string]any, inv zugferd.Invoice) {
	if inv.PaymentTerms != nil {
		base["PaymentTerms"] = inv.PaymentTerms.Description
		if !inv.PaymentTerms.DueDate.IsZero() {
			base["DueDate"] = inv.PaymentTerms.DueDate.UTC().Format(dateDisplayLayout)
		}
	}
	if inv.PaymentMeans != nil {
		base["SellerIBAN"] = inv.PaymentMeans.IBAN
		base["SellerBIC"] = inv.PaymentMeans.BIC
	}
	if inv.Totals == nil {
		return
	}
	if netDec, dErr := domain.ParseDecimal(fmt.Sprintf("%.2f", inv.Totals.TaxBasisTotal)); dErr == nil {
		base["NetAmount"] = formatAccountingMoney(netDec)
	}
	if taxDec, dErr := domain.ParseDecimal(fmt.Sprintf("%.2f", inv.Totals.TaxTotal)); dErr == nil {
		base["TaxAmount"] = formatAccountingMoney(taxDec)
	}
	if grossDec, dErr := domain.ParseDecimal(fmt.Sprintf("%.2f", inv.Totals.GrandTotal)); dErr == nil {
		base["TotalAmount"] = formatAccountingMoney(grossDec)
	}
}

func formatCityCountryLine(postcode, city, countryCode string) string {
	cityPart := strings.TrimSpace(strings.TrimSpace(postcode) + " " + strings.TrimSpace(city))
	cc := FormatCountryNamePlain(countryCode)
	switch {
	case cityPart != "" && cc != "":
		return cityPart + ", " + cc
	case cityPart != "":
		return cityPart
	default:
		return cc
	}
}

func formatPostalAddress(a zugferd.PostalAddress) string {
	parts := make([]string, 0, 3)
	if s := strings.TrimSpace(a.LineOne); s != "" {
		parts = append(parts, s)
	}
	cityLine := strings.TrimSpace(strings.TrimSpace(a.Postcode) + " " + strings.TrimSpace(a.City))
	if cityLine != "" {
		parts = append(parts, cityLine)
	}
	if cc := strings.TrimSpace(a.CountryCode); cc != "" {
		parts = append(parts, cc)
	}
	return strings.Join(parts, ", ")
}

type zugferdPackagerCache struct {
	mu    sync.Mutex
	items map[zugferd.ConformanceLevel]*zugferd.Packager
}

func (c *zugferdPackagerCache) get(profile zugferd.ConformanceLevel) (*zugferd.Packager, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = make(map[zugferd.ConformanceLevel]*zugferd.Packager)
	}
	if p, ok := c.items[profile]; ok {
		return p, nil
	}
	p, err := zugferd.NewPackager(zugferd.WithConformanceLevel(profile))
	if err != nil {
		return nil, fmt.Errorf("init zugferd packager (%s): %w", profile, err)
	}
	c.items[profile] = p
	return p, nil
}

// RenderCommercialInvoiceZUGFeRD renders the visual A4 Commercial Invoice PDF
// via csspdf and packages it in memory with the Factur-X / ZUGFeRD / XRechnung
// CII XML into a PDF/A-3 hybrid e-invoice via github.com/otuschhoff/zugferd-go.
func (r *PDFRenderer) RenderCommercialInvoiceZUGFeRD(
	ctx context.Context,
	in ZUGFeRDInvoiceInput,
) ([]byte, []byte, zugferd.Invoice, error) {
	if r == nil {
		return nil, nil, zugferd.Invoice{}, errors.New("pdf renderer is required")
	}
	profile, err := ParseZUGFeRDProfile(string(in.Profile))
	if err != nil {
		return nil, nil, zugferd.Invoice{}, err
	}
	in.Profile = profile

	xmlBytes, inv, err := BuildZUGFeRDXML(in)
	if err != nil {
		return nil, nil, zugferd.Invoice{}, err
	}
	payload, err := BuildCommercialInvoicePayloadFromZUGFeRD(in, inv)
	if err != nil {
		return nil, nil, zugferd.Invoice{}, err
	}
	visualPDF, err := r.RenderBytes(ctx, DocCommercialInvoice, payload)
	if err != nil {
		return nil, nil, zugferd.Invoice{}, err
	}
	packager, err := r.zugferdPackagers.get(profile)
	if err != nil {
		return nil, nil, zugferd.Invoice{}, err
	}
	pdfA3, embeddedXML, err := packager.PackageBytes(ctx, zugferd.PackageRequest{
		PDF: visualPDF,
		XML: xmlBytes,
	})
	if err != nil {
		return nil, nil, zugferd.Invoice{}, fmt.Errorf("package ZUGFeRD PDF/A-3 (%s): %w", profile, err)
	}
	return pdfA3, embeddedXML, inv, nil
}
