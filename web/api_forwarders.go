package web

import (
	"net/http"

	"github.com/otuschhoff/okuri/auth"
)

func (s *Server) registerForwarderRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/forwarders", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListForwarders)))
	mux.Handle("GET /api/forwarders/{code}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetForwarder)))
}

func (s *Server) handleListForwarders(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.MasterData.ListForwarders(r.Context(), s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGetForwarder(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	detail, err := s.deps.MasterData.GetForwarderDetail(r.Context(), code, s.excludedCompanies(r)...)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) && len(detail.RecentShipments) > 0 {
		s.deps.V2Store.EnrichConsignments(r.Context(), detail.RecentShipments)
	}
	writeJSON(w, http.StatusOK, detail)
}
