package web

import (
	"net/http"
	"strings"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/migrate"
)

func (s *Server) registerMigrateRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/migrate/init", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleMigrateInit)))
	mux.Handle("POST /api/migrate/sync", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleMigrateSync)))
	mux.Handle("GET /api/migrate/verify", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleMigrateVerify)))
	mux.Handle("POST /api/migrate/cutover", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleMigrateCutover)))
	mux.Handle("POST /api/migrate/backup", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleMigrateBackup)))
	mux.Handle("GET /api/migrate/archive/{table}", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleMigrateArchiveCSV)))
	mux.Handle("GET /api/jobs", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleListJobs)))
	mux.Handle("POST /api/jobs/{name}/run", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleRunJobNow)))
}

func (s *Server) handleMigrateInit(w http.ResponseWriter, r *http.Request) {
	if s.deps.Syncer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "migration syncer is not configured")
		return
	}
	tables, err := s.deps.Syncer.Init(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tables_initialized": len(tables),
	})
}

func (s *Server) handleMigrateSync(w http.ResponseWriter, r *http.Request) {
	if s.deps.Syncer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "migration syncer is not configured")
		return
	}
	results, err := s.deps.Syncer.SyncAll(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, results)
}

func (s *Server) handleMigrateVerify(w http.ResponseWriter, r *http.Request) {
	if s.deps.Syncer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "migration syncer is not configured")
		return
	}
	tables, err := migrate.IntrospectSchema(r.Context(), s.deps.Syncer.Source())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	report, err := migrate.VerifyAll(r.Context(), s.deps.Syncer.Source(), s.deps.Syncer.Target(), tables)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if wantsTblx(r) {
		writeJSON(w, http.StatusOK, buildVerifyReportTable(report))
		return
	}
	writeJSON(w, http.StatusOK, report)
}

type cutoverRequest struct {
	BackupPath string `json:"backup_path"`
}

func (s *Server) handleMigrateCutover(w http.ResponseWriter, r *http.Request) {
	if s.deps.Syncer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "migration syncer is not configured")
		return
	}
	var req cutoverRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	res, err := migrate.Cutover(r.Context(), s.deps.Syncer, migrate.CutoverOptions{
		BackupPath: req.BackupPath,
		Drain:      s,
	})
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type backupRequest struct {
	DestPath string `json:"dest_path"`
}

func (s *Server) handleMigrateBackup(w http.ResponseWriter, r *http.Request) {
	var req backupRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	target := s.deps.DB
	if s.deps.Syncer != nil {
		target = s.deps.Syncer.Target()
	}
	if err := db.HotBackup(r.Context(), target, req.DestPath); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"backup_path": req.DestPath})
}

func (s *Server) handleMigrateArchiveCSV(w http.ResponseWriter, r *http.Request) {
	table := strings.TrimSuffix(strings.TrimSpace(r.PathValue("table")), ".csv")
	target := s.deps.DB
	if s.deps.Syncer != nil {
		target = s.deps.Syncer.Target()
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="archive.csv"`)
	if err := migrate.ExportTableCSV(r.Context(), target, table, w); err != nil {
		writeDomainError(w, err)
	}
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	if s.deps.Scheduler == nil {
		if wantsTblx(r) {
			writeJSON(w, http.StatusOK, buildJobsTable(nil))
			return
		}
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	statuses := s.deps.Scheduler.Status()
	if wantsTblx(r) {
		writeJSON(w, http.StatusOK, buildJobsTable(statuses))
		return
	}
	writeJSON(w, http.StatusOK, statuses)
}

func (s *Server) handleRunJobNow(w http.ResponseWriter, r *http.Request) {
	if s.deps.Scheduler == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "job scheduler is not configured")
		return
	}
	if err := s.deps.Scheduler.RunNow(r.Context(), r.PathValue("name")); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{jsonKeyStatus: "ok"})
}
