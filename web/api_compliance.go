package web

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/auth"
	v2 "github.com/otuschhoff/okuri/v2"
)

func (s *Server) registerComplianceRoutes(mux *http.ServeMux) {
	adminGet := map[string]http.HandlerFunc{
		"GET /api/audit/events":          s.handleListAuditEvents,
		"GET /api/audit/chain/verify":    s.handleVerifyAuditChain,
		"GET /api/audit/gobd-export.zip": s.handleGoBDExportZIP,
		"GET /api/gdpr/retention-report": s.handleGDPRRetentionReport,
	}
	for pattern, h := range adminGet {
		mux.Handle(pattern, s.guard(auth.RoleAdmin, h))
	}
	mux.Handle("POST /api/customers/{id}/anonymize", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleAnonymizeCustomer)))
}

func (s *Server) handleListAuditEvents(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || !s.deps.V2Store.Ready(r.Context()) {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := s.deps.V2Store.ListAuditEvents(r.Context(), limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleVerifyAuditChain(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "native audit ledger not configured")
		return
	}
	rep, err := s.deps.V2Store.VerifyAuditChain(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleGDPRRetentionReport(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "native store not configured")
		return
	}
	rep, err := s.deps.V2Store.GetRetentionReport(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleAnonymizeCustomer(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "native store not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid customer id")
		return
	}
	if err := s.deps.V2Store.AnonymizeCustomer(r.Context(), id); err != nil {
		if errors.Is(err, v2.ErrRetentionHold) {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       ident.Role.String(),
			Action:     "gdpr.anonymize_customer",
			Resource:   jsonKeyCustomer,
			ResourceID: strconv.FormatInt(id, 10),
			Outcome:    audit.OutcomeSuccess,
			Detail:     "GDPR Art. 17 anonymization completed",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{jsonKeyStatus: "anonymized", "id": id})
}

func (s *Server) handleGoBDExportZIP(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "native store not configured")
		return
	}
	payload, err := buildGoBDExportBundle(r.Context(), s.deps.V2Store)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       ident.Role.String(),
			Action:     "audit.gobd_z3_export",
			Resource:   "gobd_archive",
			ResourceID: time.Now().UTC().Format("20060102T150405Z"),
			Outcome:    audit.OutcomeSuccess,
			Detail:     fmt.Sprintf("%d bytes", len(payload)),
		})
	}
	filename := fmt.Sprintf("okuri-gobd-z3-%s.zip", time.Now().UTC().Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

type gobdTableSpec struct {
	name    string
	file    string
	headers []string
	query   string
}

func buildGoBDExportBundle(ctx context.Context, st *v2.Store) ([]byte, error) {
	const colCompanyCode = "company_code"
	tables := []gobdTableSpec{
		{
			name:    "consignments",
			file:    "consignments.csv",
			headers: []string{"id", colCompanyCode, "consignment_number", "consignment_date", "state", "destination_country", "recipient_name", "recipient_street", "recipient_postal_code", "recipient_city", "recipient_country", "customer_vat", "created_by", "created_at"},
			query:   `SELECT id, company_code, consignment_number, consignment_date, state, destination_country, recipient_name, recipient_street, recipient_postal_code, recipient_city, recipient_country, customer_vat, created_by, created_at FROM consignments ORDER BY id ASC`,
		},
		{
			name:    "document_items",
			file:    "document_items.csv",
			headers: []string{"id", colCompanyCode, "document_id", "item_number", "part_code", "description", "quantity", "unit"},
			query:   `SELECT id, company_code, document_id, item_number, part_code, description, quantity, unit FROM document_items ORDER BY id ASC`,
		},
		{
			name:    "customer_orders",
			file:    "customer_orders.csv",
			headers: []string{"id", "order_number", "source", "consignment_id", colCompanyCode, "order_date"},
			query:   `SELECT id, order_number, source, consignment_id, company_code, order_date FROM customer_orders ORDER BY id ASC`,
		},
		{
			name:    "audit_events",
			file:    "audit_events.csv",
			headers: []string{"id", "timestamp_utc", "actor", "role", "action", "resource", "resource_id", "outcome", "detail", "prev_hash", "entry_hash"},
			query:   `SELECT id, timestamp_utc, actor, role, action, resource, resource_id, outcome, detail, prev_hash, entry_hash FROM audit_events ORDER BY id ASC`,
		},
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var manifest strings.Builder
	var indexXML strings.Builder
	indexXML.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n<DataSet>\n  <Version>1.0</Version>\n  <DataSupplier><Name>okuri</Name></DataSupplier>\n  <Media>\n    <Name>GoBD Z3 Export</Name>\n")

	for _, tbl := range tables {
		csvBytes, err := exportSQLToCSV(ctx, st, tbl.headers, tbl.query)
		if err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("export %s: %w", tbl.name, err)
		}
		if err := writeZIPFile(zw, tbl.file, csvBytes, &manifest); err != nil {
			_ = zw.Close()
			return nil, err
		}
		fmt.Fprintf(&indexXML, "    <Table><URL>%s</URL><Name>%s</Name><UTF8/><VariableLength><ColumnDelimiter>,</ColumnDelimiter><TextEncapsulator>&quot;</TextEncapsulator></VariableLength></Table>\n", tbl.file, tbl.name)
	}

	indexXML.WriteString("  </Media>\n</DataSet>\n")
	if err := writeZIPFile(zw, "index.xml", []byte(indexXML.String()), &manifest); err != nil {
		_ = zw.Close()
		return nil, err
	}
	fw, err := zw.Create("SHA256SUMS.txt")
	if err != nil {
		_ = zw.Close()
		return nil, fmt.Errorf("create manifest: %w", err)
	}
	if _, err := fw.Write([]byte(manifest.String())); err != nil {
		_ = zw.Close()
		return nil, fmt.Errorf("write manifest: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("close gobd zip: %w", err)
	}
	return buf.Bytes(), nil
}

func writeZIPFile(zw *zip.Writer, name string, data []byte, manifest *strings.Builder) error {
	fw, err := zw.Create(name)
	if err != nil {
		return fmt.Errorf("create zip entry %q: %w", name, err)
	}
	if _, err := fw.Write(data); err != nil {
		return fmt.Errorf("write zip entry %q: %w", name, err)
	}
	sum := sha256.Sum256(data)
	fmt.Fprintf(manifest, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	return nil
}

func exportSQLToCSV(ctx context.Context, st *v2.Store, headers []string, query string) ([]byte, error) {
	rows, err := st.QueryRaw(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query csv source: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out bytes.Buffer
	cw := csv.NewWriter(&out)
	if err := cw.Write(headers); err != nil {
		return nil, fmt.Errorf("write csv header: %w", err)
	}

	colCount := len(headers)
	raw := make([]any, colCount)
	ptrs := make([]any, colCount)
	rec := make([]string, colCount)
	for i := range colCount {
		ptrs[i] = &raw[i]
	}

	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, fmt.Errorf("scan csv row: %w", err)
		}
		for i, v := range raw {
			rec[i] = neutralizeCSVCell(v)
		}
		if err := cw.Write(rec); err != nil {
			return nil, fmt.Errorf("write csv row: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate csv rows: %w", err)
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return nil, fmt.Errorf("flush csv: %w", err)
	}
	return out.Bytes(), nil
}

func neutralizeCSVCell(v any) string {
	var s string
	switch t := v.(type) {
	case nil:
		return ""
	case []byte:
		s = string(t)
	default:
		s = fmt.Sprint(t)
	}
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-' || s[0] == '@' || s[0] == '\t' || s[0] == '\r') {
		return "'" + s
	}
	return s
}
