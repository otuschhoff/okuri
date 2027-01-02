package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/zugferd-go"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/reports"
	"github.com/otuschhoff/okuri/store"
	v2 "github.com/otuschhoff/okuri/v2"
)

func (s *Server) registerConsignmentRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/consignments", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListConsignments)))
	mux.Handle("POST /api/consignments", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleCreateConsignment)))
	mux.Handle("GET /api/consignments/facets", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleConsignmentFacets)))
	mux.Handle("GET /api/consignments/export.xlsx", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleExportConsignmentsXLSX)))
	mux.Handle("GET /api/consignments/export.csv", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleExportConsignmentsCSV)))
	mux.Handle("GET /api/consignments/{id}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetConsignment)))
	mux.Handle("GET /api/consignments/{id}/documents", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListConsignmentDocuments)))
	mux.Handle("POST /api/consignments/{id}/transition", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleTransitionConsignment)))
	mux.Handle("GET /api/consignments/{id}/items", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListDocumentItems)))
	mux.Handle("POST /api/consignments/{id}/items", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleCreateDocumentItem)))
	mux.Handle("GET /api/consignments/{id}/pdf/{docType}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleConsignmentPDF)))
	mux.Handle("POST /api/consignments/{id}/pdf/{docType}/regenerate", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleRegenerateConsignmentPDF)))
	mux.Handle("GET /api/consignments/{id}/einvoice.xml", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleConsignmentEInvoiceXML)))
	mux.Handle("GET /api/consignments/{id}/einvoice/validate", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleValidateConsignmentEInvoice)))
	mux.Handle("GET /api/items/{guid}/serials", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListSerials)))
	mux.Handle("POST /api/items/{guid}/serials/bulk", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleBulkAddSerials)))
	mux.Handle("GET /api/packing/{ownerGUID}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListPacking)))
	mux.Handle("POST /api/packing", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleAddPacking)))
	mux.Handle("GET /api/packing/{packingGUID}/data", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListPackingData)))
	mux.Handle("POST /api/packing/{packingGUID}/data", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleCreatePackingData)))
	mux.Handle("PUT /api/packing/data/{guid}", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleUpdatePackingData)))
}

func parseConsignmentFilter(r *http.Request) store.ConsignmentFilter {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	num, _ := strconv.Atoi(q.Get("number"))

	sortBy := strings.TrimSpace(q.Get("sort_by"))
	sortDir := strings.TrimSpace(q.Get("sort_dir"))
	if sortBy == "" {
		sortBy = "date"
		sortDir = "desc"
	}
	f := store.ConsignmentFilter{
		Company:            q.Get("company"),
		Search:             q.Get("q"),
		State:              domain.ConsignmentState(strings.TrimSpace(q.Get("state"))),
		DestinationCountry: q.Get("country"),
		ConsignmentNumber:  num,
		Page: store.PageRequest{
			Limit:   limit,
			Offset:  offset,
			SortBy:  sortBy,
			SortDir: sortDir,
		},
	}
	if from, err := time.Parse("2006-01-02", strings.TrimSpace(q.Get("date_from"))); err == nil {
		f.DateFrom = &from
	}
	if to, err := time.Parse("2006-01-02", strings.TrimSpace(q.Get("date_to"))); err == nil {
		f.DateTo = &to
	}
	return f
}

func (s *Server) handleConsignmentFacets(w http.ResponseWriter, r *http.Request) {
	excl := s.excludedCompanies(r)
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		companyNames, _ := s.deps.MasterData.ListCompanyNames(r.Context())
		facets, err := s.deps.V2Store.GetConsignmentFacets(r.Context(), companyNames, excl...)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, facets)
		return
	}
	facets, err := s.deps.MasterData.GetConsignmentFacets(r.Context(), excl...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, facets)
}

func (s *Server) handleListConsignments(w http.ResponseWriter, r *http.Request) {
	f := parseConsignmentFilter(r)
	f.ExcludeCompanies = s.excludedCompanies(r)
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		items, total, matched, err := s.deps.V2Store.ListConsignmentsByFilter(r.Context(), f)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
		w.Header().Set("X-Filtered-Count", strconv.FormatInt(matched, 10))
		writeJSON(w, http.StatusOK, items)
		return
	}
	items, err := s.deps.Consignments.ListConsignments(r.Context(), f)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if total, matched, cErr := s.deps.Consignments.CountConsignments(r.Context(), f); cErr == nil {
		w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
		w.Header().Set("X-Filtered-Count", strconv.FormatInt(matched, 10))
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateConsignment(w http.ResponseWriter, r *http.Request) {
	var c domain.Consignment
	if err := s.decodeJSON(w, r, &c); err != nil {
		writeDomainError(w, err)
		return
	}
	created, err := s.deps.Dispatch.CreateConsignment(r.Context(), c, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetConsignment(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	c, err := s.deps.Consignments.GetConsignment(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		slice := []domain.Consignment{c}
		s.deps.V2Store.EnrichConsignments(r.Context(), slice)
		c = slice[0]
	}
	logs, err := s.deps.Consignments.ListConsignmentLogs(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		entityConsignment: c,
		"logs":            logs,
	})
}

func (s *Server) handleListConsignmentDocuments(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	c, err := s.deps.Consignments.GetConsignment(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	docs, err := s.deps.MasterData.ListConsignmentDocuments(r.Context(), c.ID, c.MainDocumentID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	s.enrichDocumentForwarderNames(r.Context(), docs, s.excludedCompanies(r))
	files, _ := s.deps.MasterData.ListFilesByOwner(r.Context(), c.GUID)
	docID := c.MainDocumentID
	if docID <= 0 {
		docID = c.ID
	}
	items, err := s.deps.Consignments.ListDocumentItems(r.Context(), docID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	packing, err := s.deps.Packing.ListPackingByOwner(r.Context(), c.GUID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	var customer *store.CustomerSummary
	var carrierInfo *v2.ConsignmentCarrierInfo
	var generatedPDFs map[string]v2.VoucherBlob
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		if cs, ok := s.deps.V2Store.GetCustomerForConsignment(r.Context(), c.ID); ok {
			customer = &cs
		}
		ci := s.deps.V2Store.GetConsignmentCarrierInfo(r.Context(), int64(c.ID))
		if ci.Carrier != "" || len(ci.TrackingIDs) > 0 || ci.CarrierOrder != "" {
			carrierInfo = &ci
		}
		if gen, gErr := s.deps.V2Store.ListGeneratedConsignmentPDFs(r.Context(), int64(c.ID)); gErr == nil {
			generatedPDFs = gen
		}
	}
	carrierInfo = s.enrichCarrierShippingMetrics(r.Context(), c.ID, carrierInfo)
	if customer == nil {
		if rec, rErr := s.deps.MasterData.ResolveConsignmentRecipient(r.Context(), c); rErr == nil && strings.TrimSpace(rec.Name1) != "" {
			customer = &store.CustomerSummary{
				Name:    strings.TrimSpace(rec.Name1),
				Street:  strings.TrimSpace(strings.TrimSpace(rec.Street1) + " " + strings.TrimSpace(rec.HouseNumber)),
				Zip:     strings.TrimSpace(rec.Zip),
				City:    strings.TrimSpace(rec.City),
				Country: c.DestinationCountry,
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		entityConsignment:     c,
		jsonKeyCustomer:       customer,
		"carrier_info":        carrierInfo,
		"generated_pdfs":      generatedPDFs,
		"documents":           docs,
		"files":               files,
		"items":               items,
		"packing":             packing,
		"handling_unit_count": store.CountHandlingUnits(packing),
	})
}

func (s *Server) enrichDocumentForwarderNames(ctx context.Context, docs []store.ConsignmentDocument, excl []string) {
	if len(docs) == 0 {
		return
	}
	fwdNames := s.deps.MasterData.LookupForwarderNames(ctx, excl...)
	for i := range docs {
		if code := strings.TrimSpace(docs[i].Forwarder); code != "" {
			if name, ok := fwdNames[code]; ok {
				docs[i].ForwarderName = name
			}
		}
	}
}

func (s *Server) enrichCarrierShippingMetrics(
	ctx context.Context,
	consignmentID int,
	carrierInfo *v2.ConsignmentCarrierInfo,
) *v2.ConsignmentCarrierInfo {
	metrics, err := s.deps.MasterData.GetConsignmentShippingMetrics(ctx, consignmentID)
	if err != nil {
		return carrierInfo
	}
	if metrics.GrossWeightKG <= 0 && metrics.Service == "" && metrics.FreightCost == "" {
		return carrierInfo
	}
	if carrierInfo == nil {
		carrierInfo = &v2.ConsignmentCarrierInfo{}
	}
	if carrierInfo.GrossWeightKG == 0 && metrics.GrossWeightKG > 0 {
		carrierInfo.GrossWeightKG = metrics.GrossWeightKG
	}
	if carrierInfo.Service == "" {
		carrierInfo.Service = metrics.Service
	}
	if carrierInfo.FreightCost == "" && metrics.FreightCost != "" {
		carrierInfo.FreightCost = metrics.FreightCost
		carrierInfo.FreightCurrency = metrics.FreightCurrency
	}
	return carrierInfo
}

func (s *Server) handleDownloadStoredFile(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid file id")
	if !ok {
		return
	}
	name, data, err := s.deps.MasterData.GetFileContent(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if name == "" {
		name = fmt.Sprintf("attachment-%d.bin", id)
	}
	safeName := strings.Map(func(r rune) rune {
		if r < 0x20 || r == '"' || r == '\\' || r == '/' {
			return '_'
		}
		return r
	}, name)
	ct := http.DetectContentType(data)
	if strings.HasSuffix(strings.ToLower(safeName), ".pdf") {
		ct = "application/pdf"
	} else if strings.HasPrefix(ct, "text/html") {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, safeName))
	w.WriteHeader(http.StatusOK)
	//nolint:gosec // G705: binary attachment served with non-HTML Content-Type and nosniff.
	_, _ = w.Write(data)
}

type transitionRequest struct {
	NextState     domain.ConsignmentState `json:"next_state"`
	RowVersionHex string                  `json:"row_version_hex"`
	Reason        string                  `json:"reason"`
}

func (s *Server) handleTransitionConsignment(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	var req transitionRequest
	if decErr := s.decodeJSON(w, r, &req); decErr != nil {
		writeDomainError(w, decErr)
		return
	}
	var expectedRV domain.RowVersion
	if strings.TrimSpace(req.RowVersionHex) != "" {
		rv, hexErr := hex.DecodeString(strings.TrimSpace(req.RowVersionHex))
		if hexErr != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid row_version_hex")
			return
		}
		expectedRV = rv
	}
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		probe := []domain.Consignment{{ID: id}}
		s.deps.V2Store.EnrichConsignments(r.Context(), probe)
		if eff := probe[0].EffectiveState; eff != "" && !eff.CanTransitionTo(req.NextState) {
			writeDomainError(w, fmt.Errorf("%w: effective status %s cannot transition to %s", domain.ErrInvalidStateTransition, eff, req.NextState))
			return
		}
	}
	updated, err := s.deps.Dispatch.TransitionState(r.Context(), id, expectedRV, req.NextState, req.Reason, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleListDocumentItems(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	items, err := s.deps.Consignments.ListDocumentItems(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateDocumentItem(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	var it domain.DocumentItem
	if decErr := s.decodeJSON(w, r, &it); decErr != nil {
		writeDomainError(w, decErr)
		return
	}
	it.DocumentID = id
	created, err := s.deps.Consignments.CreateDocumentItem(r.Context(), nil, it, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleListSerials(w http.ResponseWriter, r *http.Request) {
	guid := strings.TrimSpace(r.PathValue("guid"))
	serials, err := s.deps.Consignments.ListSerialNumbers(r.Context(), guid)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, serials)
}

type bulkSerialRequest struct {
	Raw string `json:"raw"`
	CIP bool   `json:"cip"`
}

func (s *Server) handleBulkAddSerials(w http.ResponseWriter, r *http.Request) {
	guid := strings.TrimSpace(r.PathValue("guid"))
	var req bulkSerialRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	added, err := s.deps.Dispatch.BulkAddSerialNumbers(r.Context(), guid, req.Raw, req.CIP, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, added)
}

func (s *Server) handleListPacking(w http.ResponseWriter, r *http.Request) {
	ownerGUID := strings.TrimSpace(r.PathValue("ownerGUID"))
	nodes, err := s.deps.Packing.ListPackingByOwner(r.Context(), ownerGUID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nodes)
}

func (s *Server) handleAddPacking(w http.ResponseWriter, r *http.Request) {
	var p domain.Packing
	if err := s.decodeJSON(w, r, &p); err != nil {
		writeDomainError(w, err)
		return
	}
	created, err := s.deps.Dispatch.AddPackingNode(r.Context(), p, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleListPackingData(w http.ResponseWriter, r *http.Request) {
	packingGUID := strings.TrimSpace(r.PathValue("packingGUID"))
	list, err := s.deps.Packing.ListPackingData(r.Context(), packingGUID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreatePackingData(w http.ResponseWriter, r *http.Request) {
	s.handleMutatePackingData(w, r, false)
}

func (s *Server) handleUpdatePackingData(w http.ResponseWriter, r *http.Request) {
	s.handleMutatePackingData(w, r, true)
}

func (s *Server) handleMutatePackingData(w http.ResponseWriter, r *http.Request, isUpdate bool) {
	var pd domain.PackingData
	if err := s.decodeJSON(w, r, &pd); err != nil {
		writeDomainError(w, err)
		return
	}
	if isUpdate {
		pd.GUID = strings.TrimSpace(r.PathValue("guid"))
		updated, err := s.deps.Packing.UpdatePackingDataTracking(r.Context(), nil, pd, actorFromRequest(r))
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, updated)
		return
	}
	pd.PackingGUID = strings.TrimSpace(r.PathValue("packingGUID"))
	created, err := s.deps.Packing.CreatePackingData(r.Context(), nil, pd, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleExportConsignmentsXLSX(w http.ResponseWriter, r *http.Request) {
	s.exportConsignments(
		w, r,
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"consignments.xlsx",
		reports.ExportConsignmentsXLSX,
	)
}

func (s *Server) handleExportConsignmentsCSV(w http.ResponseWriter, r *http.Request) {
	s.exportConsignments(
		w, r,
		"text/csv; charset=utf-8",
		"consignments.csv",
		reports.ExportConsignmentsCSV,
	)
}

func (s *Server) exportConsignments(
	w http.ResponseWriter,
	r *http.Request,
	contentType string,
	filename string,
	exportFn func(ctx context.Context, list []domain.Consignment, out io.Writer) error,
) {
	list, err := s.deps.Consignments.ListConsignments(r.Context(), parseConsignmentFilter(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	if expErr := exportFn(r.Context(), list, w); expErr != nil {
		s.deps.Logger.ErrorContext(r.Context(), "export consignments failed", "filename", filename, "error", expErr.Error())
	}
}

const (
	entityConsignment = "consignment"
	shaPrefixLen      = 12
)

func consignmentPDFDownloadName(c domain.Consignment, docType reports.DocumentType) string {
	var title string
	switch docType {
	case reports.DocDeliveryNote:
		title = "Delivery Note"
	case reports.DocPackingList:
		title = "Packing List"
	case reports.DocCommercialInvoice:
		title = "Commercial Invoice"
	case reports.DocConsignmentManifest:
		title = "Shipment Manifest"
	case reports.DocPrefCalcBOM:
		title = "Preference BOM"
	default:
		title = string(docType)
	}
	prefix := ""
	if !c.ConsignmentDate.IsZero() {
		prefix = c.ConsignmentDate.Format(time.DateOnly) + " - "
	}
	return fmt.Sprintf("%s%s #%d.pdf", prefix, title, c.ConsignmentNumber)
}

func isFinalizedShipmentState(st domain.ConsignmentState) bool {
	switch st {
	case domain.StateShipped, domain.StateDispatched, domain.StateExported, domain.StateDelivered, domain.StateClosed:
		return true
	case domain.StateOpen, domain.StateReleased, domain.StateReady, domain.StateCancelled:
		return false
	default:
		return false
	}
}

func (s *Server) resolveConsignmentEffectiveState(ctx context.Context, c domain.Consignment) domain.ConsignmentState {
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(ctx) {
		slice := []domain.Consignment{c}
		s.deps.V2Store.EnrichConsignments(ctx, slice)
		if slice[0].EffectiveState != "" {
			return slice[0].EffectiveState
		}
	}
	return c.State
}

func normalizeConsignmentDocType(raw string) reports.DocumentType {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "shipping_list" {
		return reports.DocDeliveryNote
	}
	return reports.DocumentType(trimmed)
}

func (s *Server) tryServeStoredConsignmentPDF(w http.ResponseWriter, r *http.Request, c domain.Consignment, blobDocType, downloadName string) bool {
	if s.deps.V2Store == nil || s.deps.BlobStore == nil {
		return false
	}
	stored, found, err := s.deps.V2Store.GetLatestVoucherBlob(r.Context(), entityConsignment, strconv.Itoa(c.ID), blobDocType)
	if err != nil || !found {
		return false
	}
	data, err := s.deps.BlobStore.Read(stored.RelPath, stored.SHA256)
	if err != nil {
		return false
	}
	w.Header().Set("X-Document-Source", "stored")
	w.Header().Set("X-Content-SHA256", stored.SHA256)
	writePDF(w, downloadName, data)
	return true
}

func (s *Server) findLegacyInvoiceFile(ctx context.Context, c domain.Consignment) (store.StoredFile, bool) {
	if s.deps.MasterData == nil || strings.TrimSpace(c.GUID) == "" {
		return store.StoredFile{}, false
	}
	files, err := s.deps.MasterData.ListFilesByOwner(ctx, c.GUID)
	if err != nil {
		return store.StoredFile{}, false
	}
	for _, f := range files {
		if strings.EqualFold(strings.TrimSpace(f.Category), "InvoiceDoc") && f.SizeBytes > 0 {
			return f, true
		}
	}
	return store.StoredFile{}, false
}

// tryServeLegacyInvoicePDF serves an archived legacy InvoiceDoc from dFile verbatim
// without modification so GoBD immutability of already-issued legacy invoices is guaranteed.
func (s *Server) tryServeLegacyInvoicePDF(w http.ResponseWriter, r *http.Request, c domain.Consignment) bool {
	f, found := s.findLegacyInvoiceFile(r.Context(), c)
	if !found {
		return false
	}
	name, data, err := s.deps.MasterData.GetFileContent(r.Context(), f.ID)
	if err != nil || len(data) == 0 {
		return false
	}
	if strings.TrimSpace(name) == "" {
		name = consignmentPDFDownloadName(c, reports.DocCommercialInvoice)
	}
	sum := sha256.Sum256(data)
	w.Header().Set("X-Document-Source", "legacy")
	w.Header().Set("X-Content-SHA256", hex.EncodeToString(sum[:]))
	writePDF(w, name, data)
	return true
}

func (s *Server) handleConsignmentPDF(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	docType := normalizeConsignmentDocType(r.PathValue("docType"))
	c, err := s.deps.Consignments.GetConsignment(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}

	// Preserve already-created legacy invoices verbatim; never regenerate or overwrite them.
	if docType == reports.DocCommercialInvoice && s.tryServeLegacyInvoicePDF(w, r, c) {
		return
	}

	regenerate := r.URL.Query().Get("regenerate") == "1" || strings.EqualFold(r.URL.Query().Get("regenerate"), "true")
	if regenerate {
		ident, _ := auth.IdentityFromContext(r.Context())
		if ident.Role != auth.RoleAdmin {
			writeJSONError(w, http.StatusForbidden, "only admins may regenerate stored PDFs")
			return
		}
	}

	downloadName := consignmentPDFDownloadName(c, docType)
	blobDocType := "generated_" + string(docType)
	profileOverride := strings.TrimSpace(r.URL.Query().Get("profile"))
	shouldFreeze := profileOverride == "" && (isFinalizedShipmentState(s.resolveConsignmentEffectiveState(r.Context(), c)) || regenerate)

	if !regenerate && shouldFreeze && s.tryServeStoredConsignmentPDF(w, r, c, blobDocType, downloadName) {
		return
	}

	pdfBytes, einvoiceProfile, err := s.renderConsignmentDocumentPDF(r.Context(), c, docType, profileOverride)
	if err != nil {
		s.deps.Logger.ErrorContext(r.Context(), "render consignment PDF failed",
			"consignment_id", c.ID, "doc_type", string(docType), "error", err.Error())
		writeDomainError(w, err)
		return
	}
	if einvoiceProfile != "" {
		w.Header().Set("X-EInvoice-Format", "ZUGFeRD")
		w.Header().Set("X-EInvoice-Profile", string(einvoiceProfile))
		w.Header().Set("X-EInvoice-XML", zugferd.DefaultAttachmentFileName(einvoiceProfile))
	}

	sourceLabel := s.maybeStoreConsignmentPDF(r, c.ID, docType, blobDocType, downloadName, pdfBytes, shouldFreeze, regenerate, w)
	w.Header().Set("X-Document-Source", sourceLabel)
	writePDF(w, downloadName, pdfBytes)
}

func (s *Server) maybeStoreConsignmentPDF(
	r *http.Request,
	consignmentID int,
	docType reports.DocumentType,
	blobDocType string,
	downloadName string,
	pdfBytes []byte,
	shouldFreeze bool,
	regenerate bool,
	w http.ResponseWriter,
) string {
	if !shouldFreeze || s.deps.BlobStore == nil {
		return "dynamic"
	}
	stored, err := s.deps.BlobStore.Put(r.Context(), entityConsignment, strconv.Itoa(consignmentID), blobDocType, downloadName, pdfBytes)
	if err != nil {
		return "dynamic"
	}
	w.Header().Set("X-Content-SHA256", stored.SHA256)
	sourceLabel := "generated"
	if regenerate {
		sourceLabel = "regenerated"
	}
	s.recordPDFGenerationAudit(r, consignmentID, string(docType), sourceLabel, stored.SHA256)
	return sourceLabel
}

func (s *Server) handleRegenerateConsignmentPDF(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	docType := normalizeConsignmentDocType(r.PathValue("docType"))
	c, err := s.deps.Consignments.GetConsignment(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if docType == reports.DocCommercialInvoice {
		if _, hasLegacy := s.findLegacyInvoiceFile(r.Context(), c); hasLegacy {
			writeJSONError(w, http.StatusConflict, "legacy commercial invoice is preserved verbatim and cannot be modified or regenerated")
			return
		}
	}
	if s.deps.BlobStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "document blob store not configured")
		return
	}
	pdfBytes, _, err := s.renderConsignmentDocumentPDF(r.Context(), c, docType, "")
	if err != nil {
		writeDomainError(w, err)
		return
	}
	downloadName := consignmentPDFDownloadName(c, docType)
	stored, err := s.deps.BlobStore.Put(r.Context(), entityConsignment, strconv.Itoa(c.ID), "generated_"+string(docType), downloadName, pdfBytes)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	s.recordPDFGenerationAudit(r, c.ID, string(docType), "regenerated", stored.SHA256)
	writeJSON(w, http.StatusOK, stored)
}

func (s *Server) recordPDFGenerationAudit(r *http.Request, consignmentID int, docType, actionKind, sha string) {
	if s.deps.Audit == nil {
		return
	}
	ident, _ := auth.IdentityFromContext(r.Context())
	s.deps.Audit.Record(r.Context(), audit.Event{
		Actor:      actorFromRequest(r),
		Role:       ident.Role.String(),
		Action:     "document." + actionKind,
		Resource:   entityConsignment,
		ResourceID: strconv.Itoa(consignmentID),
		Outcome:    audit.OutcomeSuccess,
		Detail:     fmt.Sprintf("%s sha256:%s", docType, sha[:min(shaPrefixLen, len(sha))]),
	})
}

func (s *Server) buildConsignmentPDFPayload(
	ctx context.Context,
	c domain.Consignment,
	docType reports.DocumentType,
) (map[string]any, error) {
	docID := c.MainDocumentID
	if docID <= 0 {
		docID = c.ID
	}
	switch docType {
	case reports.DocDeliveryNote:
		items, err := s.deps.Consignments.ListDocumentItems(ctx, docID)
		if err != nil {
			return nil, err //nolint:wrapcheck // domain/store error handled by writeDomainError
		}
		recipient, _ := s.deps.MasterData.ResolveConsignmentRecipient(ctx, c)
		serialMap := make(map[string][]domain.DocumentItemSerialNumber, len(items))
		for _, it := range items {
			if sns, snErr := s.deps.Consignments.ListSerialNumbers(ctx, it.GUID); snErr == nil {
				serialMap[it.GUID] = sns
			}
		}
		return reports.BuildDeliveryNotePayload(c, recipient, items, serialMap), nil
	case reports.DocPackingList:
		nodes, err := s.deps.Packing.ListPackingByOwner(ctx, c.GUID)
		if err != nil {
			return nil, err //nolint:wrapcheck // domain/store error handled by writeDomainError
		}
		dataMap := make(map[string][]domain.PackingData, len(nodes))
		for _, n := range nodes {
			if pds, pdErr := s.deps.Packing.ListPackingData(ctx, n.GUID); pdErr == nil {
				dataMap[n.GUID] = pds
			}
		}
		return reports.BuildPackingListPayload(c, nodes, dataMap) //nolint:wrapcheck // reports error handled by writeDomainError
	case reports.DocCommercialInvoice:
		items, err := s.deps.Consignments.ListDocumentItems(ctx, docID)
		if err != nil {
			return nil, err //nolint:wrapcheck // domain/store error handled by writeDomainError
		}
		recipient, _ := s.deps.MasterData.ResolveConsignmentRecipient(ctx, c)
		lines := make([]reports.InvoiceLine, 0, len(items))
		for _, it := range items {
			lines = append(lines, reports.InvoiceLine{
				ItemNumber:  it.ItemNumber,
				Part:        it.Part,
				Description: it.Description1,
				Quantity:    it.Quantity,
			})
		}
		return reports.BuildCommercialInvoicePayload(c, recipient, "EUR", lines) //nolint:wrapcheck // reports error handled by writeDomainError
	case reports.DocConsignmentManifest:
		return reports.BuildConsignmentManifestPayload(c.Company, time.Now().UTC(), []domain.Consignment{c}), nil
	case reports.DocPrefCalcBOM:
		return nil, reports.ErrUnknownDocument
	default:
		return nil, reports.ErrUnknownDocument
	}
}
