package web

import (
	"net/http"
	"strconv"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/reports"
)

func (s *Server) registerPrefCalcRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/prefcalc/parts", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleCreatePrefPart)))
	mux.Handle("GET /api/prefcalc/parts/{id}", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetPrefPart)))
	mux.Handle("POST /api/prefcalc/bom", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleCreateBOMLine)))
	mux.Handle("GET /api/prefcalc/parts/{id}/rollup", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetBOMRollup)))
	mux.Handle("GET /api/prefcalc/parts/{id}/rollup.xlsx", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleExportBOMRollupXLSX)))
	mux.Handle("GET /api/prefcalc/parts/{id}/rollup.pdf", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleExportBOMRollupPDF)))
}

func (s *Server) handleCreatePrefPart(w http.ResponseWriter, r *http.Request) {
	var pp domain.PrefPart
	if err := s.decodeJSON(w, r, &pp); err != nil {
		writeDomainError(w, err)
		return
	}
	created, err := s.deps.PrefCalcStore.CreatePrefPart(r.Context(), nil, pp, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetPrefPart(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid part id")
		return
	}
	pp, err := s.deps.PrefCalcStore.GetPrefPart(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pp)
}

func (s *Server) handleCreateBOMLine(w http.ResponseWriter, r *http.Request) {
	var bl domain.BOMLine
	if err := s.decodeJSON(w, r, &bl); err != nil {
		writeDomainError(w, err)
		return
	}
	created, err := s.deps.PrefCalcStore.CreateBOMLine(r.Context(), nil, bl, actorFromRequest(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetBOMRollup(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid part id")
		return
	}
	rollup, err := s.deps.PrefCalcEngine.ComputeRollup(r.Context(), id, r.URL.Query().Get("company"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if wantsTblx(r) {
		writeJSON(w, http.StatusOK, buildBOMRollupTable(rollup))
		return
	}
	writeJSON(w, http.StatusOK, rollup)
}

func (s *Server) handleExportBOMRollupXLSX(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid part id")
		return
	}
	company := r.URL.Query().Get("company")
	rollup, err := s.deps.PrefCalcEngine.ComputeRollup(r.Context(), id, company)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	lines, err := s.deps.PrefCalcStore.ListBOMLines(r.Context(), id, company)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="bom-rollup.xlsx"`)
	if expErr := reports.ExportBOMRollupXLSX(r.Context(), rollup, lines, w); expErr != nil {
		s.deps.Logger.ErrorContext(r.Context(), "export bom xlsx failed", "error", expErr.Error())
	}
}

func (s *Server) handleExportBOMRollupPDF(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid part id")
		return
	}
	rollup, err := s.deps.PrefCalcEngine.ComputeRollup(r.Context(), id, r.URL.Query().Get("company"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	pdfBytes, err := s.deps.PDFRenderer.RenderBytes(r.Context(), reports.DocPrefCalcBOM, reports.BuildPrefCalcBOMPayload(rollup))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writePDF(w, "bom-rollup.pdf", pdfBytes)
}
