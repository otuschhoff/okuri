package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/auth"
	v2 "github.com/otuschhoff/okuri/v2"
)

func (s *Server) registerTrackingExceptionRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/tracking-ids/exceptions", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListTrackingExceptions)))
}

func (s *Server) handleListTrackingExceptions(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSON(w, http.StatusOK, v2.TrackingExceptionsResponse{Items: []v2.TrackingException{}})
		return
	}
	q := r.URL.Query()
	staleDays, _ := strconv.Atoi(strings.TrimSpace(q.Get("stale_days")))
	windowDays, _ := strconv.Atoi(strings.TrimSpace(q.Get("window_days")))
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))

	resp, err := s.deps.V2Store.ListTrackingExceptions(
		r.Context(),
		time.Now().UTC(),
		staleDays,
		windowDays,
		limit,
		s.excludedCompanies(r)...,
	)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
