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
		s.enrichDocumentForwarderNames(ctx, docs, nil)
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
			Description2:  it.Description2,
			CommodityCode: commodity,
			Quantity:      it.Quantity,
			QuantityUnit:  it.QuantityUnit,
			UnitCode:      reports.MapUNECERec20Unit(it.QuantityUnit),
		})
	}

	pack := s.summarizeConsignmentPacking(ctx, c.GUID)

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
		Fax:                     sellerCfg.Fax,
		Website:                 sellerCfg.Website,
		LogoText:                sellerCfg.LogoText,
		LogoTagline:             sellerCfg.LogoTagline,
		Signatory:               sellerCfg.Signatory,
		TermsText:               sellerCfg.TermsText,
		LegalFooterLines:        sellerCfg.LegalFooterLines,
		IBAN:                    sellerCfg.IBAN,
		AccountName:             sellerCfg.AccountName,
		BIC:                     sellerCfg.BIC,
	}

	currency := invCfg.EffectiveCurrency()
	if docMeta != nil && strings.TrimSpace(docMeta.Currency) != "" {
		currency = strings.TrimSpace(docMeta.Currency)
	}

	signatory := strings.TrimSpace(sellerCfg.Signatory)
	if signatory == "" && docMeta != nil && strings.TrimSpace(docMeta.SalesExecutive) != "" {
		signatory = strings.TrimSpace(docMeta.SalesExecutive)
	}

	in := reports.ZUGFeRDInvoiceInput{
		Consignment:      c,
		Document:         docMeta,
		Seller:           seller,
		Buyer:            recipient,
		BuyerCountry:     c.DestinationCountry,
		PackingSummary:   pack.summary,
		PackingDims:      pack.dims,
		GrossWeight:      pack.grossWt,
		NetWeight:        pack.netWt,
		Signatory:        signatory,
		Lines:            lines,
		Profile:          profile,
		Currency:         currency,
		VATRatePercent:   invCfg.EffectiveVATRatePercent(),
		PaymentDays:      invCfg.EffectivePaymentDays(),
		PaymentTermsText: invCfg.PaymentTermsText,
	}
	return in, profile, nil
}

const mmPerCM = 10.0

func packingNodeLabel(n domain.Packing) string {
	if lbl := strings.TrimSpace(n.PackingCode); lbl != "" {
		return lbl
	}
	if lbl := strings.TrimSpace(n.Description); lbl != "" {
		return lbl
	}
	return "Parcel"
}

func packingNodeNetWeight(n domain.Packing) float64 {
	if cWt, ok := parseDecimalFloat(n.ContentWeight); ok && cWt > 0 {
		return cWt
	}
	g, gOk := parseDecimalFloat(n.GrossWeight)
	tWt, tOk := parseDecimalFloat(n.Tare)
	if gOk && tOk && g > 0 && tWt >= 0 && g > tWt {
		return g - tWt
	}
	return 0
}

func packingNodeDimsCM(n domain.Packing) string {
	l, lOk := parseDecimalFloat(n.Length)
	w, wOk := parseDecimalFloat(n.Width)
	h, hOk := parseDecimalFloat(n.Height)
	if !lOk || !wOk || !hOk || l <= 0 || w <= 0 || h <= 0 {
		return ""
	}
	return fmt.Sprintf("%.0f × %.0f × %.0f cm", l/mmPerCM, w/mmPerCM, h/mmPerCM)
}

type packingSummaryInfo struct {
	summary string
	dims    string
	grossWt string
	netWt   string
}

func (s *Server) summarizeConsignmentPacking(ctx context.Context, ownerGUID string) packingSummaryInfo {
	if s.deps.Packing == nil || strings.TrimSpace(ownerGUID) == "" {
		return packingSummaryInfo{}
	}
	nodes, err := s.deps.Packing.ListPackingByOwner(ctx, ownerGUID)
	if err != nil || len(nodes) == 0 {
		return packingSummaryInfo{}
	}
	var out packingSummaryInfo
	counts := make(map[string]int)
	var order []string
	var totalGross, totalNet float64
	for _, n := range nodes {
		if n.IsPart {
			continue
		}
		label := packingNodeLabel(n)
		if counts[label] == 0 {
			order = append(order, label)
		}
		counts[label]++
		if g, ok := parseDecimalFloat(n.GrossWeight); ok && g > 0 {
			totalGross += g
		}
		totalNet += packingNodeNetWeight(n)
		if out.dims == "" {
			out.dims = packingNodeDimsCM(n)
		}
	}
	if len(order) > 0 {
		parts := make([]string, 0, len(order))
		for _, k := range order {
			parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
		}
		out.summary = strings.Join(parts, ", ")
	}
	if totalGross > 0 {
		out.grossWt = fmt.Sprintf("%.2f kg", totalGross)
	}
	if totalNet > 0 {
		out.netWt = fmt.Sprintf("%.2f kg", totalNet)
	}
	return out
}

func parseDecimalFloat(d domain.Decimal) (float64, bool) {
	if d.IsZero() {
		return 0, false
	}
	var f float64
	if _, err := fmt.Sscanf(d.String(), "%f", &f); err != nil {
		return 0, false
	}
	return f, true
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
		ForwarderName:   firstNonEmptyStr(chosen.ForwarderName, chosen.Forwarder),
		SalesExecutive:  chosen.SalesExecutive,
		GrossWeight:     chosen.GrossWeight,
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
	if _, hasLegacy := s.findLegacyInvoiceFile(r.Context(), c); hasLegacy {
		writeJSONError(w, http.StatusConflict, "legacy commercial invoice already exists; parallel e-invoice XML generation is disabled to prevent duplicate invoicing")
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
