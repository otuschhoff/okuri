package web

import (
	"net/http"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/docs"
)

func (s *Server) registerHelpRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/help", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListHelp)))
	mux.Handle("GET /api/help/{slug}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetHelp)))
}

func (s *Server) handleListHelp(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, docs.ListHelpArticles())
}

func (s *Server) handleGetHelp(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	art, ok := docs.GetHelpArticle(slug)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "help article not found")
		return
	}
	writeJSON(w, http.StatusOK, art)
}
