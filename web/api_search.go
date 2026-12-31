package web

import (
	"net/http"
	"strconv"

	"github.com/otuschhoff/okuri/auth"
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
	limit, _ := strconv.Atoi(q.Get("limit"))
	resp, err := s.deps.Search.Query(r.Context(), q.Get("q"), limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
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
