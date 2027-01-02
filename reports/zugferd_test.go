package reports_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/zugferd-go"

	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/reports"
)

func sampleZUGFeRDInput(t *testing.T, destCountry, buyerVAT string, profile zugferd.ConformanceLevel) reports.ZUGFeRDInvoiceInput {
	t.Helper()
	issueDate := time.Date(2027, time.January, 2, 0, 0, 0, 0, time.UTC)
	return reports.ZUGFeRDInvoiceInput{
		Consignment: domain.Consignment{
			ID:                 101,
			Company:            "001",
			ConsignmentNumber:  2027001,
			ConsignmentDate:    issueDate,
			State:              domain.StateReady,
			DestinationCountry: destCountry,
			TradeCountry:       destCountry,
			CustomerVATNumber:  buyerVAT,
		},
		Document: &reports.ConsignmentDocumentMeta{
			DocumentType:    "RE",
			InvoiceNumber:   "INV-2027-001",
			DocDate:         "2027-01-02",
			CustomerOrderNr: "PO-2027-99",
			Incoterm:        "DAP",
			Currency:        "EUR",
		},
		Seller: reports.SellerInfo{
			ID:                "SELLER-001",
			Name:              "Example Logistics GmbH",
			Street:            "Industriestr. 10",
			Postcode:          "63225",
			City:              "Example City",
			CountryCode:       "DE",
			VATID:             "DE123456789",
			ElectronicAddress: "billing@example.com",
			ContactName:       "Billing Desk",
			ContactPhone:      "+49 6103 12345",
			ContactEmail:      "billing@example.com",
			IBAN:              "DE89370400440532013000",
			AccountName:       "Example Logistics GmbH",
			BIC:               "COBADEFFXXX",
		},
		Buyer: domain.Address{
			Name1:       "Acme Industries GmbH",
			Street1:     "Hauptstr.",
			HouseNumber: "42",
			Zip:         "10115",
			City:        "Berlin",
		},
		BuyerCountry:   destCountry,
		BuyerEmail:     "ap@acme.example.com",
		Profile:        profile,
		Currency:       "EUR",
		VATRatePercent: 19.0,
		PaymentDays:    30,
		Lines: []reports.InvoiceLine{
			{
				ItemNumber:    mustDec(t, "1"),
				Part:          "IC-9000",
				Description:   "Automotive Sensor SoC",
				CommodityCode: "85423190",
				Quantity:      mustDec(t, "10"),
				QuantityUnit:  "PCS",
				UnitPrice:     mustDec(t, "25.50"),
			},
			{
				ItemNumber:    mustDec(t, "2"),
				Part:          "CBL-200",
				Description:   "Shielded Harness",
				CommodityCode: "85444290",
				Quantity:      mustDec(t, "5"),
				QuantityUnit:  "M",
				UnitPrice:     mustDec(t, "12.00"),
			},
		},
	}
}

func TestRenderCommercialInvoiceZUGFeRD_EndToEndPDFA3AndProfiles(t *testing.T) {
	t.Parallel()

	fixedNow := func() time.Time { return time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC) }
	renderer := reports.NewPDFRenderer(reports.PDFRendererOptions{Now: fixedNow})
	ctx := context.Background()

	profiles := []struct {
		level      zugferd.ConformanceLevel
		wantAttach string
		wantURN    string
	}{
		{zugferd.ConformanceLevelEN16931, "factur-x.xml", zugferd.GuidelineEN16931},
		{zugferd.ConformanceLevelBasic, "factur-x.xml", zugferd.GuidelineBasic},
		{zugferd.ConformanceLevelExtended, "factur-x.xml", zugferd.GuidelineExtended},
		{zugferd.ConformanceLevelXRechnung, "xrechnung.xml", zugferd.GuidelineXRechnung3p0},
		{zugferd.ConformanceLevelMinimum, "factur-x.xml", zugferd.GuidelineMinimum},
		{zugferd.ConformanceLevelBasicWL, "factur-x.xml", zugferd.GuidelineBasicWL},
	}

	for _, tc := range profiles {
		t.Run(string(tc.level), func(t *testing.T) {
			t.Parallel()
			assertZUGFeRDProfileRender(ctx, t, renderer, tc.level, tc.wantAttach, tc.wantURN)
		})
	}
}

func assertZUGFeRDProfileRender(
	ctx context.Context,
	t *testing.T,
	renderer *reports.PDFRenderer,
	level zugferd.ConformanceLevel,
	wantAttach string,
	wantURN string,
) {
	t.Helper()
	in := sampleZUGFeRDInput(t, "DE", "DE987654321", level)
	pdfBytes, xmlBytes, inv, err := renderer.RenderCommercialInvoiceZUGFeRD(ctx, in)
	if err != nil {
		t.Fatalf("RenderCommercialInvoiceZUGFeRD(%s): %v", level, err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("missing PDF header for %s", level)
	}
	if !bytes.Contains(pdfBytes, []byte(wantAttach)) {
		t.Errorf("packaged PDF/A-3 does not reference embedded attachment %q", wantAttach)
	}
	if !bytes.Contains(pdfBytes, []byte(zugferd.FacturXNamespaceURI)) {
		t.Errorf("packaged PDF/A-3 missing Factur-X XMP extension namespace")
	}
	xmlStr := string(xmlBytes)
	for _, needle := range []string{wantURN, "INV-2027-001", "315.00", "59.85", "374.85"} {
		if !strings.Contains(xmlStr, needle) {
			t.Errorf("embedded XML missing %q", needle)
		}
	}
	if inv.ID != "INV-2027-001" {
		t.Errorf("inv.ID = %q, want INV-2027-001", inv.ID)
	}
}

func TestZUGFeRDVATClassificationAndXRechnungValidation(t *testing.T) {
	t.Parallel()

	// 1. Domestic DE -> DE: Category S, 19%, passes full XRechnung 3.0.2 validation.
	inDE := sampleZUGFeRDInput(t, "DE", "DE987654321", zugferd.ConformanceLevelXRechnung)
	repDE, err := reports.ValidateZUGFeRDInvoice(inDE)
	if err != nil {
		t.Fatalf("ValidateZUGFeRDInvoice(DE): %v", err)
	}
	if !repDE.ValidCII || !repDE.ValidXRechnung {
		t.Fatalf("expected DE invoice to pass CII and XRechnung validation: %+v", repDE)
	}
	if repDE.VATCategory != "S" || repDE.VATRatePercent != 19.0 || repDE.GrossTotal != "374.85" {
		t.Fatalf("unexpected DE VAT/totals: %+v", repDE)
	}

	// 2. Intra-EU B2B DE -> FR with Buyer VAT ID: Category K (0%, VATEX-EU-IC).
	inFR := sampleZUGFeRDInput(t, "FR", "FR12345678901", zugferd.ConformanceLevelEN16931)
	xmlFR, _, err := reports.BuildZUGFeRDXML(inFR)
	if err != nil {
		t.Fatalf("BuildZUGFeRDXML(FR): %v", err)
	}
	if !strings.Contains(string(xmlFR), "<ram:CategoryCode>K</ram:CategoryCode>") ||
		!strings.Contains(string(xmlFR), "VATEX-EU-IC") {
		t.Fatalf("expected Category K / VATEX-EU-IC for Intra-EU B2B, got:\n%s", string(xmlFR))
	}

	// 3. Non-EU export DE -> JP: Category G (0%, VATEX-EU-G).
	inJP := sampleZUGFeRDInput(t, "JP", "", zugferd.ConformanceLevelEN16931)
	xmlJP, _, err := reports.BuildZUGFeRDXML(inJP)
	if err != nil {
		t.Fatalf("BuildZUGFeRDXML(JP): %v", err)
	}
	if !strings.Contains(string(xmlJP), "<ram:CategoryCode>G</ram:CategoryCode>") ||
		!strings.Contains(string(xmlJP), "VATEX-EU-G") {
		t.Fatalf("expected Category G / VATEX-EU-G for non-EU export, got:\n%s", string(xmlJP))
	}
}

func TestZUGFeRDHeaderTotalReconciliationAndUnitMapping(t *testing.T) {
	t.Parallel()

	// Legacy dDocumentItem lines with 0.00 UnitPrice + dDocument.TotalSum = 450.00
	in := sampleZUGFeRDInput(t, "DE", "DE987654321", zugferd.ConformanceLevelEN16931)
	in.Document.TotalSum = "450.00"
	in.Lines = []reports.InvoiceLine{
		{ItemNumber: mustDec(t, "1"), Part: "P-1", Description: "Module A", Quantity: mustDec(t, "3"), QuantityUnit: "STK"},
		{ItemNumber: mustDec(t, "2"), Part: "P-2", Description: "Module B", Quantity: mustDec(t, "2"), QuantityUnit: "KG"},
	}
	rep, err := reports.ValidateZUGFeRDInvoice(in)
	if err != nil {
		t.Fatalf("ValidateZUGFeRDInvoice(reconciled): %v", err)
	}
	if !rep.ValidCII || rep.NetTotal != "450.00" || rep.TaxTotal != "85.50" || rep.GrossTotal != "535.50" {
		t.Fatalf("unexpected reconciled totals: %+v", rep)
	}

	unitCases := map[string]string{
		"PCS": "C62",
		"STK": "C62",
		"KG":  "KGM",
		"G":   "GRM",
		"M":   "MTR",
		"L":   "LTR",
		"PAL": "PF",
		"KRT": "CT",
		"SET": "SET",
		"":    "C62",
	}
	for raw, want := range unitCases {
		if got := reports.MapUNECERec20Unit(raw); got != want {
			t.Errorf("MapUNECERec20Unit(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestRenderCommercialInvoiceZUGFeRD_FullLegacyLetterheadAndLogistics(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	renderer := reports.NewPDFRenderer(reports.PDFRendererOptions{
		Now: func() time.Time { return time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC) },
	})
	qty, _ := domain.ParseDecimal("2")
	price, _ := domain.ParseDecimal("356.00")
	pos1, _ := domain.ParseDecimal("1")

	in := reports.ZUGFeRDInvoiceInput{
		Consignment: domain.Consignment{
			ID:                 894,
			Company:            "318",
			ConsignmentNumber:  894,
			ConsignmentDate:    time.Date(2026, time.December, 28, 0, 0, 0, 0, time.UTC),
			DestinationCountry: "FR",
			CustomerVATNumber:  "FR12345678901",
		},
		Document: &reports.ConsignmentDocumentMeta{
			DocumentType:    "RE",
			InvoiceNumber:   "1246",
			DeliveryNoteNo:  "DN-894",
			CustomerOrderNr: "PO-2026-894",
			Incoterm:        "FCA",
			ForwarderName:   "DHL Express",
			Currency:        "EUR",
			TotalSum:        "712.00",
		},
		Seller: reports.SellerInfo{
			ID:           "318",
			Name:         "Example Europe GmbH",
			Street:       "Main Street 10",
			Postcode:     "82061",
			City:         "Example City",
			CountryCode:  "DE",
			VATID:        "DE123456789",
			ContactPhone: "+49-89-000-000",
			Fax:          "+49-89-000-001",
			Website:      "example.com",
			LogoText:     "example",
			LogoTagline:  "precision engineering",
			LogoDataURI:  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==",
			Signatory:    "Logistics Desk",
			TermsText:    "General terms and conditions apply exclusively.",
			LegalFooterLines: []string{
				"Managing Directors: Jane Doe, John Roe; Seat: Example City;",
				"Commercial Register: HRB 10000, VAT ID No. DE123456789",
			},
			IBAN: "DE89370400440532013000",
			BIC:  "COBADEFFXXX",
		},
		Buyer: domain.Address{
			Name1:   "Example Buyer SAS",
			Street1: "Rue de Test 5",
			Zip:     "75001",
			City:    "Paris",
		},
		BuyerCountry:     "FR",
		ShippingDelivery: "Express",
		PackingSummary:   "1 Karton",
		PackingDims:      "41 × 38 × 26 cm",
		GrossWeight:      "3.30 kg",
		NetWeight:        "1.05 kg",
		Lines: []reports.InvoiceLine{{
			ItemNumber:      pos1,
			Part:            "PART-01",
			Description:     "Evaluation Board",
			Description2:    "Revision C",
			CommodityCode:   "85437090",
			CountryOfOrigin: "Germany",
			Quantity:        qty,
			QuantityUnit:    "PCS",
			UnitPrice:       price,
		}},
		Profile:        zugferd.ConformanceLevelEN16931,
		Currency:       "EUR",
		VATRatePercent: 19.0,
		PaymentDays:    30,
	}

	pdfBytes, xmlBytes, _, err := renderer.RenderCommercialInvoiceZUGFeRD(ctx, in)
	if err != nil {
		t.Fatalf("RenderCommercialInvoiceZUGFeRD(full letterhead): %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) || !bytes.Contains(xmlBytes, []byte("CrossIndustryInvoice")) {
		t.Fatalf("invalid rendered output: pdf=%d xml=%d", len(pdfBytes), len(xmlBytes))
	}
}
