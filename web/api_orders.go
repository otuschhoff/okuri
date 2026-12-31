package web

import (
	"context"
	"net/http"
	"strconv"

	"github.com/otuschhoff/okuri/auth"
)

func (s *Server) registerOrderRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/carrier-orders", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListCarrierOrders)))
	mux.Handle("GET /api/tracking-ids", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListTrackingIDs)))
	mux.Handle("GET /api/customer-orders", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListCustomerOrdersTable)))
	mux.Handle("GET /api/customer-orders/{order}/consignments", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListConsignmentsByCustomerOrder)))
}

func serveV2PagedList[T any](
	s *Server,
	w http.ResponseWriter,
	r *http.Request,
	listFn func(ctx context.Context, search string, limit, offset int, excl ...string) ([]T, error),
	countFn func(ctx context.Context, search string, excl ...string) (int64, int64, error),
) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	searchQ := q.Get("q")
	excl := s.excludedCompanies(r)

	list, err := listFn(r.Context(), searchQ, limit, offset, excl...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if total, matched, cErr := countFn(r.Context(), searchQ, excl...); cErr == nil {
		w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
		w.Header().Set("X-Filtered-Count", strconv.FormatInt(matched, 10))
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleListCarrierOrders(w http.ResponseWriter, r *http.Request) {
	serveV2PagedList(s, w, r, s.deps.V2Store.ListCarrierOrders, s.deps.V2Store.CountCarrierOrders)
}

func (s *Server) handleListTrackingIDs(w http.ResponseWriter, r *http.Request) {
	serveV2PagedList(s, w, r, s.deps.V2Store.ListTrackingIDs, s.deps.V2Store.CountTrackingIDs)
}

func (s *Server) handleListCustomerOrdersTable(w http.ResponseWriter, r *http.Request) {
	serveV2PagedList(s, w, r, s.deps.V2Store.ListCustomerOrdersTable, s.deps.V2Store.CountCustomerOrdersTable)
}

func (s *Server) handleListConsignmentsByCustomerOrder(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	order := r.PathValue("order")
	list, err := s.deps.V2Store.ListConsignmentsByCustomerOrder(r.Context(), order, limit, s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
