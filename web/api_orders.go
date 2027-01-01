package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/carrierbridge"
	v2 "github.com/otuschhoff/okuri/v2"
)

func (s *Server) registerOrderRoutes(mux *http.ServeMux) {
	viewerRoutes := map[string]http.HandlerFunc{
		"GET /api/carrier-orders":                       s.handleListCarrierOrders,
		"GET /api/tracking-ids":                         s.handleListTrackingIDs,
		"GET /api/tracking-ids/{id}/events":             s.handleListTrackingEvents,
		"GET /api/customer-orders":                      s.handleListCustomerOrdersTable,
		"GET /api/customer-orders/{order}/consignments": s.handleListConsignmentsByCustomerOrder,
	}
	for pattern, h := range viewerRoutes {
		mux.Handle(pattern, s.guard(auth.RoleViewer, h))
	}
	mux.Handle("POST /api/tracking-ids/{id}/sync", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleSyncTrackingEvents)))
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

func (s *Server) handleListTrackingEvents(w http.ResponseWriter, r *http.Request) {
	trackingID := r.PathValue("id")
	carrier := v2.GuessCarrier(trackingID)
	tc := carrierbridge.NewTrackingClient(s.deps.Config.CarrierBridge.Providers)
	var events []v2.TrackingEventRow
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		if list, err := s.deps.V2Store.ListTrackingEvents(r.Context(), trackingID); err == nil {
			events = list
		}
	}
	if events == nil {
		events = []v2.TrackingEventRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tracking_id":        trackingID,
		"carrier":            carrier,
		"carrier_configured": tc.HasProvider(carrier),
		"events":             events,
	})
}

func (s *Server) handleSyncTrackingEvents(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSONError(w, http.StatusServiceUnavailable, "native store not initialized")
		return
	}
	trackingID := r.PathValue("id")
	carrier := r.URL.Query().Get("carrier")
	if carrier == "" {
		carrier = v2.GuessCarrier(trackingID)
	}
	tc := carrierbridge.NewTrackingClient(s.deps.Config.CarrierBridge.Providers)
	fetched, err := tc.FetchEvents(r.Context(), carrier, trackingID)
	if err != nil {
		if errors.Is(err, carrierbridge.ErrTrackingNotConfigured) {
			writeJSONError(w, http.StatusPreconditionFailed, err.Error())
			return
		}
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	rows := make([]v2.TrackingEventRow, 0, len(fetched))
	delivered := false
	latestStatus := ""
	for _, ev := range fetched {
		if latestStatus == "" && ev.Description != "" {
			latestStatus = ev.Description
		}
		if v2.IsDeliveredStatus(ev.StatusCode, ev.Description) {
			delivered = true
		}
		rows = append(rows, v2.TrackingEventRow{
			TrackingID:  ev.TrackingID,
			Carrier:     ev.Carrier,
			EventTime:   ev.EventTime,
			StatusCode:  ev.StatusCode,
			Description: ev.Description,
			Location:    ev.Location,
			Source:      ev.Source,
			FetchedAt:   nowISO,
		})
	}
	inserted, err := s.deps.V2Store.UpsertTrackingEvents(r.Context(), rows)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	_ = s.deps.V2Store.RecordTrackingSync(r.Context(), trackingID, carrier, nowISO, latestStatus, delivered, "")
	events, err := s.deps.V2Store.ListTrackingEvents(r.Context(), trackingID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tracking_id": trackingID,
		"carrier":     carrier,
		"inserted":    inserted,
		"events":      events,
	})
}
