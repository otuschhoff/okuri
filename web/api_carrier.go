package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/domain"
)

func (s *Server) registerCarrierRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/carrier/events", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListCarrierEvents)))
	mux.Handle("POST /api/carrier/labels", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleSubmitLabelJob)))
	mux.Handle("POST /api/carrier/daily-closing", s.guard(auth.RoleOperator, http.HandlerFunc(s.handleSubmitClosingJob)))
	mux.Handle("GET /api/carrier/pdf", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleDownloadCarrierPDF)))
}

func (s *Server) handleListCarrierEvents(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events := s.deps.SSE.RecentEvents(limit)
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleSubmitLabelJob(w http.ResponseWriter, r *http.Request) {
	if s.IsReadOnly() {
		writeJSONError(w, http.StatusServiceUnavailable, domain.ErrReadOnlyMode.Error())
		return
	}
	provider := s.activeCarrierProvider()
	if s.deps.CarrierQueue == nil || provider == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "carrier dispatch is not configured for the active mode")
		return
	}
	var req carrierbridge.LabelRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	if strings.TrimSpace(req.JobID) == "" {
		req.JobID = uuid.NewString()
	}

	err := s.deps.CarrierQueue.Submit(carrierbridge.Job{
		ID:            req.JobID,
		Command:       carrierbridge.CmdLabelStore,
		Carrier:       req.Carrier,
		ConsignmentID: req.ConsignmentID,
		Run: func(jobCtx context.Context) (string, error) {
			resp, cErr := provider.CreateLabel(jobCtx, req)
			if cErr != nil {
				return "", cErr //nolint:wrapcheck // carrier error surfaces directly in event telemetry
			}
			return resp.TrackingNumber, nil
		},
	})
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"job_id":      req.JobID,
		jsonKeyStatus: carrierbridge.EventStatusQueued,
	})
}

func (s *Server) handleSubmitClosingJob(w http.ResponseWriter, r *http.Request) {
	if s.IsReadOnly() {
		writeJSONError(w, http.StatusServiceUnavailable, domain.ErrReadOnlyMode.Error())
		return
	}
	provider := s.activeCarrierProvider()
	if s.deps.CarrierQueue == nil || provider == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "carrier dispatch is not configured for the active mode")
		return
	}
	var req carrierbridge.ClosingRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	if strings.TrimSpace(req.JobID) == "" {
		req.JobID = uuid.NewString()
	}

	cmd := carrierbridge.CmdDailyClosingFlag
	if req.Full {
		cmd = carrierbridge.CmdDailyClosingFull
	}
	err := s.deps.CarrierQueue.Submit(carrierbridge.Job{
		ID:      req.JobID,
		Command: cmd,
		Carrier: req.Carrier,
		Run: func(jobCtx context.Context) (string, error) {
			_, cErr := provider.DailyClosing(jobCtx, req)
			return "", cErr //nolint:wrapcheck // carrier error surfaces directly in event telemetry
		},
	})
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"job_id":      req.JobID,
		jsonKeyStatus: carrierbridge.EventStatusQueued,
	})
}

func (s *Server) handleDownloadCarrierPDF(w http.ResponseWriter, r *http.Request) {
	if s.deps.SOAPAdapter == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "carrier pdf root is not configured")
		return
	}
	pdfBytes, err := s.deps.SOAPAdapter.ReadPDF(r.URL.Query().Get("path"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writePDF(w, "carrier-label.pdf", pdfBytes)
}
