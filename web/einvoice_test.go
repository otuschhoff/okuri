package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/zugferd-go"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/reports"
	"github.com/otuschhoff/okuri/store"
	"github.com/otuschhoff/okuri/web"
)

func setupEInvoiceTestEnv(ctx context.Context, t *testing.T) (*testEnv, int, string) {
	t.Helper()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{
		Path:         filepath.Join(t.TempDir(), "okuri-einvoice.db"),
		MaxReadConns: 4,
		BusyTimeout:  2 * time.Second,
	})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if schemaErr := store.InitSQLiteSchema(ctx, h); schemaErr != nil {
		t.Fatalf("InitSQLiteSchema: %v", schemaErr)
	}

	vatRate := 19.0
	cfg := config.Config{
		Invoicing: config.InvoicingConfig{
			Profile:               string(zugferd.ConformanceLevelEN16931),
			DefaultCurrency:       "EUR",
			DefaultVATRatePercent: &vatRate,
			DefaultPaymentDays:    30,
			Seller: config.InvoiceSellerConfig{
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
		},
	}

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{SecureCookie: false})
	srv := web.NewServer(web.Dependencies{Config: cfg, DB: h, Sessions: sessions})
	env := &testEnv{srv: srv, sessions: sessions, dbHandle: h}
	opTok, opCSRF := env.mintUser(t, "operator", auth.RoleOperator)
	viewerTok, _ := env.mintUser(t, "viewer", auth.RoleViewer)

	createRR := env.doReq(ctx, t, http.MethodPost, "/api/consignments", opTok, opCSRF, domain.Consignment{
		Company:            "001",
		ConsignmentNumber:  2027042,
		ConsignmentDate:    time.Date(2027, time.January, 2, 0, 0, 0, 0, time.UTC),
		State:              domain.StateOpen,
		DestinationCountry: "DE",
		TradeCountry:       "DE",
		CustomerVATNumber:  "DE987654321",
	})
	if createRR.Code != http.StatusCreated {
		t.Fatalf("create consignment = %d: %s", createRR.Code, createRR.Body.String())
	}
	var created domain.Consignment
	if err := json.Unmarshal(createRR.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal consignment: %v", err)
	}
	if _, aErr := store.NewMasterDataStore(h).CreateAddress(ctx, nil, domain.Address{
		OwnerGUID: created.GUID, Type: "D", Company: "001",
		Name1: "Acme GmbH", Street1: "Hauptstr.", HouseNumber: "42", Zip: "10115", City: "Berlin",
	}, "test"); aErr != nil {
		t.Fatalf("CreateAddress: %v", aErr)
	}
	qty, _ := domain.ParseDecimal("4")
	itemNo, _ := domain.ParseDecimal("1")
	itemRR := env.doReq(ctx, t, http.MethodPost, "/api/consignments/"+strconv.Itoa(created.ID)+"/items", opTok, opCSRF, domain.DocumentItem{
		Company: "001", ItemNumber: itemNo, Part: "PART-42", Description1: "Precision Controller", Quantity: qty, QuantityUnit: "PCS",
	})
	if itemRR.Code != http.StatusCreated {
		t.Fatalf("create item = %d: %s", itemRR.Code, itemRR.Body.String())
	}
	return env, created.ID, viewerTok
}

func TestConsignmentZUGFeRDEInvoiceEndpoints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env, cid, viewerTok := setupEInvoiceTestEnv(ctx, t)
	base := "/api/consignments/" + strconv.Itoa(cid)

	// 1. Commercial Invoice PDF returns ZUGFeRD PDF/A-3 (EN 16931).
	pdfRR := env.doReq(ctx, t, http.MethodGet, base+"/pdf/commercial_invoice", viewerTok, "", nil)
	if pdfRR.Code != http.StatusOK ||
		pdfRR.Header().Get("X-EInvoice-Format") != "ZUGFeRD" ||
		pdfRR.Header().Get("X-EInvoice-Profile") != string(zugferd.ConformanceLevelEN16931) ||
		pdfRR.Header().Get("X-EInvoice-XML") != "factur-x.xml" ||
		!bytes.HasPrefix(pdfRR.Body.Bytes(), []byte("%PDF-")) ||
		!bytes.Contains(pdfRR.Body.Bytes(), []byte("factur-x.xml")) ||
		!bytes.Contains(pdfRR.Body.Bytes(), []byte(zugferd.FacturXNamespaceURI)) {
		t.Fatalf("ZUGFeRD PDF failed: status=%d headers=%v", pdfRR.Code, pdfRR.Header())
	}

	// 2. ?profile=XRECHNUNG embeds xrechnung.xml.
	xrPDFRR := env.doReq(ctx, t, http.MethodGet, base+"/pdf/commercial_invoice?profile=XRECHNUNG", viewerTok, "", nil)
	if xrPDFRR.Code != http.StatusOK ||
		xrPDFRR.Header().Get("X-EInvoice-Profile") != string(zugferd.ConformanceLevelXRechnung) ||
		xrPDFRR.Header().Get("X-EInvoice-XML") != "xrechnung.xml" ||
		!bytes.Contains(xrPDFRR.Body.Bytes(), []byte("xrechnung.xml")) {
		t.Fatalf("XRECHNUNG PDF failed: status=%d headers=%v", xrPDFRR.Code, xrPDFRR.Header())
	}

	// 3. Standalone einvoice.xml returns CII XML; invalid profile returns 400.
	xmlRR := env.doReq(ctx, t, http.MethodGet, base+"/einvoice.xml", viewerTok, "", nil)
	if xmlRR.Code != http.StatusOK ||
		!strings.HasPrefix(xmlRR.Header().Get("Content-Type"), "application/xml") ||
		!strings.Contains(xmlRR.Body.String(), "CrossIndustryInvoice") ||
		!strings.Contains(xmlRR.Body.String(), "Acme GmbH") ||
		!strings.Contains(xmlRR.Body.String(), "PART-42") {
		t.Fatalf("unexpected einvoice.xml response: status=%d ct=%q", xmlRR.Code, xmlRR.Header().Get("Content-Type"))
	}
	if badRR := env.doReq(ctx, t, http.MethodGet, base+"/einvoice.xml?profile=invalid", viewerTok, "", nil); badRR.Code != http.StatusBadRequest {
		t.Fatalf("invalid profile status = %d, want 400", badRR.Code)
	}

	// 4. Validation endpoint + settings metadata.
	valRR := env.doReq(ctx, t, http.MethodGet, base+"/einvoice/validate", viewerTok, "", nil)
	var report reports.ZUGFeRDValidationReport
	if valRR.Code != http.StatusOK || json.Unmarshal(valRR.Body.Bytes(), &report) != nil || !report.ValidCII || report.LineCount != 1 {
		t.Fatalf("unexpected einvoice/validate response: status=%d report=%+v", valRR.Code, report)
	}
	setRR := env.doReq(ctx, t, http.MethodGet, "/api/settings", viewerTok, "", nil)
	if setRR.Code != http.StatusOK || !strings.Contains(setRR.Body.String(), `"einvoice"`) || !strings.Contains(setRR.Body.String(), `"factur-x.xml"`) {
		t.Fatalf("GET /api/settings missing einvoice summary: (%d, %s)", setRR.Code, setRR.Body.String())
	}
}
