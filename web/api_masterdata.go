package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

func (s *Server) registerMasterDataRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/dashboard/stats", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleDashboardStats)))
	mux.Handle("GET /api/dashboard/timeline", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleDashboardTimeline)))
	mux.Handle("GET /api/customers", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListCustomers)))
	mux.Handle("POST /api/customers", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleCreateCustomer)))
	mux.Handle("GET /api/customers/orders", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListCustomerOrders)))
	mux.Handle("GET /api/customers/{id}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetCustomer)))
	mux.Handle("PUT /api/customers/{id}", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleUpdateCustomer)))
	mux.Handle("GET /api/products", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListProducts)))
	mux.Handle("GET /api/products/{code}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetProduct)))
	mux.Handle("GET /api/products/{code}/consignments", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListProductConsignments)))
	// BDSG § 26 / BetrVG § 87(1)(6): employee action telemetry is restricted to admin role.
	mux.Handle("GET /api/agents", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleListAgents)))
	mux.Handle("GET /api/agents/{username}", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleGetAgent)))
	mux.Handle("GET /api/agents/{username}/actions", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleListAgentActions)))
	mux.Handle("GET /api/companies", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListCompanies)))
	mux.Handle("GET /api/tables/overview", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListPopulatedTables)))
	mux.Handle("GET /api/tables/{name}/rows", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleBrowseTable)))
	mux.Handle("GET /api/addresses", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListAddresses)))
	mux.Handle("POST /api/addresses", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleCreateAddress)))
	mux.Handle("GET /api/parts/{company}/{code}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetPart)))
	mux.Handle("POST /api/parts", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleCreatePart)))
	mux.Handle("GET /api/commodity-codes/{code}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListCommodityCodes)))
	mux.Handle("POST /api/commodity-codes", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleUpsertCommodityCode)))
	mux.Handle("GET /api/routing/resolve", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleResolveRouting)))
	mux.Handle("POST /api/routing", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleCreateRouting)))
	mux.Handle("GET /api/zone-costs/resolve", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleResolveZoneCost)))
	mux.Handle("POST /api/zone-costs", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleCreateZoneCost)))
}

func (s *Server) handleDashboardStats(w http.ResponseWriter, r *http.Request) {
	excl := s.excludedCompanies(r)
	stats, err := s.deps.MasterData.GetDashboardStats(r.Context(), excl...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		if effStates, sErr := s.deps.V2Store.GetEffectiveStateBuckets(r.Context(), excl...); sErr == nil && len(effStates) > 0 {
			stats.ByState = effStates
		}
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleDashboardTimeline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var countries, states []string
	if raw := strings.TrimSpace(q.Get("country")); raw != "" {
		countries = strings.Split(raw, ",")
	}
	if raw := strings.TrimSpace(q.Get("state")); raw != "" {
		states = strings.Split(raw, ",")
	}
	excl := s.excludedCompanies(r)
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		points, err := s.deps.V2Store.GetEffectiveTimeline(r.Context(), countries, states, excl...)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, points)
		return
	}
	points, err := s.deps.MasterData.GetConsignmentTimeline(r.Context(), countries, states, excl...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, points)
}

func (s *Server) handleBrowseTable(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	page, err := s.deps.MasterData.BrowseTable(r.Context(), store.TableBrowseRequest{
		TableName: r.PathValue("name"),
		Limit:     limit,
		Offset:    offset,
		Search:    q.Get("q"),
		SortBy:    q.Get("sort_by"),
		SortDir:   q.Get("sort_dir"),
	})
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if wantsTblx(r) {
		writeJSON(w, http.StatusOK, map[string]any{
			tblxColTable:  buildBrowseTablePayload(page),
			"total_rows":  page.TotalRows,
			"offset":      page.Offset,
			"next_offset": page.NextOffset,
			"has_more":    page.HasMore,
		})
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleListCustomers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	searchQ := q.Get("q")
	includeAliases := q.Get("include_aliases") == "1" || strings.EqualFold(q.Get("include_aliases"), "true")
	excl := s.excludedCompanies(r)
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		list, err := s.deps.V2Store.ListCustomersMerged(r.Context(), searchQ, includeAliases, limit, offset, excl...)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		if total, matched, cErr := s.deps.V2Store.CountCustomersMerged(r.Context(), searchQ, includeAliases, excl...); cErr == nil {
			w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
			w.Header().Set("X-Filtered-Count", strconv.FormatInt(matched, 10))
		}
		writeJSON(w, http.StatusOK, list)
		return
	}
	list, err := s.deps.MasterData.ListCustomers(r.Context(), searchQ, limit, offset)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGetCustomer(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "optimized customer store not initialized")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid customer id")
		return
	}
	cust, err := s.deps.V2Store.GetCustomerByID(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cust)
}

func (s *Server) handleListProducts(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	searchQ := q.Get("q")
	companyQ := q.Get("company")
	referencedOnly := q.Get("referenced_only") == "1" || strings.EqualFold(q.Get("referenced_only"), "true")
	excl := s.excludedCompanies(r)

	list, err := s.deps.V2Store.ListProducts(r.Context(), searchQ, companyQ, referencedOnly, limit, offset, excl...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if total, matched, cErr := s.deps.V2Store.CountProducts(r.Context(), searchQ, companyQ, referencedOnly, excl...); cErr == nil {
		w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
		w.Header().Set("X-Filtered-Count", strconv.FormatInt(matched, 10))
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGetProduct(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "native product store not initialized")
		return
	}
	prod, err := s.deps.V2Store.GetProductByCode(r.Context(), r.PathValue("code"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prod)
}

func (s *Server) handleListProductConsignments(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	list, err := s.deps.V2Store.ListProductConsignments(r.Context(), r.PathValue("code"), q.Get("company"), limit, s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if len(list) > 0 {
		s.deps.V2Store.EnrichConsignments(r.Context(), list)
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	serveV2PagedList(s, w, r, s.deps.V2Store.ListAgents, s.deps.V2Store.CountAgents)
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "native store not initialized")
		return
	}
	agent, err := s.deps.V2Store.GetAgentByUsername(r.Context(), r.PathValue("username"), s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agent)
}

func (s *Server) handleListAgentActions(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.deps.V2Store.ListAgentActions(r.Context(), r.PathValue("username"), limit, s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateCustomer(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "optimized customer store not initialized")
		return
	}
	var req store.CustomerSummary
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.deps.V2Store.CreateCustomer(r.Context(), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       ident.Role.String(),
			Action:     "customer.create",
			Resource:   jsonKeyCustomer,
			ResourceID: strconv.FormatInt(created.ID, 10),
			Outcome:    audit.OutcomeSuccess,
			Detail:     created.Name,
		})
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateCustomer(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "optimized customer store not initialized")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid customer id")
		return
	}
	var req store.CustomerSummary
	if decErr := s.decodeJSON(w, r, &req); decErr != nil {
		writeJSONError(w, http.StatusBadRequest, decErr.Error())
		return
	}
	updated, err := s.deps.V2Store.UpdateCustomer(r.Context(), id, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       ident.Role.String(),
			Action:     "customer.update",
			Resource:   jsonKeyCustomer,
			ResourceID: strconv.FormatInt(updated.ID, 10),
			Outcome:    audit.OutcomeSuccess,
			Detail:     updated.Name,
		})
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleListCustomerOrders(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		orders, err := s.deps.V2Store.ListCustomerOrders(r.Context(), q.Get("name"), q.Get("city"), q.Get("zip"), limit)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, orders)
		return
	}
	orders, err := s.deps.MasterData.ListCustomerOrders(
		r.Context(),
		q.Get("name"),
		q.Get("city"),
		q.Get("zip"),
		limit,
	)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orders)
}

func (s *Server) handleListCompanies(w http.ResponseWriter, r *http.Request) {
	names, err := s.deps.MasterData.ListCompanyNames(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if excl := s.excludedCompanies(r); len(excl) > 0 {
		filtered := make(map[string]string, len(names))
		exclSet := make(map[string]struct{}, len(excl))
		for _, co := range excl {
			exclSet[strings.TrimSpace(co)] = struct{}{}
		}
		for code, name := range names {
			if _, hidden := exclSet[strings.TrimSpace(code)]; !hidden {
				filtered[code] = name
			}
		}
		writeJSON(w, http.StatusOK, filtered)
		return
	}
	writeJSON(w, http.StatusOK, names)
}

func (s *Server) handleListPopulatedTables(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	tables, err := s.deps.MasterData.ListPopulatedTables(r.Context(), limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if wantsTblx(r) {
		writeJSON(w, http.StatusOK, buildPopulatedTablesTable(tables))
		return
	}
	writeJSON(w, http.StatusOK, tables)
}

func (s *Server) handleListAddresses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	list, err := s.deps.MasterData.ListAddresses(r.Context(), q.Get("company"), q.Get("search"), store.PageRequest{
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if wantsTblx(r) {
		writeJSON(w, http.StatusOK, buildAddressesTable(list))
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateAddress(w http.ResponseWriter, r *http.Request) {
	var a domain.Address
	if err := s.decodeJSON(w, r, &a); err != nil {
		writeDomainError(w, err)
		return
	}
	created, err := s.deps.MasterData.CreateAddress(r.Context(), nil, a, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetPart(w http.ResponseWriter, r *http.Request) {
	part, err := s.deps.MasterData.GetPartByCode(r.Context(), r.PathValue("company"), r.PathValue("code"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, part)
}

func (s *Server) handleCreatePart(w http.ResponseWriter, r *http.Request) {
	var p domain.Part
	if err := s.decodeJSON(w, r, &p); err != nil {
		writeDomainError(w, err)
		return
	}
	created, err := s.deps.MasterData.CreatePart(r.Context(), nil, p, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleListCommodityCodes(w http.ResponseWriter, r *http.Request) {
	codes, err := s.deps.MasterData.ListCommodityCodes(r.Context(), r.PathValue("code"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if wantsTblx(r) {
		writeJSON(w, http.StatusOK, buildCommodityCodesTable(codes))
		return
	}
	writeJSON(w, http.StatusOK, codes)
}

func (s *Server) handleUpsertCommodityCode(w http.ResponseWriter, r *http.Request) {
	var cc domain.CommodityCode
	if err := s.decodeJSON(w, r, &cc); err != nil {
		writeDomainError(w, err)
		return
	}
	created, err := s.deps.MasterData.UpsertCommodityCode(r.Context(), nil, cc, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleResolveRouting(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	at := time.Now().UTC()
	if rawDate := strings.TrimSpace(q.Get("date")); rawDate != "" {
		if parsed, err := time.Parse("2006-01-02", rawDate); err == nil {
			at = parsed
		}
	}
	matched, err := s.deps.Dispatch.RoutingCache().ResolveRouting(
		r.Context(),
		q.Get("company"),
		q.Get("country"),
		q.Get("zip"),
		at,
	)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, matched)
}

func (s *Server) handleCreateRouting(w http.ResponseWriter, r *http.Request) {
	var fr domain.ForwarderRouting
	if err := s.decodeJSON(w, r, &fr); err != nil {
		writeDomainError(w, err)
		return
	}
	created, err := s.deps.Dispatch.CreateForwarderRouting(r.Context(), fr, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleResolveZoneCost(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	zoneID, err := strconv.Atoi(q.Get("zone_id"))
	if err != nil || zoneID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid zone_id")
		return
	}
	val, err := domain.ParseDecimal(defaultDecimalStr(q.Get("value")))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	dist, err := domain.ParseDecimal(defaultDecimalStr(q.Get("distance")))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	tier, total, err := s.deps.Dispatch.RoutingCache().ResolveZoneCost(
		r.Context(),
		zoneID,
		q.Get("service_type"),
		val,
		dist,
	)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tier":  tier,
		"total": total,
	})
}

func (s *Server) handleCreateZoneCost(w http.ResponseWriter, r *http.Request) {
	var zc domain.ForwarderZoneCost
	if err := s.decodeJSON(w, r, &zc); err != nil {
		writeDomainError(w, err)
		return
	}
	created, err := s.deps.Dispatch.CreateForwarderZoneCost(r.Context(), zc, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func defaultDecimalStr(s string) string {
	if strings.TrimSpace(s) == "" {
		return "0"
	}
	return s
}
