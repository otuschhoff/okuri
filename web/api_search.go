package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/search"
)

const (
	defaultGlobalSearchLimit = 80
	v2SearchCategoryCap      = 25
	entityTypeAgent          = "agent"
)

func (s *Server) registerSearchRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/search", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleSearch)))
	mux.Handle("POST /api/search/reindex", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleSearchReindex)))
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if s.deps.Search == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "full-text search index is not configured")
		return
	}
	q := r.URL.Query()
	queryText := strings.TrimSpace(q.Get("q"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = defaultGlobalSearchLimit
	}
	resp, err := s.deps.Search.Query(r.Context(), queryText, limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}

	if queryText != "" && s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		ident, _ := auth.IdentityFromContext(r.Context())
		resp.Hits = s.enrichGlobalSearchHits(r.Context(), queryText, resp.Hits, s.excludedCompanies(r), ident.Role == auth.RoleAdmin)
	}

	if filterType := strings.ToLower(strings.TrimSpace(q.Get("type"))); filterType != "" {
		filtered := make([]search.Hit, 0, len(resp.Hits))
		for _, h := range resp.Hits {
			if strings.EqualFold(h.EntityType, filterType) {
				filtered = append(filtered, h)
			}
		}
		resp.Hits = filtered
	}
	writeJSON(w, http.StatusOK, resp)
}

// enrichGlobalSearchHits replaces raw un-merged FTS5 customer hits with canonical,
// merge-aware customers from okuri.db (hiding legacy/alias entries whenever their
// canonical master is present) and adds native customer-order, carrier-order, and
// (admin-only) agent matches.
func (s *Server) enrichGlobalSearchHits(
	ctx context.Context,
	queryText string,
	ftsHits []search.Hit,
	excl []string,
	isAdmin bool,
) []search.Hit {
	out := make([]search.Hit, 0, len(ftsHits)+v2SearchCategoryCap)
	seen := make(map[string]struct{}, len(ftsHits))
	addHit := func(h search.Hit) {
		key := strings.ToLower(h.EntityType + "|" + h.EntityID + "|" + h.Title)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, h)
	}

	s.appendCanonicalCustomerHits(ctx, queryText, excl, addHit)

	// 2. Keep all non-customer FTS5 hits (consignments, parts, items, tracking, serials).
	for _, h := range ftsHits {
		if strings.EqualFold(h.EntityType, jsonKeyCustomer) {
			continue
		}
		addHit(h)
	}

	// 3. Add native Customer Orders (POs), Carrier Orders, and (admin-only) Agents.
	s.appendOrderSearchHits(ctx, queryText, excl, addHit)
	if isAdmin {
		s.appendAgentSearchHits(ctx, queryText, excl, addHit)
	}
	return out
}

func (s *Server) appendCanonicalCustomerHits(ctx context.Context, queryText string, excl []string, addHit func(search.Hit)) {
	custs, err := s.deps.V2Store.ListCustomersMerged(ctx, queryText, false, v2SearchCategoryCap, 0, excl...)
	if err != nil {
		return
	}
	for _, c := range custs {
		parts := make([]string, 0, 4)
		if c.Street != "" {
			parts = append(parts, c.Street)
		}
		if zc := strings.TrimSpace(c.Zip + " " + c.City); zc != "" {
			parts = append(parts, zc)
		}
		if c.Country != "" {
			parts = append(parts, c.Country)
		}
		if c.AliasCount > 0 {
			parts = append(parts, fmt.Sprintf("+%d variants", c.AliasCount))
		}
		addHit(search.Hit{
			EntityType: jsonKeyCustomer,
			EntityID:   strconv.FormatInt(c.ID, 10),
			Title:      c.Name,
			Subtitle:   strings.Join(parts, " · "),
		})
	}
}

func (s *Server) appendOrderSearchHits(ctx context.Context, queryText string, excl []string, addHit func(search.Hit)) {
	if pos, err := s.deps.V2Store.ListCustomerOrdersTable(ctx, queryText, v2SearchCategoryCap, 0, excl...); err == nil {
		for _, po := range pos {
			sub := fmt.Sprintf("%d consignment(s)", po.ConsignmentCount)
			if po.CustomerName != "" {
				sub = po.CustomerName + " · " + sub
			}
			addHit(search.Hit{
				EntityType: "customer_order",
				EntityID:   po.OrderNumber,
				Title:      po.OrderNumber,
				Subtitle:   sub,
			})
		}
	}
	if cos, err := s.deps.V2Store.ListCarrierOrders(ctx, queryText, v2SearchCategoryCap, 0, excl...); err == nil {
		for _, co := range cos {
			sub := strings.Trim(strings.TrimSpace(strings.Join([]string{co.CustomerName, co.TrackingID}, " · ")), " ·")
			addHit(search.Hit{
				EntityType: "carrier_order",
				EntityID:   co.OrderCode,
				Title:      co.OrderCode,
				Subtitle:   sub,
			})
		}
	}
}

func (s *Server) appendAgentSearchHits(ctx context.Context, queryText string, excl []string, addHit func(search.Hit)) {
	agents, err := s.deps.V2Store.ListAgents(ctx, queryText, v2SearchCategoryCap, 0, excl...)
	if err != nil {
		return
	}
	for _, a := range agents {
		title := a.Username
		if a.ADDisplayName != "" {
			title = fmt.Sprintf("%s (%s)", a.ADDisplayName, a.Username)
		}
		sub := a.ADUPN
		if sub == "" {
			sub = fmt.Sprintf("%d actions · %d consignments", a.ActionCount, a.ConsignmentCount)
		}
		addHit(search.Hit{
			EntityType: entityTypeAgent,
			EntityID:   a.Username,
			Title:      title,
			Subtitle:   sub,
		})
	}
}

func (s *Server) handleSearchReindex(w http.ResponseWriter, r *http.Request) {
	if s.deps.Search == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "full-text search index is not configured")
		return
	}
	count, err := s.deps.Search.Rebuild(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		jsonKeyStatus: "ok",
		"indexed":     count,
	})
}
