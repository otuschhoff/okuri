package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/auth"
)

func (s *Server) registerCustomerMergeRoutes(mux *http.ServeMux) {
	routes := []struct {
		pattern string
		role    auth.Role
		fn      http.HandlerFunc
	}{
		{"GET /api/customers/duplicates", auth.RoleOperator, s.handleListCustomerDuplicates},
		{"GET /api/customers/{id}/variants", auth.RoleViewer, s.handleGetCustomerVariants},
		{"GET /api/customers/{id}/consignments", auth.RoleViewer, s.handleListCustomerConsignments},
		{"POST /api/customers/merge", auth.RoleOperator, s.handleMergeCustomers},
		{"POST /api/customers/auto-merge", auth.RoleAdmin, s.handleAutoMergeCustomers},
		{"DELETE /api/customers/merges/{alias_id}", auth.RoleOperator, s.handleUnmergeCustomer},
	}
	for _, rt := range routes {
		mux.Handle(rt.pattern, s.guard(rt.role, rt.fn))
	}
}

func (s *Server) parseCustomerPathID(w http.ResponseWriter, r *http.Request, param string) (int64, bool) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "native customer store not initialized")
		return 0, false
	}
	id, err := strconv.ParseInt(r.PathValue(param), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid "+param)
		return 0, false
	}
	return id, true
}

func (s *Server) handleGetCustomerVariants(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseCustomerPathID(w, r, "id")
	if !ok {
		return
	}
	cluster, err := s.deps.V2Store.GetCustomerCluster(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cluster)
}

func (s *Server) handleListCustomerConsignments(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid customer id")
		return
	}
	q := r.URL.Query()
	exactOnly := q.Get("exact") == "1" || strings.EqualFold(q.Get("exact"), "true")
	variantID, _ := strconv.ParseInt(q.Get("variant_id"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	list, err := s.deps.V2Store.ListCustomerConsignments(r.Context(), id, exactOnly, variantID, limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleListCustomerDuplicates(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	clusters, err := s.deps.V2Store.FindCustomerDuplicateClusters(r.Context(), s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, clusters)
}

type mergeCustomerRequest struct {
	AliasID     int64  `json:"alias_id"`
	CanonicalID int64  `json:"canonical_id"`
	Reason      string `json:"reason"`
}

func (s *Server) handleMergeCustomers(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "native customer store not initialized")
		return
	}
	var req mergeCustomerRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	actor := actorFromRequest(r)
	if err := s.deps.V2Store.MergeCustomers(r.Context(), req.AliasID, req.CanonicalID, req.Reason, actor); err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actor,
			Role:       ident.Role.String(),
			Action:     "customer.merge",
			Resource:   jsonKeyCustomer,
			ResourceID: fmt.Sprintf("%d->%d", req.AliasID, req.CanonicalID),
			Outcome:    audit.OutcomeSuccess,
			Detail:     req.Reason,
		})
	}
	cluster, err := s.deps.V2Store.GetCustomerCluster(r.Context(), req.CanonicalID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cluster)
}

func (s *Server) handleAutoMergeCustomers(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "native customer store not initialized")
		return
	}
	actor := actorFromRequest(r)
	rep, err := s.deps.V2Store.AutoMergeObviousCustomers(r.Context(), actor, s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actor,
			Role:       ident.Role.String(),
			Action:     "customer.auto_merge_obvious",
			Resource:   "customer_merges",
			ResourceID: "batch",
			Outcome:    audit.OutcomeSuccess,
			Detail:     fmt.Sprintf("clusters=%d aliases=%d", rep.ClustersMerged, rep.AliasesMerged),
		})
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleUnmergeCustomer(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "native customer store not initialized")
		return
	}
	aliasID, err := strconv.ParseInt(r.PathValue("alias_id"), 10, 64)
	if err != nil || aliasID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid alias_id")
		return
	}
	if err := s.deps.V2Store.UnmergeCustomer(r.Context(), aliasID); err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       ident.Role.String(),
			Action:     "customer.unmerge",
			Resource:   jsonKeyCustomer,
			ResourceID: strconv.FormatInt(aliasID, 10),
			Outcome:    audit.OutcomeSuccess,
			Detail:     "alias restored to standalone customer",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{jsonKeyStatus: "unmerged", "alias_id": aliasID})
}
