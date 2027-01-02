package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/otuschhoff/zugferd-go"

	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/reports"
	"github.com/otuschhoff/okuri/store"
)

func (s *Server) buildZUGFeRDInvoiceInput(
	ctx context.Context,
	c domain.Consignment,
	rawProfile string,
) (reports.ZUGFeRDInvoiceInput, zugferd.ConformanceLevel, error) {
	invCfg := s.deps.Config.Invoicing
	profileRaw := strings.TrimSpace(rawProfile)
	if profileRaw == "" {
		profileRaw = invCfg.EffectiveProfile()
	}
	profile, err := reports.ParseZUGFeRDProfile(profileRaw)
	if err != nil {
		return reports.ZUGFeRDInvoiceInput{}, "", fmt.Errorf("%w: %w", domain.ErrValidation, err)
	}

	docID := c.MainDocumentID
	if docID <= 0 {
		docID = c.ID
	}
	items, err := s.deps.Consignments.ListDocumentItems(ctx, docID)
	if err != nil {
		return reports.ZUGFeRDInvoiceInput{}, "", err //nolint:wrapcheck // store error handled by writeDomainError
	}

	var recipient domain.Address
	var sellerAddr domain.Address
	var docs []store.ConsignmentDocument
	if s.deps.MasterData != nil {
		recipient, _ = s.deps.MasterData.ResolveConsignmentRecipient(ctx, c)
		sellerAddr, _ = s.deps.MasterData.ResolveCompanyAddress(ctx, c.Company)
		docs, _ = s.deps.MasterData.ListConsignmentDocuments(ctx, c.ID, c.MainDocumentID)
	}

	docMeta := selectInvoiceDocumentMeta(docs)

	lines := make([]reports.InvoiceLine, 0, len(items))
	for _, it := range items {
		commodity := ""
		if s.deps.MasterData != nil && strings.TrimSpace(it.Part) != "" {
			if part, pErr := s.deps.MasterData.GetPartByCode(ctx, c.Company, it.Part); pErr == nil {
				commodity = strings.TrimSpace(part.CommodityCode)
			}
		}
		lines = append(lines, reports.InvoiceLine{
			ItemNumber:    it.ItemNumber,
			Part:          it.Part,
			Description:   it.Description1,
			CommodityCode: commodity,
			Quantity:      it.Quantity,
			QuantityUnit:  it.QuantityUnit,
			UnitCode:      reports.MapUNECERec20Unit(it.QuantityUnit),
		})
	}

	sellerCfg := invCfg.SellerForCompany(c.Company)
	seller := reports.SellerInfo{
		ID:                      sellerCfg.ID,
		Name:                    firstNonEmptyStr(sellerCfg.Name, sellerAddr.Name1, c.Company),
		Description:             sellerCfg.Description,
		LegalRegistrationID:     sellerCfg.LegalRegistrationID,
		LegalRegistrationScheme: sellerCfg.LegalRegistrationScheme,
		Street:                  firstNonEmptyStr(sellerCfg.Street, strings.TrimSpace(strings.TrimSpace(sellerAddr.Street1)+" "+strings.TrimSpace(sellerAddr.HouseNumber))),
		Postcode:                firstNonEmptyStr(sellerCfg.Postcode, sellerAddr.Zip),
		City:                    firstNonEmptyStr(sellerCfg.City, sellerAddr.City),
		CountryCode:             sellerCfg.CountryCode,
		SubDivision:             sellerCfg.SubDivision,
		VATID:                   sellerCfg.VATID,
		TaxNumber:               sellerCfg.TaxNumber,
		ElectronicAddress:       sellerCfg.ElectronicAddress,
		ElectronicAddressScheme: sellerCfg.ElectronicAddressScheme,
		ContactName:             sellerCfg.ContactName,
		ContactPhone:            sellerCfg.ContactPhone,
		ContactEmail:            sellerCfg.ContactEmail,
		IBAN:                    sellerCfg.IBAN,
		AccountName:             sellerCfg.AccountName,
		BIC:                     sellerCfg.BIC,
	}

	currency := invCfg.EffectiveCurrency()
	if docMeta != nil && strings.TrimSpace(docMeta.Currency) != "" {
		currency = strings.TrimSpace(docMeta.Currency)
	}

	in := reports.ZUGFeRDInvoiceInput{
		Consignment:      c,
		Document:         docMeta,
		Seller:           seller,
		Buyer:            recipient,
		BuyerCountry:     c.DestinationCountry,
		Lines:            lines,
		Profile:          profile,
		Currency:         currency,
		VATRatePercent:   invCfg.EffectiveVATRatePercent(),
		PaymentDays:      invCfg.EffectivePaymentDays(),
		PaymentTermsText: invCfg.PaymentTermsText,
	}
	return in, profile, nil
}

func selectInvoiceDocumentMeta(docs []store.ConsignmentDocument) *reports.ConsignmentDocumentMeta {
	if len(docs) == 0 {
		return nil
	}
	chosen := docs[0]
	for _, d := range docs {
		dt := strings.ToUpper(strings.TrimSpace(d.DocumentType))
		if dt == "RE" {
			chosen = d
			break
		}
		if dt == "RF" && !strings.EqualFold(strings.TrimSpace(chosen.DocumentType), "RE") {
			chosen = d
		}
	}
	return &reports.ConsignmentDocumentMeta{
		DocumentType:    chosen.DocumentType,
		DocNumber:       chosen.DocNumber,
		DocDate:         chosen.DocDate,
		OrderNumber:     chosen.OrderNumber,
		CustomerOrderNr: chosen.CustomerOrderNr,
		DeliveryNoteNo:  chosen.DeliveryNoteNo,
		InvoiceNumber:   chosen.InvoiceNumber,
		ReferenceNumber: chosen.ReferenceNumber,
		Incoterm:        chosen.Incoterm,
		Currency:        chosen.Currency,
		TotalSum:        chosen.TotalSum,
	}
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (s *Server) renderConsignmentDocumentPDF(
	ctx context.Context,
	c domain.Consignment,
	docType reports.DocumentType,
	rawProfile string,
) ([]byte, zugferd.ConformanceLevel, error) {
	if docType == reports.DocCommercialInvoice && s.deps.Config.Invoicing.IsZUGFeRDEnabled() {
		in, profile, err := s.buildZUGFeRDInvoiceInput(ctx, c, rawProfile)
		if err != nil {
			return nil, "", err
		}
		pdfBytes, _, _, err := s.deps.PDFRenderer.RenderCommercialInvoiceZUGFeRD(ctx, in)
		if err != nil {
			return nil, "", err //nolint:wrapcheck // reports error handled by writeDomainError
		}
		return pdfBytes, profile, nil
	}
	payload, err := s.buildConsignmentPDFPayload(ctx, c, docType)
	if err != nil {
		return nil, "", err
	}
	pdfBytes, err := s.deps.PDFRenderer.RenderBytes(ctx, docType, payload)
	if err != nil {
		return nil, "", err //nolint:wrapcheck // reports error handled by writeDomainError
	}
	return pdfBytes, "", nil
}

func (s *Server) handleConsignmentEInvoiceXML(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	c, err := s.deps.Consignments.GetConsignment(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	in, profile, err := s.buildZUGFeRDInvoiceInput(r.Context(), c, r.URL.Query().Get("profile"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	xmlBytes, inv, err := reports.BuildZUGFeRDXML(in)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	attachName := zugferd.DefaultAttachmentFileName(profile)
	prefix := ""
	if !c.ConsignmentDate.IsZero() {
		prefix = c.ConsignmentDate.Format(time.DateOnly) + " - "
	}
	downloadName := fmt.Sprintf("%sInvoice #%d - %s", prefix, c.ConsignmentNumber, attachName)
	safeName := strings.Map(func(ch rune) rune {
		if ch < 0x20 || ch == '"' || ch == '\\' || ch == '/' {
			return '_'
		}
		return ch
	}, downloadName)
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-EInvoice-Format", "ZUGFeRD")
	w.Header().Set("X-EInvoice-Profile", string(profile))
	w.Header().Set("X-EInvoice-ID", inv.ID)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeName))
	w.WriteHeader(http.StatusOK)
	//nolint:gosec // G705: XML attachment served with application/xml Content-Type and nosniff.
	_, _ = w.Write(xmlBytes)
}

func (s *Server) handleValidateConsignmentEInvoice(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	c, err := s.deps.Consignments.GetConsignment(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	in, _, err := s.buildZUGFeRDInvoiceInput(r.Context(), c, r.URL.Query().Get("profile"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	report, err := reports.ValidateZUGFeRDInvoice(in)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) einvoiceSummary() map[string]any {
	inv := s.deps.Config.Invoicing
	profile, err := reports.ParseZUGFeRDProfile(inv.EffectiveProfile())
	if err != nil {
		profile = reports.DefaultZUGFeRDProfile
	}
	return map[string]any{
		"enabled":              inv.IsZUGFeRDEnabled(),
		"profile":              string(profile),
		"guideline_id":         zugferd.GuidelineForConformanceLevel(profile),
		"attachment_filename":  zugferd.DefaultAttachmentFileName(profile),
		"default_currency":     inv.EffectiveCurrency(),
		"default_vat_rate":     inv.EffectiveVATRatePercent(),
		"default_payment_days": inv.EffectivePaymentDays(),
	}
}
