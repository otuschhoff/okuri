package web

import (
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/internal/textutil"
	v2 "github.com/otuschhoff/okuri/v2"
)

func (s *Server) registerArchiveRoutes(mux *http.ServeMux) {
	viewerRoutes := map[string]http.HandlerFunc{
		"GET /api/archive/summary":             s.handleArchiveSummary,
		"GET /api/archive/blobs":               s.handleListArchiveBlobs,
		"GET /api/archive/blobs/{id}/download": s.handleDownloadArchiveBlob,
		"GET /api/archive/closings":            s.handleListArchivedClosings,
	}
	for pattern, h := range viewerRoutes {
		mux.Handle(pattern, s.guard(auth.RoleViewer, h))
	}
	mux.Handle("GET /api/archive/verify", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleVerifyArchiveBlobs)))
}

func (s *Server) handleArchiveSummary(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSON(w, http.StatusOK, v2.ArchiveSummary{})
		return
	}
	sum, err := s.deps.V2Store.GetArchiveSummary(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleListArchiveBlobs(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	q := r.URL.Query()
	if rawCID := strings.TrimSpace(q.Get("consignment_id")); rawCID != "" {
		cid, err := strconv.ParseInt(rawCID, 10, 64)
		if err != nil || cid <= 0 {
			writeJSONError(w, http.StatusBadRequest, "invalid consignment_id")
			return
		}
		blobs, err := s.deps.V2Store.ListConsignmentVoucherBlobs(r.Context(), cid)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.deps.V2Store.EnrichVoucherBlobs(r.Context(), blobs))
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	blobs, err := s.deps.V2Store.ListVoucherBlobs(r.Context(), q.Get("entity_type"), q.Get("entity_id"), limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.deps.V2Store.EnrichVoucherBlobs(r.Context(), blobs))
}

func (s *Server) handleDownloadArchiveBlob(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || s.deps.BlobStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "WORM blob store is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid blob id")
		return
	}
	meta, err := s.deps.V2Store.GetVoucherBlobByID(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	meta = s.deps.V2Store.EnrichVoucherBlob(r.Context(), meta)
	payload, err := s.deps.BlobStore.Read(meta.RelPath, meta.SHA256)
	if err != nil {
		if errors.Is(err, v2.ErrBlobIntegrity) {
			writeJSONError(w, http.StatusInternalServerError, "WORM blob SHA-256 integrity mismatch")
			return
		}
		writeJSONError(w, http.StatusNotFound, "archived blob file not found")
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       ident.Role.String(),
			Action:     "archive.download_blob",
			Resource:   meta.EntityType,
			ResourceID: meta.EntityID,
			Outcome:    audit.OutcomeSuccess,
			Detail:     meta.FileName,
		})
	}

	downloadName := meta.DisplayName
	if downloadName == "" {
		downloadName = meta.FileName
	}
	safeName := strings.ReplaceAll(textutil.SingleLineUTF8(downloadName, maxPDFFilenameRunes), `"`, "")
	if safeName == "" {
		safeName = "archive-document.bin"
	}
	ext := strings.ToLower(filepath.Ext(safeName))
	contentType := "application/octet-stream"
	disposition := "attachment"
	switch ext {
	case ".pdf":
		contentType = "application/pdf"
		disposition = "inline"
	case ".xml":
		contentType = "application/xml; charset=utf-8"
	case ".txt", ".dat", ".csv":
		contentType = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Content-SHA256", meta.SHA256)
	w.Header().Set("Content-Disposition", disposition+`; filename="`+safeName+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func (s *Server) handleListArchivedClosings(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	searchQ := q.Get("q")
	list, err := s.deps.V2Store.ListArchivedClosings(r.Context(), searchQ, limit, offset)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if total, filtered, cErr := s.deps.V2Store.CountArchivedClosings(r.Context(), searchQ); cErr == nil {
		w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
		w.Header().Set("X-Filtered-Count", strconv.FormatInt(filtered, 10))
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleVerifyArchiveBlobs(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || s.deps.BlobStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "WORM blob store is not configured")
		return
	}
	rep, err := s.deps.V2Store.VerifyAllBlobs(r.Context(), s.deps.BlobStore)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
