// Package reports implements pure-Go A4 shipping PDF generation via
// github.com/otuschhoff/csspdf, streaming Excel (.xlsx) and CSV exports,
// and context-bounded RFC 8011 IPP network printing.
package reports

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"github.com/otuschhoff/csspdf"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/otuschhoff/okuri/domain"
)

// Error is a constant sentinel error type compatible with gochecknoglobals.
type Error string

// Error implements the error interface.
func (e Error) Error() string {
	return string(e)
}

const (
	// ErrUnknownDocument indicates an unrecognized [DocumentType] was requested.
	ErrUnknownDocument Error = "unknown report document type"
	// ErrIPPFailed indicates an IPP Print-Job request failed or returned an IPP error status.
	ErrIPPFailed Error = "ipp print job failed"

	templateDir       = "templates"
	cssFileName       = "shipping.css"
	flowFileName      = "flow.json"
	dateDisplayLayout = "2006-01-02"

	keyConsignmentNumber  = "ConsignmentNumber"
	keyCompany            = "Company"
	keyConsignmentDate    = "ConsignmentDate"
	keyState              = "State"
	keyDestinationCountry = "DestinationCountry"
	keyCustomerVAT        = "CustomerVAT"
	keyDescription        = "Description"
	keyPart               = "Part"
	keyQuantity           = "Quantity"
	keyQuantityUnit       = "QuantityUnit"

	fontFamilyGoSans     = "GoSans"
	fontFamilyHelvetica  = "Helvetica"
	fontFileGoRegular    = "GoSans-Regular.ttf"
	fontFileGoBold       = "GoSans-Bold.ttf"
	fontFileGoItalic     = "GoSans-Italic.ttf"
	fontFileGoBoldItalic = "GoSans-BoldItalic.ttf"
	unitCodeSet          = "SET"
)

//go:embed templates/*.html templates/*.css templates/*.json
var embeddedTemplates embed.FS

// DocumentType identifies one of okuri's five supported A4 shipping PDF templates.
type DocumentType string

const (
	// DocDeliveryNote renders a consignment delivery note with line items and serial numbers.
	DocDeliveryNote DocumentType = "delivery_note"
	// DocPackingList renders a consignment packing list with gross weights and NVE/tracking IDs.
	DocPackingList DocumentType = "packing_list"
	// DocCommercialInvoice renders a commercial invoice with commodity codes and line totals.
	DocCommercialInvoice DocumentType = "commercial_invoice"
	// DocConsignmentManifest renders a multi-consignment dispatch manifest.
	DocConsignmentManifest DocumentType = "consignment_manifest"
	// DocPrefCalcBOM renders a preference-calculation BOM origin rollup summary.
	DocPrefCalcBOM DocumentType = "prefcalc_bom"
)

func (dt DocumentType) templateFile() (string, error) {
	switch dt {
	case DocDeliveryNote:
		return "delivery_note.html", nil
	case DocPackingList:
		return "packing_list.html", nil
	case DocCommercialInvoice:
		return "commercial_invoice.html", nil
	case DocConsignmentManifest:
		return "consignment_manifest.html", nil
	case DocPrefCalcBOM:
		return "prefcalc_bom.html", nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnknownDocument, dt)
	}
}

// PDFRendererOptions configures [NewPDFRenderer].
type PDFRendererOptions struct {
	OverrideDir string
	Locale      string
	Now         func() time.Time
}

// PDFRenderer renders A4 shipping PDFs in pure Go using [csspdf], loading embedded
// templates by default with optional [os.Root]-confined overrides from OverrideDir.
type PDFRenderer struct {
	overrideDir      string
	locale           string
	now              func() time.Time
	zugferdPackagers zugferdPackagerCache
}

// NewPDFRenderer constructs a [PDFRenderer].
func NewPDFRenderer(opts PDFRendererOptions) *PDFRenderer {
	locale := strings.TrimSpace(opts.Locale)
	if locale == "" {
		locale = csspdf.DefaultLocale
	}
	return &PDFRenderer{
		overrideDir: strings.TrimSpace(opts.OverrideDir),
		locale:      locale,
		now:         opts.Now,
	}
}

// EmbeddedCSS returns the embedded shipping.css stylesheet text (used for CSS conformity checks).
func EmbeddedCSS() (string, error) {
	b, err := embeddedTemplates.ReadFile(path.Join(templateDir, cssFileName))
	if err != nil {
		return "", fmt.Errorf("read embedded css: %w", err)
	}
	return string(b), nil
}

// Render writes the rendered A4 PDF for docType and sourceData to out.
func (r *PDFRenderer) Render(ctx context.Context, docType DocumentType, sourceData map[string]any, out io.Writer) error {
	input, err := r.buildInput(docType, sourceData)
	if err != nil {
		return err
	}
	if err := csspdf.RenderToWriterContext(ctx, input, out); err != nil {
		return fmt.Errorf("render pdf %s: %w", docType, err)
	}
	return nil
}

// RenderBytes renders docType and sourceData into an in-memory PDF byte slice.
func (r *PDFRenderer) RenderBytes(ctx context.Context, docType DocumentType, sourceData map[string]any) ([]byte, error) {
	input, err := r.buildInput(docType, sourceData)
	if err != nil {
		return nil, err
	}
	pdfBytes, err := csspdf.RenderToBytesContext(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("render pdf bytes %s: %w", docType, err)
	}
	return pdfBytes, nil
}

type embeddedFontResolver struct{}

func (embeddedFontResolver) ReadFile(_ context.Context, name string, maxBytes int64) ([]byte, error) {
	var data []byte
	switch name {
	case fontFileGoRegular:
		data = goregular.TTF
	case fontFileGoBold:
		data = gobold.TTF
	case fontFileGoItalic:
		data = goitalic.TTF
	case fontFileGoBoldItalic:
		data = gobolditalic.TTF
	default:
		return nil, fs.ErrNotExist
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("embedded font %q exceeds limit %d", name, maxBytes)
	}
	// Clone the package-global TTF slice: gofpdf mutates font buffer checksum bytes in-place during subsetting.
	return bytes.Clone(data), nil
}

func (embeddedFontResolver) ReadDir(_ context.Context, _ string) ([]fs.DirEntry, error) {
	return nil, fs.ErrNotExist
}

func defaultEmbeddedFontRegistrations() []csspdf.FontRegistration {
	return []csspdf.FontRegistration{
		{Family: fontFamilyGoSans, Style: "", Sources: []string{fontFileGoRegular}},
		{Family: fontFamilyGoSans, Style: "B", Sources: []string{fontFileGoBold}},
		{Family: fontFamilyGoSans, Style: "I", Sources: []string{fontFileGoItalic}},
		{Family: fontFamilyGoSans, Style: "BI", Sources: []string{fontFileGoBoldItalic}},
		// Override csspdf's default Helvetica face with embedded TrueType so all tables/text
		// emit ISO 19005-3 PDF/A-3 compliant embedded Type0 fonts (zero unembedded Type1 fonts).
		{Family: fontFamilyHelvetica, Style: "", Sources: []string{fontFileGoRegular}},
		{Family: fontFamilyHelvetica, Style: "B", Sources: []string{fontFileGoBold}},
		{Family: fontFamilyHelvetica, Style: "I", Sources: []string{fontFileGoItalic}},
		{Family: fontFamilyHelvetica, Style: "BI", Sources: []string{fontFileGoBoldItalic}},
	}
}

func (r *PDFRenderer) buildInput(docType DocumentType, sourceData map[string]any) (csspdf.RenderInput, error) {
	htmlFile, err := docType.templateFile()
	if err != nil {
		return csspdf.RenderInput{}, err
	}
	htmlBytes, err := r.readTemplateAsset(htmlFile)
	if err != nil {
		return csspdf.RenderInput{}, err
	}
	cssBytes, err := r.readTemplateAsset(cssFileName)
	if err != nil {
		return csspdf.RenderInput{}, err
	}
	flowBytes, err := r.readTemplateAsset(flowFileName)
	if err != nil {
		return csspdf.RenderInput{}, err
	}
	var flow csspdf.Flow
	if err := json.Unmarshal(flowBytes, &flow); err != nil {
		return csspdf.RenderInput{}, fmt.Errorf("decode flow json: %w", err)
	}
	return csspdf.RenderInput{
		Assets: csspdf.Assets{
			HTML:       string(htmlBytes),
			CSS:        string(cssBytes),
			Flow:       flow,
			SourceData: sourceData,
		},
		PageFormat:        "A4",
		DefaultLocale:     r.locale,
		Now:               r.now,
		ResourceResolver:  embeddedFontResolver{},
		FontRegistrations: defaultEmbeddedFontRegistrations(),
	}, nil
}

func (r *PDFRenderer) readTemplateAsset(name string) ([]byte, error) {
	if r.overrideDir != "" {
		root, err := os.OpenRoot(r.overrideDir)
		if err == nil {
			defer func() { _ = root.Close() }()
			if data, readErr := root.ReadFile(name); readErr == nil {
				return data, nil
			}
		}
	}
	data, err := embeddedTemplates.ReadFile(path.Join(templateDir, name))
	if err != nil {
		return nil, fmt.Errorf("read template %q: %w", name, err)
	}
	return data, nil
}

// BuildDeliveryNotePayload converts domain entities into template source data for [DocDeliveryNote].
func BuildDeliveryNotePayload(
	c domain.Consignment,
	recipient domain.Address,
	items []domain.DocumentItem,
	serialsByItemGUID map[string][]domain.DocumentItemSerialNumber,
) map[string]any {
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		snList := serialsByItemGUID[it.GUID]
		snCodes := make([]string, 0, len(snList))
		for _, sn := range snList {
			snCodes = append(snCodes, sn.SerialNumber)
		}
		rows = append(rows, map[string]any{
			"ItemNumber":    formatInvoicePos(it.ItemNumber),
			"Part":          it.Part,
			keyDescription:  it.Description1,
			"Description2":  it.Description2,
			"Quantity":      formatCleanDecimal(it.Quantity),
			keyQuantityUnit: formatUnitEN(it.QuantityUnit),
			"Serials":       strings.Join(snCodes, ", "),
		})
	}
	out := map[string]any{
		keyConsignmentNumber:  c.ConsignmentNumber,
		keyCompany:            strings.TrimSpace(c.Company),
		keyConsignmentDate:    c.ConsignmentDate.UTC().Format(dateDisplayLayout),
		keyState:              formatConsignmentState(c.State),
		keyDestinationCountry: c.DestinationCountry,
		"RecipientName":       recipient.Name1,
		"RecipientName2":      recipient.Name2,
		"RecipientStreet":     strings.TrimSpace(strings.TrimSpace(recipient.Street1) + " " + strings.TrimSpace(recipient.HouseNumber)),
		"RecipientCityLine":   strings.TrimSpace(strings.TrimSpace(recipient.Zip) + " " + strings.TrimSpace(recipient.City)),
		"RecipientAddress":    formatAddressLine(recipient),
		"Items":               rows,
	}
	initLetterheadDefaults(out)
	return out
}

// BuildPackingListPayload converts domain entities into template source data for [DocPackingList].
func BuildPackingListPayload(
	c domain.Consignment,
	nodes []domain.Packing,
	dataByPackingGUID map[string][]domain.PackingData,
) (map[string]any, error) {
	rows := make([]map[string]any, 0, len(nodes))
	var totalWeight domain.Decimal
	containerCount := 0
	for _, n := range nodes {
		if !n.IsPart {
			containerCount++
		}
		var addErr error
		totalWeight, addErr = totalWeight.Add(n.GrossWeight)
		if addErr != nil {
			return nil, fmt.Errorf("sum packing gross weight: %w", addErr)
		}
		pdList := dataByPackingGUID[n.GUID]
		trackParts := make([]string, 0, len(pdList))
		for _, pd := range pdList {
			if pd.TrackingNumber != "" {
				trackParts = append(trackParts, pd.TrackingNumber)
			} else if pd.NVE != "" {
				trackParts = append(trackParts, pd.NVE)
			}
		}
		if len(trackParts) == 0 {
			if n.TrackingNumber != "" {
				trackParts = append(trackParts, n.TrackingNumber)
			} else if n.NVE != "" {
				trackParts = append(trackParts, n.NVE)
			}
		}
		code := n.PackingCode
		if code == "" && n.IsPart {
			code = n.Part
		}
		rows = append(rows, map[string]any{
			"Level":         n.Level,
			"Numeration":    n.Numeration,
			"PackingCode":   code,
			"IsPart":        n.IsPart,
			keyPart:         n.Part,
			keyQuantity:     formatCleanDecimal(n.Quantity),
			keyQuantityUnit: n.QuantityUnit,
			keyDescription:  n.Description,
			"Count":         n.Count,
			"GrossWeight":   formatCleanDecimal(n.GrossWeight),
			"Tracking":      strings.Join(trackParts, ", "),
		})
	}
	out := map[string]any{
		keyConsignmentNumber:  c.ConsignmentNumber,
		keyCompany:            strings.TrimSpace(c.Company),
		keyConsignmentDate:    c.ConsignmentDate.UTC().Format(dateDisplayLayout),
		keyDestinationCountry: c.DestinationCountry,
		"PackageCount":        containerCount,
		"Packages":            rows,
		"TotalGrossWeight":    formatCleanDecimal(totalWeight),
	}
	initLetterheadDefaults(out)
	return out, nil
}

// InvoiceLine represents a priced line item for [DocCommercialInvoice].
type InvoiceLine struct {
	ItemNumber        domain.Decimal
	Part              string
	Description       string
	Description2      string
	CommodityCode     string
	CountryOfOrigin   string
	Quantity          domain.Decimal
	QuantityUnit      string
	UnitCode          string
	UnitPrice         domain.Decimal
	ExplicitLineTotal *domain.Decimal
}

func splitLogoDataURI(uri string) (string, string) {
	trimmed := strings.TrimSpace(uri)
	if !strings.HasPrefix(trimmed, "data:") {
		return "", ""
	}
	comma := strings.IndexByte(trimmed, ',')
	if comma < 0 {
		return "", ""
	}
	header := strings.ToLower(strings.TrimSpace(trimmed[len("data:"):comma]))
	if !strings.HasSuffix(header, ";base64") {
		return "", ""
	}
	mimeType := strings.TrimSuffix(header, ";base64")
	switch mimeType {
	case "image/png", "image/jpeg", "image/gif", "image/svg+xml":
		return mimeType, strings.TrimSpace(trimmed[comma+1:])
	default:
		return "", ""
	}
}

func initLetterheadDefaults(m map[string]any) {
	for _, k := range []string{
		"SellerName", "SellerStreet", "SellerCityLine", "SellerAddress", "SellerPhone", "SellerFax", "SellerWebsite",
		"LogoText", "LogoTagline", "LogoDataURI", "LogoMIME", "LogoBase64",
	} {
		if _, exists := m[k]; !exists {
			m[k] = ""
		}
	}
	if _, exists := m["LegalFooterLines"]; !exists {
		m["LegalFooterLines"] = []string{}
	}
}

func formatInvoicePos(d domain.Decimal) string {
	s := formatCleanDecimal(d)
	if len(s) == 1 && s[0] >= '0' && s[0] <= '9' {
		return "0" + s
	}
	return s
}

// BuildCommercialInvoicePayload converts consignment & priced lines into template source data for [DocCommercialInvoice].
func BuildCommercialInvoicePayload(
	c domain.Consignment,
	recipient domain.Address,
	currency string,
	lines []InvoiceLine,
) (map[string]any, error) {
	rows := make([]map[string]any, 0, len(lines))
	var grandTotal domain.Decimal
	for _, l := range lines {
		var (
			lt  domain.Decimal
			err error
		)
		if l.ExplicitLineTotal != nil {
			lt = *l.ExplicitLineTotal
		} else {
			lt, err = l.Quantity.Mul(l.UnitPrice)
			if err != nil {
				return nil, fmt.Errorf("invoice line %q total: %w", l.Part, err)
			}
		}
		grandTotal, err = grandTotal.Add(lt)
		if err != nil {
			return nil, fmt.Errorf("invoice grand total: %w", err)
		}
		rows = append(rows, map[string]any{
			"ItemNumber":      formatInvoicePos(l.ItemNumber),
			keyPart:           l.Part,
			keyDescription:    l.Description,
			"Description2":    l.Description2,
			"CommodityCode":   l.CommodityCode,
			"CountryOfOrigin": l.CountryOfOrigin,
			keyQuantity:       formatCleanDecimal(l.Quantity),
			keyQuantityUnit:   formatUnitEN(l.QuantityUnit),
			"UnitPrice":       formatAccountingMoney(l.UnitPrice),
			"LineTotal":       formatAccountingMoney(lt),
		})
	}
	return map[string]any{
		keyConsignmentNumber: c.ConsignmentNumber,
		keyCompany:           strings.TrimSpace(c.Company),
		keyConsignmentDate:   c.ConsignmentDate.UTC().Format(dateDisplayLayout),
		"InvoiceTitle":       "COMMERCIAL INVOICE:",
		"InvoiceNumber":      "",
		"InvoiceDate":        "",
		"DeliveryNoteNo":     "",
		"OrderNumber":        "",
		"BuyerReference":     "",
		"RecipientName":      recipient.Name1,
		"RecipientName2":     recipient.Name2,
		"RecipientStreet":    strings.TrimSpace(strings.TrimSpace(recipient.Street1) + " " + strings.TrimSpace(recipient.HouseNumber)),
		"RecipientCityLine":  strings.TrimSpace(strings.TrimSpace(recipient.Zip) + " " + strings.TrimSpace(recipient.City)),
		"RecipientAddress":   formatAddressLine(recipient),
		"BuyerCountry":       c.DestinationCountry,
		keyCustomerVAT:       c.CustomerVATNumber,
		"ShippingName":       recipient.Name1,
		"ShippingName2":      recipient.Name2,
		"ShippingStreet":     strings.TrimSpace(strings.TrimSpace(recipient.Street1) + " " + strings.TrimSpace(recipient.HouseNumber)),
		"ShippingCityLine":   strings.TrimSpace(strings.TrimSpace(recipient.Zip) + " " + strings.TrimSpace(recipient.City)),
		"ShippingCountry":    c.DestinationCountry,
		"ShippingContact":    "",
		"ShippingPhone":      "",
		"SellerName":         "",
		"SellerStreet":       "",
		"SellerCityLine":     "",
		"SellerAddress":      "",
		"SellerPhone":        "",
		"SellerFax":          "",
		"SellerWebsite":      "",
		"LogoText":           "",
		"LogoTagline":        "",
		"LogoDataURI":        "",
		"LogoMIME":           "",
		"LogoBase64":         "",
		"SellerVAT":          "",
		"SellerTaxNumber":    "",
		"SellerIBAN":         "",
		"SellerBIC":          "",
		"ShippingDelivery":   "",
		"Incoterm":           "",
		"ForwarderName":      "",
		"PackingSummary":     "",
		"PackingDims":        "",
		"GrossWeight":        "",
		"NetWeight":          "",
		"PaymentTerms":       "",
		"DueDate":            "",
		"TermsText":          "",
		"Signatory":          "",
		"LegalFooterLines":   []string{},
		"TradeCountry":       c.TradeCountry,
		"Currency":           currency,
		"Lines":              rows,
		"NetAmount":          "",
		"TaxAmount":          "",
		"VATCategory":        "",
		"VATRatePercent":     "",
		"VATExemptionReason": "",
		"ZUGFeRDProfile":     "",
		"ZUGFeRDAttachment":  "",
		"TotalAmount":        formatAccountingMoney(grandTotal),
	}, nil
}

// BuildConsignmentManifestPayload converts a slice of consignments into template data for [DocConsignmentManifest].
func BuildConsignmentManifestPayload(company string, generatedAt time.Time, list []domain.Consignment) map[string]any {
	rows := make([]map[string]any, 0, len(list))
	for _, c := range list {
		rows = append(rows, map[string]any{
			"ID":                  c.ID,
			keyConsignmentNumber:  c.ConsignmentNumber,
			keyConsignmentDate:    c.ConsignmentDate.UTC().Format(dateDisplayLayout),
			keyState:              formatConsignmentState(c.State),
			keyDestinationCountry: c.DestinationCountry,
			keyCustomerVAT:        c.CustomerVATNumber,
			"DocumentCount":       c.DocumentCount,
		})
	}
	out := map[string]any{
		keyCompany:      strings.TrimSpace(company),
		"GeneratedDate": generatedAt.UTC().Format(dateDisplayLayout),
		"Count":         len(list),
		"Consignments":  rows,
	}
	initLetterheadDefaults(out)
	return out
}

// BuildPrefCalcBOMPayload converts an [domain.OriginRollup] into template source data for [DocPrefCalcBOM].
func BuildPrefCalcBOMPayload(rollup domain.OriginRollup) map[string]any {
	groups := make([]map[string]any, 0, len(rollup.Groups))
	for _, g := range rollup.Groups {
		groups = append(groups, map[string]any{
			"CommodityCode": g.CommodityCode,
			"LineCount":     g.LineCount,
			"TotalValue":    formatAccountingMoney(g.TotalValue),
			"SharePercent":  formatCleanDecimal(g.SharePercent),
		})
	}
	return map[string]any{
		"PartID":     rollup.PartID,
		"PartCode":   rollup.PartCode,
		"TotalValue": formatAccountingMoney(rollup.TotalValue),
		"Groups":     groups,
	}
}

func formatConsignmentState(s domain.ConsignmentState) string {
	switch strings.ToUpper(strings.TrimSpace(string(s))) {
	case "O":
		return "Open"
	case "F":
		return "Released"
	case "R":
		return "Ready"
	case "V", "S":
		return "Shipped"
	case "E":
		return "Exported"
	case "C":
		return "Closed"
	case "X":
		return "Cancelled"
	case "":
		return "Unset"
	default:
		return strings.TrimSpace(string(s))
	}
}

func formatCleanDecimal(d domain.Decimal) string {
	s := d.String()
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	return s
}

func formatUnitEN(raw string) string {
	s := strings.ToUpper(strings.TrimRight(strings.TrimSpace(raw), "."))
	switch s {
	case "", "047", "092", "765":
		return ""
	case "0", "000", "001", "002", "005", "010", "036", "ST", "STK", "STM", "EA", "PC", "PCS", "PIECE", "PIECES", "STÜCK", "STUECK":
		return "pcs"
	case "003", "004", "006", "008", "020", "20", "M", "METER", "METRE":
		return "m"
	case "10", "KG", "KILOGRAM", "KILOGRAMM":
		return "kg"
	case "011", "G", "GRAM", "GRAMM":
		return "g"
	case "L", "LITER", "LITRE":
		return "L"
	case "026", "ML", "MILLILITER":
		return "mL"
	case "025", "080", "PCK", "PKG", "PACK", "PACKUNG":
		return "pkg"
	case "070", "KRT", "KT", "CRT", "KTN", "KARTON", "BOX":
		return "ctn"
	case "091", "PAL", "PALETTE", "PALETTE(N)":
		return "pal"
	case "012", "BTL", "BEUTEL", "BAG":
		return "bag"
	case "009", "FL", "BO", "FLASCHE", "BOTTLE":
		return "btl"
	case "013", "SAT", "SATZ", unitCodeSet:
		return "set"
	case "030", "PA", "PAAR", "PAIR", "PR":
		return "pair"
	case "140", "KAN", "KANISTER", "CANISTER":
		return "can"
	default:
		return strings.TrimSpace(raw)
	}
}

// formatAccountingMoney formats monetary amounts with fixed 2-decimal accounting
// precision and thousands separators (e.g. "1,250.00", "-42.50").
func formatAccountingMoney(d domain.Decimal) string {
	const (
		moneyDecimals  = 2
		thousandsGroup = 3
	)
	s := d.String()
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	intPart, fracPart, hasDot := strings.Cut(s, ".")
	if intPart == "" {
		intPart = "0"
	}
	switch {
	case !hasDot:
		fracPart = "00"
	case len(fracPart) == 1:
		fracPart += "0"
	case len(fracPart) > moneyDecimals:
		fracPart = fracPart[:moneyDecimals]
	}

	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(intPart) % thousandsGroup
	if rem > 0 {
		b.WriteString(intPart[:rem])
		if len(intPart) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(intPart); i += thousandsGroup {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(intPart[i : i+thousandsGroup])
	}
	b.WriteByte('.')
	b.WriteString(fracPart)
	return b.String()
}

func formatAddressLine(a domain.Address) string {
	parts := make([]string, 0, 3)
	street := strings.TrimSpace(strings.TrimSpace(a.Street1) + " " + strings.TrimSpace(a.HouseNumber))
	if street != "" {
		parts = append(parts, street)
	}
	cityLine := strings.TrimSpace(strings.TrimSpace(a.Zip) + " " + strings.TrimSpace(a.City))
	if cityLine != "" {
		parts = append(parts, cityLine)
	}
	return strings.Join(parts, ", ")
}
