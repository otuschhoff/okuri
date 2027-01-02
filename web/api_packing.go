package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

func (s *Server) registerPackingOverviewRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/packing/summary", s.guard(auth.RoleViewer, http.HandlerFunc(s.handlePackingSummary)))
	mux.Handle("GET /api/packing/units", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListHandlingUnits)))
}

func (s *Server) handlePackingSummary(w http.ResponseWriter, r *http.Request) {
	summary, err := s.deps.Packing.GetPackingSummary(r.Context(), s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleListHandlingUnits(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	offset, _ := strconv.Atoi(strings.TrimSpace(q.Get("offset")))
	filter := store.HandlingUnitFilter{
		Search:      strings.TrimSpace(q.Get("q")),
		PackageType: strings.TrimSpace(q.Get("package_type")),
		Company:     strings.TrimSpace(q.Get("company")),
		Limit:       limit,
		Offset:      offset,
	}
	items, total, err := s.deps.Packing.ListHandlingUnits(r.Context(), filter, s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	s.enrichHandlingUnitsFromV2(r.Context(), items)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": total,
	})
}

// enrichHandlingUnitsFromV2 populates effective_state, recipient_id, and recipient_name
// on handling unit rows using the v2 native SQLite projection when available.
func (s *Server) enrichHandlingUnitsFromV2(ctx context.Context, items []store.HandlingUnitRow) {
	if s.deps.V2Store == nil || len(items) == 0 || !s.deps.V2Store.Ready(ctx) {
		return
	}
	seen := make(map[int]int, len(items))
	probes := make([]domain.Consignment, 0, len(items))
	for _, it := range items {
		if _, ok := seen[it.ConsignmentID]; !ok {
			seen[it.ConsignmentID] = len(probes)
			probes = append(probes, domain.Consignment{ID: it.ConsignmentID, State: it.State})
		}
	}
	s.deps.V2Store.EnrichConsignments(ctx, probes)
	for i := range items {
		p := probes[seen[items[i].ConsignmentID]]
		items[i].EffectiveState = p.EffectiveState
		items[i].RecipientID = p.RecipientID
		items[i].RecipientName = p.RecipientName
	}
}
