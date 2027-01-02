package reports_test

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/csspdf"

	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/reports"
)

func TestDeliveryNoteFormattingHelpers(t *testing.T) {
	t.Parallel()

	qtyCases := []struct {
		raw  string
		want string
	}{
		{"0", "0"},
		{"1", "1"},
		{"42.0000", "42"},
		{"1161.0000", "1,161"},
		{"2400.0000", "2,400"},
		{"1234567.5000", "1,234,567.5"},
		{"0.2500", "0.25"},
		{"-1500.7500", "-1,500.75"},
	}
	for _, tc := range qtyCases {
		if got := reports.FormatQuantityGrouped(mustDec(t, tc.raw)); got != tc.want {
			t.Errorf("FormatQuantityGrouped(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	countryCases := []struct {
		in   string
		want string
	}{
		{"DE", "Germany (DE)"},
		{"fr ", "France (FR)"},
		{"JP", "Japan (JP)"},
		{"SE", "Sweden (SE)"},
		{"gb", "United Kingdom (GB)"},
		{"US", "United States (US)"},
		{"ZZ", "ZZ"},
		{"", ""},
	}
	for _, tc := range countryCases {
		if got := reports.FormatCountryName(tc.in); got != tc.want {
			t.Errorf("FormatCountryName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := reports.FormatCountryNamePlain("de"); got != "Germany" {
		t.Errorf("FormatCountryNamePlain(de) = %q, want Germany", got)
	}
	if got := reports.FormatCountryNamePlain("ZZ"); got != "ZZ" {
		t.Errorf("FormatCountryNamePlain(ZZ) = %q, want ZZ", got)
	}

	// Uniform unit summary
	uniform := []domain.DocumentItem{
		{Quantity: mustDec(t, "2400"), QuantityUnit: "ST"},
		{Quantity: mustDec(t, "1161"), QuantityUnit: "PCS"},
	}
	if got := reports.SummarizeDeliveryQuantities(uniform); got != "3,561 pcs" {
		t.Errorf("SummarizeDeliveryQuantities(uniform) = %q, want %q", got, "3,561 pcs")
	}

	// Mixed units preserve first-seen order
	mixed := []domain.DocumentItem{
		{Quantity: mustDec(t, "10"), QuantityUnit: "PCS"},
		{Quantity: mustDec(t, "2.5"), QuantityUnit: "M"},
		{Quantity: mustDec(t, "5"), QuantityUnit: "ST"},
	}
	if got := reports.SummarizeDeliveryQuantities(mixed); got != "15 pcs, 2.5 m" {
		t.Errorf("SummarizeDeliveryQuantities(mixed) = %q, want %q", got, "15 pcs, 2.5 m")
	}

	if got := reports.SummarizeDeliveryQuantities(nil); got != "" {
		t.Errorf("SummarizeDeliveryQuantities(nil) = %q, want empty", got)
	}

	// Financial bank lines are stripped from non-financial Delivery Note footers
	// while statutory § 35a GmbHG lines are preserved verbatim.
	footerIn := []string{
		"Managing Directors: Jane Doe, John Roe; Seat: Example City;",
		"Commercial Register: HRB 10000, VAT ID No. DE123456789",
		"Example Bank, EUR, Bank code: 30020700, SWIFT: TESTDEFF, IBAN: DE89370400440532013000",
		"BIC: TESTDEFFXXX",
		"  ",
	}
	filtered := reports.FilterNonFinancialFooterLines(footerIn)
	if len(filtered) != 2 {
		t.Fatalf("FilterNonFinancialFooterLines = %v, want 2 statutory lines", filtered)
	}
	for _, line := range filtered {
		if strings.Contains(strings.ToUpper(line), "IBAN") || strings.Contains(strings.ToUpper(line), "SWIFT") {
			t.Errorf("financial line leaked into non-financial footer: %q", line)
		}
	}
}

func TestDeliveryNoteConformityNoSerialsAndWithSerialsAndMultiPage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixedNow := func() time.Time { return time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC) }
	renderer := reports.NewPDFRenderer(reports.PDFRendererOptions{Now: fixedNow})

	cons := domain.Consignment{
		ID:                 894,
		Company:            "318 ",
		ConsignmentNumber:  894,
		ConsignmentDate:    time.Date(2026, time.December, 28, 0, 0, 0, 0, time.UTC),
		State:              domain.StateOpen,
		DestinationCountry: "FR",
	}
	recipient := domain.Address{
		Name1:       "Example France SAS",
		Name2:       "Receiving Dock B",
		Street1:     "Allee de Test",
		HouseNumber: "12",
		Zip:         "86100",
		City:        "Chatellerault",
	}
	docMeta := &reports.ConsignmentDocumentMeta{
		DocumentType:    "LS",
		DocNumber:       "1246",
		DeliveryNoteNo:  "1246",
		CustomerOrderNr: "PO-4500036899/10",
		Incoterm:        "DAP",
		ForwarderName:   "DHL Express",
		SalesExecutive:  "Logistics Desk",
	}
	footerLines := []string{
		"Managing Directors: Jane Doe; Seat: Example City;",
		"Commercial Register: HRB 10000, VAT ID No. DE123456789",
		"Bank: Example Bank, IBAN: DE89370400440532013000, SWIFT: TESTDEFF",
	}

	// Duplicate Description1 == Part (e.g. "Webcam" / "Webcam") must be suppressed,
	// and legacy 40-char split Description1 + Description2 must be merged cleanly.
	noSerialPayload := reports.BuildDeliveryNotePayloadWithMeta(reports.DeliveryNoteInput{
		Consignment: cons,
		Document:    docMeta,
		Recipient:   recipient,
		Items: []domain.DocumentItem{
			{GUID: "it-1", ItemNumber: mustDec(t, "1"), Part: "SC1721BH5", Description1: "Validation Kit with H-MTD", Description2: "connector (No HDCP)", Quantity: mustDec(t, "2400"), QuantityUnit: "ST"},
			{GUID: "it-2", ItemNumber: mustDec(t, "2"), Part: "Webcam", Description1: "Webcam", Quantity: mustDec(t, "1"), QuantityUnit: "PCS"},
		},
		PackingSummary:   "11 Cartons",
		PackingDims:      "45 × 44 × 42 cm",
		GrossWeight:      "12.58 kg",
		NetWeight:        "10.20 kg",
		TrackingNumbers:  []string{"1366852745", "1366852745"}, // duplicate deduplicated
		LegalFooterLines: footerLines,
	})
	rowsSlice, _ := noSerialPayload["Items"].([]map[string]any)
	if len(rowsSlice) != 2 || rowsSlice[0]["Description"] != "Validation Kit with H-MTD connector (No HDCP)" || rowsSlice[1]["Description"] != "" {
		t.Fatalf("unexpected merged/deduplicated item descriptions: %+v", rowsSlice)
	}
	if noSerialPayload["HasSerialNumbers"] != false {
		t.Fatalf("HasSerialNumbers = %v, want false", noSerialPayload["HasSerialNumbers"])
	}
	if _, hasState := noSerialPayload["State"]; hasState {
		t.Fatalf("internal ERP State must not be present on customer-facing Delivery Note payload")
	}
	if noSerialPayload["DeliveryNoteNo"] != "1246" || noSerialPayload["OrderNumber"] != "PO-4500036899/10" {
		t.Fatalf("unexpected doc refs: dn=%v po=%v", noSerialPayload["DeliveryNoteNo"], noSerialPayload["OrderNumber"])
	}
	if noSerialPayload["TotalQuantity"] != "2,401 pcs" {
		t.Fatalf("TotalQuantity = %v, want 2,401 pcs", noSerialPayload["TotalQuantity"])
	}
	if noSerialPayload["DestinationCountry"] != "France (FR)" {
		t.Fatalf("DestinationCountry = %v, want France (FR)", noSerialPayload["DestinationCountry"])
	}
	if noSerialPayload["TrackingSummary"] != "1366852745" {
		t.Fatalf("TrackingSummary = %v, want deduplicated 1366852745", noSerialPayload["TrackingSummary"])
	}
	pdfNoSerial, err := renderer.RenderBytes(ctx, reports.DocDeliveryNote, noSerialPayload)
	if err != nil || !bytes.HasPrefix(pdfNoSerial, []byte("%PDF-")) {
		t.Fatalf("RenderBytes(no serials) failed: len=%d err=%v", len(pdfNoSerial), err)
	}

	// 2. With serial numbers: HasSerialNumbers=true and Serial Numbers column renders cleanly.
	withSerialPayload := reports.BuildDeliveryNotePayloadWithMeta(reports.DeliveryNoteInput{
		Consignment: cons,
		Document:    docMeta,
		Recipient:   recipient,
		Items:       []domain.DocumentItem{{GUID: "it-1", ItemNumber: mustDec(t, "1"), Part: "SC1721BH5", Description1: "Board", Quantity: mustDec(t, "2"), QuantityUnit: "PCS"}},
		SerialsByItem: map[string][]domain.DocumentItemSerialNumber{
			"it-1": {{SerialNumber: "SN-001"}, {SerialNumber: "SN-002"}},
		},
		LegalFooterLines: footerLines,
	})
	if withSerialPayload["HasSerialNumbers"] != true {
		t.Fatalf("HasSerialNumbers = %v, want true", withSerialPayload["HasSerialNumbers"])
	}
	pdfWithSerial, err := renderer.RenderBytes(ctx, reports.DocDeliveryNote, withSerialPayload)
	if err != nil || !bytes.HasPrefix(pdfWithSerial, []byte("%PDF-")) {
		t.Fatalf("RenderBytes(with serials) failed: len=%d err=%v", len(pdfWithSerial), err)
	}

	// 3. Multi-page Delivery Note (28 items) renders deterministically with running
	//    continuation header, pinned statutory footer, and Page X of Y counters.
	manyItems := make([]domain.DocumentItem, 0, 28)
	for i := 1; i <= 28; i++ {
		manyItems = append(manyItems, domain.DocumentItem{
			GUID:         fmt.Sprintf("it-%d", i),
			ItemNumber:   mustDec(t, strconv.Itoa(i)),
			Part:         fmt.Sprintf("PART-%03d", i),
			Description1: fmt.Sprintf("Evaluation Module #%d with ESD packaging", i),
			Quantity:     mustDec(t, "5"),
			QuantityUnit: "PCS",
		})
	}
	multiPayload := reports.BuildDeliveryNotePayloadWithMeta(reports.DeliveryNoteInput{
		Consignment:      cons,
		Document:         docMeta,
		Recipient:        recipient,
		Items:            manyItems,
		PackingSummary:   "3 Cartons",
		GrossWeight:      "8.40 kg",
		LegalFooterLines: footerLines,
	})
	pdfMulti1, err := renderer.RenderBytes(ctx, reports.DocDeliveryNote, multiPayload)
	if err != nil || !bytes.HasPrefix(pdfMulti1, []byte("%PDF-")) {
		t.Fatalf("RenderBytes(multi-page) failed: len=%d err=%v", len(pdfMulti1), err)
	}
	pdfMulti2, err := renderer.RenderBytes(ctx, reports.DocDeliveryNote, multiPayload)
	if err != nil || !bytes.Equal(pdfMulti1, pdfMulti2) {
		t.Fatalf("multi-page Delivery Note is not byte-deterministic (err=%v)", err)
	}
	// Multi-page PDF must contain at least 2 /Type /Page dictionary entries.
	if pageCount := bytes.Count(pdfMulti1, []byte("/Type /Page\n")) + bytes.Count(pdfMulti1, []byte("/Type /Page ")); pageCount < 2 {
		t.Errorf("expected multi-page PDF with >=2 pages, got marker count %d", pageCount)
	}
}

func TestDeliveryNoteIncotermNormalizationAndLogisticsFlags(t *testing.T) {
	t.Parallel()

	placeholderCases := []string{"", " ", "-", "--", "---", "?", "N/A", "na", "NONE", "null", "X", "XX", "XXX", " xxx "}
	for _, raw := range placeholderCases {
		if got := reports.NormalizeIncoterm(raw); got != "" {
			t.Errorf("NormalizeIncoterm(%q) = %q, want empty", raw, got)
		}
	}
	validCases := []struct {
		raw  string
		want string
	}{
		{"dap", "DAP"},
		{" DDP ", "DDP"},
		{"fca", "FCA"},
		{"EXW", "EXW"},
		{"ddu", "DDU"},
	}
	for _, tc := range validCases {
		if got := reports.NormalizeIncoterm(tc.raw); got != tc.want {
			t.Errorf("NormalizeIncoterm(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	baseCons := domain.Consignment{
		ID:                101,
		ConsignmentNumber: 101,
		ConsignmentDate:   time.Date(2027, time.January, 2, 0, 0, 0, 0, time.UTC),
	}

	// Only a placeholder Incoterm ("XXX") must yield HasLogistics == false.
	placeholderOnly := reports.BuildDeliveryNotePayloadWithMeta(reports.DeliveryNoteInput{
		Consignment: baseCons,
		Document:    &reports.ConsignmentDocumentMeta{Incoterm: "XXX"},
	})
	if placeholderOnly["Incoterm"] != "" || placeholderOnly["HasLogistics"] != false || placeholderOnly["HasShipping"] != false || placeholderOnly["HasPackaging"] != false {
		t.Fatalf("placeholder-only logistics flags = (%v, %v, %v, %v), want all empty/false",
			placeholderOnly["Incoterm"], placeholderOnly["HasLogistics"], placeholderOnly["HasShipping"], placeholderOnly["HasPackaging"])
	}

	// Shipping-only vs packaging-only split flags.
	shippingOnly := reports.BuildDeliveryNotePayloadWithMeta(reports.DeliveryNoteInput{
		Consignment: baseCons,
		Document:    &reports.ConsignmentDocumentMeta{ForwarderName: "DHL Express"},
	})
	if shippingOnly["HasLogistics"] != true || shippingOnly["HasShipping"] != true || shippingOnly["HasPackaging"] != false {
		t.Fatalf("shipping-only flags = (%v, %v, %v), want (true, true, false)",
			shippingOnly["HasLogistics"], shippingOnly["HasShipping"], shippingOnly["HasPackaging"])
	}

	packagingOnly := reports.BuildDeliveryNotePayloadWithMeta(reports.DeliveryNoteInput{
		Consignment:    baseCons,
		PackingSummary: "2 Cartons",
		GrossWeight:    "4.20 kg",
	})
	if packagingOnly["HasLogistics"] != true || packagingOnly["HasShipping"] != false || packagingOnly["HasPackaging"] != true {
		t.Fatalf("packaging-only flags = (%v, %v, %v), want (true, false, true)",
			packagingOnly["HasLogistics"], packagingOnly["HasShipping"], packagingOnly["HasPackaging"])
	}
}

func TestAllShippingPDFsSingleEmbeddedFontFamilyAndZeroHelveticaFallback(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixedNow := func() time.Time { return time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC) }
	renderer := reports.NewPDFRenderer(reports.PDFRendererOptions{Now: fixedNow})

	cons := domain.Consignment{
		ID:                 202,
		Company:            "318",
		ConsignmentNumber:  202,
		ConsignmentDate:    time.Date(2027, time.January, 2, 0, 0, 0, 0, time.UTC),
		State:              domain.StateOpen,
		DestinationCountry: "DE",
	}
	recipient := domain.Address{Name1: "Example Receiver GmbH", Street1: "Main St", HouseNumber: "1", Zip: "80331", City: "Munich"}
	items := []domain.DocumentItem{{
		GUID:         "it-1",
		ItemNumber:   mustDec(t, "1"),
		Part:         "PART-01",
		Description1: "Sample Component",
		Quantity:     mustDec(t, "5"),
		QuantityUnit: "PCS",
	}}
	packings := []domain.Packing{{
		GUID:        "pk-1",
		Level:       1,
		Numeration:  1,
		Description: "Carton",
		Count:       1,
		GrossWeight: mustDec(t, "1.50"),
	}}
	packingPayload, err := reports.BuildPackingListPayload(cons, packings, nil)
	if err != nil {
		t.Fatalf("BuildPackingListPayload failed: %v", err)
	}
	invPayload, err := reports.BuildCommercialInvoicePayload(cons, recipient, "EUR", []reports.InvoiceLine{{
		ItemNumber:   mustDec(t, "1"),
		Part:         "PART-01",
		Description:  "Sample Component",
		Quantity:     mustDec(t, "5"),
		QuantityUnit: "PCS",
		UnitPrice:    mustDec(t, "10.00"),
	}})
	if err != nil {
		t.Fatalf("BuildCommercialInvoicePayload failed: %v", err)
	}
	prefPayload := reports.BuildPrefCalcBOMPayload(domain.OriginRollup{
		PartID:     1,
		PartCode:   "PART-01",
		TotalValue: mustDec(t, "100.00"),
		Groups: []domain.OriginGroup{{
			CommodityCode: "85423190",
			LineCount:     2,
			TotalValue:    mustDec(t, "100.00"),
			SharePercent:  mustDec(t, "100.0"),
		}},
	})

	docs := []struct {
		name    string
		docType reports.DocumentType
		payload map[string]any
	}{
		{
			name:    "delivery_note_no_serials",
			docType: reports.DocDeliveryNote,
			payload: reports.BuildDeliveryNotePayloadWithMeta(reports.DeliveryNoteInput{
				Consignment:    cons,
				Document:       &reports.ConsignmentDocumentMeta{ForwarderName: "DHL", Incoterm: "DAP", DeliveryNoteNo: "202"},
				Recipient:      recipient,
				Items:          items,
				PackingSummary: "1 Carton",
				GrossWeight:    "1.50 kg",
			}),
		},
		{
			name:    "delivery_note_with_serials",
			docType: reports.DocDeliveryNote,
			payload: reports.BuildDeliveryNotePayloadWithMeta(reports.DeliveryNoteInput{
				Consignment:    cons,
				Document:       &reports.ConsignmentDocumentMeta{ForwarderName: "DHL", Incoterm: "DAP", DeliveryNoteNo: "202"},
				Recipient:      recipient,
				Items:          items,
				SerialsByItem:  map[string][]domain.DocumentItemSerialNumber{"it-1": {{SerialNumber: "SN-001"}}},
				PackingSummary: "1 Carton",
				GrossWeight:    "1.50 kg",
			}),
		},
		{name: "packing_list", docType: reports.DocPackingList, payload: packingPayload},
		{name: "commercial_invoice", docType: reports.DocCommercialInvoice, payload: invPayload},
		{name: "consignment_manifest", docType: reports.DocConsignmentManifest, payload: reports.BuildConsignmentManifestPayload("318", fixedNow(), []domain.Consignment{cons})},
		{name: "prefcalc_bom", docType: reports.DocPrefCalcBOM, payload: prefPayload},
	}

	for _, tc := range docs {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pdfBytes, err := renderer.RenderBytes(ctx, tc.docType, tc.payload)
			if err != nil {
				t.Fatalf("RenderBytes(%s) failed: %v", tc.docType, err)
			}
			if !bytes.Contains(pdfBytes, []byte("utf8gosans")) {
				t.Errorf("%s PDF missing embedded utf8gosans font", tc.docType)
			}
			if bytes.Contains(pdfBytes, []byte("/BaseFont /Helvetica")) {
				t.Errorf("%s PDF unexpectedly emitted unembedded core Type1 /BaseFont /Helvetica fallback", tc.docType)
			}
			if bytes.Contains(pdfBytes, []byte("utf8helvetica")) {
				t.Errorf("%s PDF unexpectedly embedded duplicate utf8helvetica font family", tc.docType)
			}
		})
	}
}

func TestShippingCSSVisualConsistencyConformity(t *testing.T) {
	t.Parallel()

	cssText, err := reports.EmbeddedCSS()
	if err != nil {
		t.Fatalf("EmbeddedCSS failed: %v", err)
	}
	diags, err := csspdf.AnalyzeCSSSupport(cssText)
	if err != nil {
		t.Fatalf("AnalyzeCSSSupport failed: %v", err)
	}
	if len(diags) != 0 {
		t.Fatalf("shipping.css has unsupported CSS diagnostics: %+v", diags)
	}

	lower := strings.ToLower(cssText)
	for _, forbidden := range []string{"#000000", "#111111", "#222222", "#333333", "#555555", "#777777"} {
		if strings.Contains(lower, forbidden) {
			t.Errorf("shipping.css contains off-palette harsh/legacy ink %q; keep cohesive slate tokens only", forbidden)
		}
	}
	if !strings.Contains(cssText, "font-family: GoSans, sans-serif;") {
		t.Error("shipping.css must declare GoSans, sans-serif")
	}
	if strings.Count(cssText, "font-family: GoSans, sans-serif;") < 2 {
		t.Error("shipping.css must declare GoSans on both body and @bottom-right page counter")
	}
}
