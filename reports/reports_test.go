package reports_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/csspdf"
	tblxexport "github.com/otuschhoff/tblx/export"

	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/reports"
)

func mustDec(t *testing.T, s string) domain.Decimal {
	t.Helper()
	d, err := domain.ParseDecimal(s)
	if err != nil {
		t.Fatalf("ParseDecimal(%q): %v", s, err)
	}
	return d
}

func TestEmbeddedCSSConformity(t *testing.T) {
	t.Parallel()

	cssText, err := reports.EmbeddedCSS()
	if err != nil {
		t.Fatalf("EmbeddedCSS: %v", err)
	}
	diags, err := csspdf.AnalyzeCSSSupport(cssText)
	if err != nil {
		t.Fatalf("AnalyzeCSSSupport: %v", err)
	}
	if len(diags) != 0 {
		t.Fatalf("unsupported CSS properties in shipping.css: %+v", diags)
	}
}

func TestPDFRendererAllFiveDocumentsDeterministicAndEscaped(t *testing.T) {
	t.Parallel()

	fixedNow := func() time.Time { return time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC) }
	renderer := reports.NewPDFRenderer(reports.PDFRendererOptions{Now: fixedNow})
	ctx := context.Background()

	cons := domain.Consignment{
		ID:                 42,
		Company:            "001",
		ConsignmentNumber:  2026001,
		ConsignmentDate:    fixedNow(),
		State:              domain.StateReady,
		DestinationCountry: "DE",
		CustomerVATNumber:  "DE123456789",
		TradeCountry:       "DE",
		DocumentCount:      2,
	}
	// Include HTML/script characters to verify safe escaping.
	addr := domain.Address{
		Name1:       "Acme <script>alert(1)</script> GmbH",
		Street1:     "Main St",
		HouseNumber: "42",
		Zip:         "63225",
		City:        "Example City",
	}

	dnPayload := reports.BuildDeliveryNotePayload(
		cons,
		addr,
		[]domain.DocumentItem{{GUID: "item-1", ItemNumber: mustDec(t, "1"), Part: "P-100", Description1: "Sensor & Module", Quantity: mustDec(t, "5"), QuantityUnit: "PCS"}},
		map[string][]domain.DocumentItemSerialNumber{"item-1": {{SerialNumber: "SN-01"}}},
	)
	plPayload, err := reports.BuildPackingListPayload(
		cons,
		[]domain.Packing{{GUID: "pk-1", Level: 0, Numeration: 1, PackingCode: "BOX", Count: 1, GrossWeight: mustDec(t, "4.5")}},
		map[string][]domain.PackingData{"pk-1": {{TrackingNumber: "DHL-999"}}},
	)
	if err != nil {
		t.Fatalf("BuildPackingListPayload: %v", err)
	}
	invPayload, err := reports.BuildCommercialInvoicePayload(
		cons,
		addr,
		"EUR",
		[]reports.InvoiceLine{{ItemNumber: mustDec(t, "1"), Part: "P-100", Description: "Sensor", CommodityCode: "85423190", Quantity: mustDec(t, "5"), UnitPrice: mustDec(t, "12.50")}},
	)
	if err != nil {
		t.Fatalf("BuildCommercialInvoicePayload: %v", err)
	}
	manPayload := reports.BuildConsignmentManifestPayload("001", fixedNow(), []domain.Consignment{cons})
	bomPayload := reports.BuildPrefCalcBOMPayload(domain.OriginRollup{
		PartID:     7,
		PartCode:   "ASM-7",
		TotalValue: mustDec(t, "100"),
		Groups:     []domain.OriginGroup{{CommodityCode: "85423190", LineCount: 2, TotalValue: mustDec(t, "100"), SharePercent: mustDec(t, "100")}},
	})

	docs := []struct {
		docType reports.DocumentType
		payload map[string]any
	}{
		{reports.DocDeliveryNote, dnPayload},
		{reports.DocPackingList, plPayload},
		{reports.DocCommercialInvoice, invPayload},
		{reports.DocConsignmentManifest, manPayload},
		{reports.DocPrefCalcBOM, bomPayload},
	}

	for _, tc := range docs {
		t.Run(string(tc.docType), func(t *testing.T) {
			t.Parallel()
			pdf1, rErr := renderer.RenderBytes(ctx, tc.docType, tc.payload)
			if rErr != nil {
				t.Fatalf("RenderBytes(%s): %v", tc.docType, rErr)
			}
			if !bytes.HasPrefix(pdf1, []byte("%PDF-")) {
				t.Fatalf("%s output missing %%PDF- header", tc.docType)
			}
			pdf2, rErr2 := renderer.RenderBytes(ctx, tc.docType, tc.payload)
			if rErr2 != nil || !bytes.Equal(pdf1, pdf2) {
				t.Fatalf("%s output not byte-reproducible (err=%v)", tc.docType, rErr2)
			}
		})
	}

	if _, unkErr := renderer.RenderBytes(ctx, reports.DocumentType("bogus"), nil); !errors.Is(unkErr, reports.ErrUnknownDocument) {
		t.Fatalf("unknown doc err = %v, want ErrUnknownDocument", unkErr)
	}
}

func TestStreamingXLSXAndCSVExports(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	day := time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC)
	const totalRows = 250
	list := make([]domain.Consignment, 0, totalRows)
	for i := range totalRows {
		list = append(list, domain.Consignment{
			ID:                 i + 1,
			Company:            "001",
			ConsignmentNumber:  1000 + i,
			ConsignmentDate:    day,
			State:              domain.StateOpen,
			DestinationCountry: "DE",
			DocumentCount:      1,
		})
	}

	var xlsxBuf bytes.Buffer
	if err := reports.ExportConsignmentsXLSX(ctx, list, &xlsxBuf); err != nil {
		t.Fatalf("ExportConsignmentsXLSX: %v", err)
	}
	wb, err := tblxexport.ReadXLSXBytes(xlsxBuf.Bytes())
	if err != nil {
		t.Fatalf("ReadXLSXBytes: %v", err)
	}
	if len(wb.Sheets) != 1 || wb.Sheets[0].Name != "Consignments" || len(wb.Sheets[0].Rows) != totalRows+1 {
		t.Fatalf("Consignments sheets = %d, want 1 sheet with %d rows", len(wb.Sheets), totalRows+1)
	}

	var bomBuf bytes.Buffer
	rollup := domain.OriginRollup{
		PartID: 1, PartCode: "P1", TotalValue: mustDec(t, "50"),
		Groups: []domain.OriginGroup{{CommodityCode: "85423190", LineCount: 1, TotalValue: mustDec(t, "50"), SharePercent: mustDec(t, "100")}},
	}
	lines := []domain.BOMLine{{ID: 1, Supplier: "Sup", CommodityCode: "85423190", DemandQty: mustDec(t, "5"), UnitPrice: mustDec(t, "10"), QuantityUnit: "PCS"}}
	if expErr := reports.ExportBOMRollupXLSX(ctx, rollup, lines, &bomBuf); expErr != nil {
		t.Fatalf("ExportBOMRollupXLSX: %v", expErr)
	}
	bomWB, err := tblxexport.ReadXLSXBytes(bomBuf.Bytes())
	if err != nil || len(bomWB.Sheets) != 2 {
		t.Fatalf("BOM sheets = (%d, %v), want 2", len(bomWB.Sheets), err)
	}

	list[0].CustomerVATNumber = "=CMD|' /C calc'!A0"
	var csvBuf bytes.Buffer
	if err := reports.ExportConsignmentsCSV(ctx, list[:2], &csvBuf); err != nil {
		t.Fatalf("ExportConsignmentsCSV: %v", err)
	}
	if !strings.Contains(csvBuf.String(), "ID,Company,Number") || !strings.Contains(csvBuf.String(), "1001") {
		t.Fatalf("unexpected CSV:\n%s", csvBuf.String())
	}
	if strings.Contains(csvBuf.String(), ",=CMD|") {
		t.Fatalf("CSV formula injection was not neutralized:\n%s", csvBuf.String())
	}
}

func TestIPPClientPrintPDF(t *testing.T) {
	t.Parallel()

	var returnStatus uint16
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/ipp" {
			http.Error(w, "bad content type", http.StatusUnsupportedMediaType)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) < 12 || !bytes.Contains(body, []byte("%PDF-1.7")) {
			http.Error(w, "bad ipp body", http.StatusBadRequest)
			return
		}
		var resp [9]byte
		resp[0] = 1
		resp[1] = 1
		binary.BigEndian.PutUint16(resp[2:4], returnStatus)
		copy(resp[4:8], body[4:8]) // echo request-id
		resp[8] = 0x03             // end-of-attributes
		w.Header().Set("Content-Type", "application/ipp")
		_, _ = w.Write(resp[:])
	}))
	defer srv.Close()

	client := reports.NewIPPClient(srv.Client())
	ctx := context.Background()

	returnStatus = 0x0000 // successful-ok
	code, err := client.PrintPDF(ctx, srv.URL+"/printers/label1", "job-1", "alice", []byte("%PDF-1.7 label"))
	if err != nil || code != 0x0000 {
		t.Fatalf("PrintPDF ok = (0x%04x, %v)", code, err)
	}

	returnStatus = 0x0406 // client-error-not-found
	if _, err := client.PrintPDF(ctx, srv.URL+"/printers/missing", "job-2", "alice", []byte("%PDF-1.7 label")); !errors.Is(err, reports.ErrIPPFailed) {
		t.Fatalf("PrintPDF error status err = %v, want ErrIPPFailed", err)
	}

	// RFC 8011 scheme and attribute-length guards must reject invalid inputs before network I/O.
	if _, err := client.PrintPDF(ctx, "file:///etc/passwd", "job-3", "alice", []byte("%PDF-1.7")); !errors.Is(err, reports.ErrIPPFailed) {
		t.Fatalf("expected ErrIPPFailed for file:// scheme, got %v", err)
	}
	if _, err := client.PrintPDF(ctx, srv.URL+"/printers/label1", strings.Repeat("a", 300), "alice", []byte("%PDF-1.7")); !errors.Is(err, reports.ErrIPPFailed) {
		t.Fatalf("expected ErrIPPFailed for oversized jobName, got %v", err)
	}

	// Mismatched IPP response request-id must fail closed.
	mismatchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		resp := [9]byte{1, 1, 0, 0, 0xDE, 0xAD, 0xBE, 0xEF, 0x03}
		w.Header().Set("Content-Type", "application/ipp")
		_, _ = w.Write(resp[:])
	}))
	defer mismatchSrv.Close()
	if _, err := reports.NewIPPClient(mismatchSrv.Client()).PrintPDF(ctx, mismatchSrv.URL+"/printers/p1", "job-4", "alice", []byte("%PDF-1.7")); !errors.Is(err, reports.ErrIPPFailed) {
		t.Fatalf("expected ErrIPPFailed for mismatched request-id, got %v", err)
	}
}

func TestBuildPackingListPayloadCountsContainersOnly(t *testing.T) {
	t.Parallel()

	cons := domain.Consignment{
		ID:                 3031,
		Company:            "318",
		ConsignmentNumber:  893,
		ConsignmentDate:    time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC),
		DestinationCountry: "US",
	}
	nodes := []domain.Packing{
		{
			GUID:           "box-1",
			Level:          0,
			Numeration:     1,
			IsPart:         false,
			PackingCode:    "Karton",
			Description:    "Karton 1",
			Count:          1,
			GrossWeight:    mustDec(t, "0.200"),
			TrackingNumber: "386788142629",
		},
		{
			GUID:         "part-1",
			ParentGUID:   "box-1",
			Level:        1,
			Numeration:   1,
			IsPart:       true,
			Part:         "SW-DSX-SUITE",
			Description:  "Developer Studio Next",
			Quantity:     mustDec(t, "1"),
			QuantityUnit: "ST",
		},
	}

	payload, err := reports.BuildPackingListPayload(cons, nodes, nil)
	if err != nil {
		t.Fatalf("BuildPackingListPayload: %v", err)
	}
	if got, ok := payload["PackageCount"].(int); !ok || got != 1 {
		t.Fatalf("PackageCount = %v, want 1 (containers only, excluding packed part rows)", payload["PackageCount"])
	}
	rows, ok := payload["Packages"].([]map[string]any)
	if !ok || len(rows) != 2 {
		t.Fatalf("Packages = %#v, want 2 rows", payload["Packages"])
	}
	if rows[0]["Tracking"] != "386788142629" {
		t.Errorf("container row Tracking = %v, want '386788142629'", rows[0]["Tracking"])
	}
	if rows[1]["PackingCode"] != "SW-DSX-SUITE" {
		t.Errorf("part row PackingCode = %v, want 'SW-DSX-SUITE' fallback from Part", rows[1]["PackingCode"])
	}
}
