package v2

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/domain"
)

const (
	maxGunzipBytes     = 64 << 20 // 64 MiB decompression bomb guard (G110)
	defaultBlobListMax = 200
	closingBatchLogMod = 500
	gzipMagicByte0     = 0x1f
	gzipMagicByte1     = 0x8b
	refCompanyNumParts = 2

	closingDocTypeWorkItem  = 1
	closingDocTypeShipments = 2
	closingDocTypeEDI       = 4
	closingDocTypeManifest  = 8

	carrierDHL   = "DHL"
	carrierFedEx = "FedEx"
	carrierUPS   = "UPS"
)

// ArchivedShipment holds historical carrier shipment metadata imported from a legacy shipping archive.
type ArchivedShipment struct {
	ID               int64   `json:"id"`
	ExternalID       string  `json:"external_id"`
	ShipmentDate     string  `json:"shipment_date"`
	Mandant          string  `json:"mandant"`
	Carrier          string  `json:"carrier"`
	Reference1       string  `json:"reference_1"`
	Reference2       string  `json:"reference_2"`
	TrackingID       string  `json:"tracking_id"`
	RecipientName    string  `json:"recipient_name"`
	RecipientStreet  string  `json:"recipient_street"`
	RecipientPostal  string  `json:"recipient_postal_code"`
	RecipientCity    string  `json:"recipient_city"`
	RecipientCountry string  `json:"recipient_country"`
	GrossWeightKG    float64 `json:"gross_weight_kg"`
	ClosingID        string  `json:"closing_id"`
	ConsignmentID    int64   `json:"consignment_id"`
	ImportedAt       string  `json:"imported_at"`
}

// ArchivedPackage holds package-level archival metadata linked to an [ArchivedShipment].
type ArchivedPackage struct {
	ID                 int64   `json:"id"`
	ExternalID         string  `json:"external_id"`
	ShipmentExternalID string  `json:"shipment_external_id"`
	TrackingID         string  `json:"tracking_id"`
	AirwayBillID       string  `json:"airway_bill_id"`
	WeightKG           float64 `json:"weight_kg"`
	DocumentCount      int     `json:"document_count"`
}

// ArchivedClosing summarizes one daily carrier end-of-day handover run and its archived manifests.
type ArchivedClosing struct {
	ClosingID     string `json:"closing_id"`
	ClosingDate   string `json:"closing_date"`
	Carrier       string `json:"carrier"`
	Mandant       string `json:"mandant"`
	ShipmentCount int    `json:"shipment_count"`
	DocumentCount int    `json:"document_count"`
}

// ArchiveSummary summarizes historical shipping proofs preserved in okuri's WORM blob store.
type ArchiveSummary struct {
	Shipments       int64 `json:"shipments"`
	Packages        int64 `json:"packages"`
	Closings        int64 `json:"closings"`
	CarrierLabels   int64 `json:"carrier_labels"`
	ClosingDocs     int64 `json:"closing_docs"`
	TotalBlobs      int64 `json:"total_blobs"`
	TotalBlobBytes  int64 `json:"total_blob_bytes"`
	LinkedShipments int64 `json:"linked_shipments"`
}

// ArchiveImportReport summarizes the outcome of one idempotent historical archive import run.
type ArchiveImportReport struct {
	ShipmentsImported   int64  `json:"shipments_imported"`
	ShipmentsLinked     int64  `json:"shipments_linked"`
	PackagesImported    int64  `json:"packages_imported"`
	LabelBlobsStored    int64  `json:"label_blobs_stored"`
	LabelBlobsSkipped   int64  `json:"label_blobs_skipped"`
	ClosingsImported    int64  `json:"closings_imported"`
	ClosingBlobsStored  int64  `json:"closing_blobs_stored"`
	ClosingBlobsSkipped int64  `json:"closing_blobs_skipped"`
	TotalBytesWritten   int64  `json:"total_bytes_written"`
	CompletedAt         string `json:"completed_at"`
}

// BlobVerifyReport summarizes SHA-256 verification across every indexed WORM blob on disk.
type BlobVerifyReport struct {
	Valid       bool     `json:"valid"`
	Checked     int64    `json:"checked"`
	UniqueFiles int64    `json:"unique_files"`
	Failures    []string `json:"failures,omitempty"`
	VerifiedAt  string   `json:"verified_at"`
}

// GetArchiveSummary returns aggregate counts across archived shipments, closings, and WORM blobs.
func (s *Store) GetArchiveSummary(ctx context.Context) (ArchiveSummary, error) {
	var out ArchiveSummary
	r := s.h.Reader()
	_ = r.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN consignment_id > 0 THEN 1 ELSE 0 END), 0) FROM archived_shipments`).
		Scan(&out.Shipments, &out.LinkedShipments)
	_ = r.QueryRowContext(ctx, `SELECT COUNT(*) FROM archived_packages`).Scan(&out.Packages)
	_ = r.QueryRowContext(ctx, `SELECT COUNT(*) FROM archived_closings`).Scan(&out.Closings)
	_ = r.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN entity_type IN ('tracking', 'package') THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN entity_type = 'closing' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(size_bytes), 0)
		FROM voucher_blobs`).Scan(&out.TotalBlobs, &out.CarrierLabels, &out.ClosingDocs, &out.TotalBlobBytes)
	return out, nil
}

// GetVoucherBlobByID retrieves a single immutable voucher_blobs index record by ID.
func (s *Store) GetVoucherBlobByID(ctx context.Context, id int64) (VoucherBlob, error) {
	if id <= 0 {
		return VoucherBlob{}, fmt.Errorf("%w: invalid blob id", domain.ErrValidation)
	}
	var b VoucherBlob
	err := s.h.Reader().QueryRowContext(ctx, `
		SELECT id, sha256, entity_type, entity_id, doc_type, file_name, rel_path, size_bytes, created_at
		FROM voucher_blobs WHERE id = ?1`, id).
		Scan(&b.ID, &b.SHA256, &b.EntityType, &b.EntityID, &b.DocType, &b.FileName, &b.RelPath, &b.SizeBytes, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return VoucherBlob{}, fmt.Errorf("%w: voucher blob %d", domain.ErrNotFound, id)
	}
	if err != nil {
		return VoucherBlob{}, fmt.Errorf("get voucher blob %d: %w", id, err)
	}
	return b, nil
}

// ListVoucherBlobs lists immutable voucher blobs optionally filtered by entity_type and entity_id.
func (s *Store) ListVoucherBlobs(ctx context.Context, entityType, entityID string, limit int) ([]VoucherBlob, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultBlobListMax
	}
	var where []string
	var args []any
	if et := strings.TrimSpace(entityType); et != "" {
		where = append(where, "entity_type = ?")
		args = append(args, et)
	}
	if eid := strings.TrimSpace(entityID); eid != "" {
		where = append(where, "LOWER(entity_id) = LOWER(?)")
		args = append(args, eid)
	}
	q := `SELECT id, sha256, entity_type, entity_id, doc_type, file_name, rel_path, size_bytes, created_at FROM voucher_blobs`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	return s.scanVoucherBlobs(ctx, q, args...)
}

// ListConsignmentVoucherBlobs finds all carrier and closing WORM blobs associated with a consignment
// (excluding self-produced generated_* PDFs, which are returned via [Store.ListGeneratedConsignmentPDFs]).
func (s *Store) ListConsignmentVoucherBlobs(ctx context.Context, consignmentID int64) ([]VoucherBlob, error) {
	if consignmentID <= 0 {
		return []VoucherBlob{}, nil
	}
	q := `
		SELECT DISTINCT vb.id, vb.sha256, vb.entity_type, vb.entity_id, vb.doc_type,
		       vb.file_name, vb.rel_path, vb.size_bytes, vb.created_at
		FROM voucher_blobs vb
		WHERE (vb.entity_type = 'consignment' AND vb.entity_id = ?1 AND vb.doc_type NOT LIKE 'generated_%')
		   OR (vb.entity_type = 'tracking' AND LOWER(vb.entity_id) IN (
				SELECT LOWER(pl.tracking_number)
				FROM packing_labels pl
				JOIN packing_units pu ON pu.legacy_guid = pl.packing_guid
				JOIN consignments c ON c.legacy_guid = pu.owner_guid
				WHERE c.id = ?2 AND pl.tracking_number != ''
				UNION
				SELECT LOWER(a.tracking_id)
				FROM archived_shipments a
				WHERE a.consignment_id = ?2 AND a.tracking_id != ''
		   ))
		   OR (vb.entity_type = 'package' AND UPPER(vb.entity_id) IN (
				SELECT UPPER(ap.external_id)
				FROM archived_packages ap
				JOIN archived_shipments a ON a.external_id = ap.shipment_external_id
				WHERE a.consignment_id = ?2
		   ))
		   OR (vb.entity_type = 'closing' AND LOWER(vb.entity_id) IN (
				SELECT LOWER(a.closing_id)
				FROM archived_shipments a
				WHERE a.consignment_id = ?2 AND a.closing_id != ''
		   ))
		ORDER BY vb.entity_type DESC, vb.id DESC
		LIMIT 100`
	return s.scanVoucherBlobs(ctx, q, strconv.FormatInt(consignmentID, 10), consignmentID)
}

// GetLatestVoucherBlob returns the newest immutable voucher_blobs row matching (entityType, entityID, docType).
func (s *Store) GetLatestVoucherBlob(ctx context.Context, entityType, entityID, docType string) (VoucherBlob, bool, error) {
	var b VoucherBlob
	err := s.h.Reader().QueryRowContext(ctx, `
		SELECT id, sha256, entity_type, entity_id, doc_type, file_name, rel_path, size_bytes, created_at
		FROM voucher_blobs
		WHERE entity_type = ?1 AND LOWER(entity_id) = LOWER(?2) AND doc_type = ?3
		ORDER BY id DESC LIMIT 1`,
		strings.TrimSpace(entityType), strings.TrimSpace(entityID), strings.TrimSpace(docType),
	).Scan(&b.ID, &b.SHA256, &b.EntityType, &b.EntityID, &b.DocType, &b.FileName, &b.RelPath, &b.SizeBytes, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return VoucherBlob{}, false, nil
	}
	if err != nil {
		return VoucherBlob{}, false, fmt.Errorf("get latest voucher blob: %w", err)
	}
	return b, true, nil
}

// ListGeneratedConsignmentPDFs returns the latest stored self-produced PDF blob per docType
// (keyed by "delivery_note", "packing_list", "commercial_invoice", "consignment_manifest").
func (s *Store) ListGeneratedConsignmentPDFs(ctx context.Context, consignmentID int64) (map[string]VoucherBlob, error) {
	out := make(map[string]VoucherBlob)
	if consignmentID <= 0 {
		return out, nil
	}
	blobs, err := s.scanVoucherBlobs(ctx, `
		SELECT id, sha256, entity_type, entity_id, doc_type, file_name, rel_path, size_bytes, created_at
		FROM voucher_blobs
		WHERE entity_type = 'consignment' AND entity_id = ?1 AND doc_type LIKE 'generated_%'
		ORDER BY id DESC`,
		strconv.FormatInt(consignmentID, 10),
	)
	if err != nil {
		return nil, err
	}
	for _, b := range blobs {
		key := strings.TrimPrefix(b.DocType, "generated_")
		if _, exists := out[key]; !exists {
			out[key] = b
		}
	}
	return out, nil
}

func (s *Store) scanVoucherBlobs(ctx context.Context, query string, args ...any) ([]VoucherBlob, error) {
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query voucher_blobs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]VoucherBlob, 0)
	for rows.Next() {
		var b VoucherBlob
		if sErr := rows.Scan(&b.ID, &b.SHA256, &b.EntityType, &b.EntityID, &b.DocType, &b.FileName, &b.RelPath, &b.SizeBytes, &b.CreatedAt); sErr != nil {
			return nil, fmt.Errorf("scan voucher_blob: %w", sErr)
		}
		out = append(out, b)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate voucher_blobs: %w", rErr)
	}
	return out, nil
}

// ListArchivedClosings returns paginated daily carrier closing runs with optional search.
func (s *Store) ListArchivedClosings(ctx context.Context, search string, limit, offset int) ([]ArchivedClosing, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultBlobListMax
	}
	if offset < 0 {
		offset = 0
	}
	var args []any
	q := `SELECT closing_id, closing_date, carrier, mandant, shipment_count, document_count FROM archived_closings`
	if pat := strings.TrimSpace(search); pat != "" {
		like := "%" + pat + "%"
		q += ` WHERE closing_id LIKE ? OR closing_date LIKE ? OR carrier LIKE ? OR mandant LIKE ?`
		args = append(args, like, like, like, like)
	}
	q += ` ORDER BY closing_date DESC, closing_id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := s.h.Reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list archived_closings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]ArchivedClosing, 0)
	for rows.Next() {
		var c ArchivedClosing
		if sErr := rows.Scan(&c.ClosingID, &c.ClosingDate, &c.Carrier, &c.Mandant, &c.ShipmentCount, &c.DocumentCount); sErr != nil {
			return nil, fmt.Errorf("scan archived_closing: %w", sErr)
		}
		out = append(out, c)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate archived_closings: %w", rErr)
	}
	return out, nil
}

// CountArchivedClosings returns (total, filtered) counts of archived_closings.
func (s *Store) CountArchivedClosings(ctx context.Context, search string) (int64, int64, error) {
	var total int64
	if err := s.h.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM archived_closings`).Scan(&total); err != nil {
		return 0, 0, fmt.Errorf("count archived_closings: %w", err)
	}
	pat := strings.TrimSpace(search)
	if pat == "" {
		return total, total, nil
	}
	like := "%" + pat + "%"
	var filtered int64
	if err := s.h.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM archived_closings WHERE closing_id LIKE ? OR closing_date LIKE ? OR carrier LIKE ? OR mandant LIKE ?`,
		like, like, like, like,
	).Scan(&filtered); err != nil {
		return 0, 0, fmt.Errorf("count filtered archived_closings: %w", err)
	}
	return total, filtered, nil
}

// VerifyAllBlobs verifies every indexed WORM blob in voucher_blobs against its file on disk.
func (s *Store) VerifyAllBlobs(ctx context.Context, blobs *BlobStore) (BlobVerifyReport, error) {
	rep := BlobVerifyReport{
		Valid:      true,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if blobs == nil {
		return rep, errors.New("blob store is not configured")
	}
	rows, err := s.h.Reader().QueryContext(ctx, `SELECT id, sha256, rel_path FROM voucher_blobs ORDER BY id ASC`)
	if err != nil {
		return rep, fmt.Errorf("query voucher_blobs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	checkedPaths := make(map[string]bool)
	for rows.Next() {
		var id int64
		var sha, relPath string
		if sErr := rows.Scan(&id, &sha, &relPath); sErr != nil {
			return rep, fmt.Errorf("scan voucher_blob: %w", sErr)
		}
		rep.Checked++
		if ok, seen := checkedPaths[relPath]; seen {
			if !ok {
				rep.Valid = false
				rep.Failures = append(rep.Failures, fmt.Sprintf("blob %d (%s): hash mismatch", id, relPath))
			}
			continue
		}
		rep.UniqueFiles++
		ok, vErr := blobs.Verify(relPath, sha)
		if vErr != nil || !ok {
			checkedPaths[relPath] = false
			rep.Valid = false
			reason := "sha256 mismatch"
			if vErr != nil {
				reason = vErr.Error()
			}
			rep.Failures = append(rep.Failures, fmt.Sprintf("blob %d (%s): %s", id, relPath, reason))
		} else {
			checkedPaths[relPath] = true
		}
	}
	if rErr := rows.Err(); rErr != nil {
		return rep, fmt.Errorf("iterate voucher_blobs: %w", rErr)
	}
	return rep, nil
}

// ResolveConsignmentIDForArchive links an archived shipment back to a native okuri consignment
// by matching tracking number first, then "<company> <number>" or "<number>" in reference_1.
func (s *Store) ResolveConsignmentIDForArchive(ctx context.Context, trackingID, reference1 string) int64 {
	if cid := s.findConsignmentByTracking(ctx, trackingID); cid > 0 {
		return cid
	}
	return s.findConsignmentByReference(ctx, reference1)
}

func (s *Store) findConsignmentByTracking(ctx context.Context, trackingID string) int64 {
	tid := strings.TrimSpace(trackingID)
	if tid == "" {
		return 0
	}
	var cid int64
	if err := s.h.Reader().QueryRowContext(ctx, `
		SELECT c.id FROM consignments c
		JOIN packing_units pu ON pu.owner_guid = c.legacy_guid
		JOIN packing_labels pl ON pl.packing_guid = pu.legacy_guid
		WHERE LOWER(pl.tracking_number) = LOWER(?1)
		ORDER BY c.id DESC LIMIT 1`, tid).Scan(&cid); err == nil && cid > 0 {
		return cid
	}
	return 0
}

func (s *Store) findConsignmentByReference(ctx context.Context, reference1 string) int64 {
	fields := strings.Fields(strings.TrimSpace(reference1))
	var cid int64
	switch len(fields) {
	case refCompanyNumParts:
		num, err := strconv.Atoi(fields[1])
		if err != nil || num <= 0 {
			return 0
		}
		_ = s.h.Reader().QueryRowContext(ctx,
			`SELECT id FROM consignments WHERE company_code = ?1 AND consignment_number = ?2 ORDER BY id DESC LIMIT 1`,
			fields[0], num,
		).Scan(&cid)
	case 1:
		num, err := strconv.Atoi(fields[0])
		if err != nil || num <= 0 {
			return 0
		}
		_ = s.h.Reader().QueryRowContext(ctx,
			`SELECT id FROM consignments WHERE consignment_number = ?1 ORDER BY id DESC LIMIT 1`,
			num,
		).Scan(&cid)
	}
	return cid
}

// ArchiveTableNames configures the SQL table names read by [ImportCarrierArchiveFromSQL].
// Every table identifier is strictly validated as ASCII alphanumeric/underscore before use.
type ArchiveTableNames struct {
	Shipments   string
	Packages    string
	Documents   string
	Closings    string
	ClosingDocs string
}

func normalizeArchiveTableNames(in ArchiveTableNames) (ArchiveTableNames, error) {
	out := ArchiveTableNames{
		Shipments:   strings.TrimSpace(in.Shipments),
		Packages:    strings.TrimSpace(in.Packages),
		Documents:   strings.TrimSpace(in.Documents),
		Closings:    strings.TrimSpace(in.Closings),
		ClosingDocs: strings.TrimSpace(in.ClosingDocs),
	}
	if out.Shipments == "" {
		out.Shipments = "Archive_Shipment"
	}
	if out.Packages == "" {
		out.Packages = "Archive_Package"
	}
	if out.Documents == "" {
		out.Documents = "Archive_Document"
	}
	if out.Closings == "" {
		out.Closings = "ShipmentClosing"
	}
	if out.ClosingDocs == "" {
		out.ClosingDocs = "ShipmentClosingDocument"
	}
	for _, tbl := range []string{out.Shipments, out.Packages, out.Documents, out.Closings, out.ClosingDocs} {
		if !isSafeSQLIdent(tbl) {
			return ArchiveTableNames{}, fmt.Errorf("invalid archive SQL table identifier %q", tbl)
		}
	}
	return out, nil
}

func isSafeSQLIdent(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// ImportCarrierArchiveFromSQL performs a one-time, idempotent import of historical carrier
// shipments, packages, base64-encoded PDF labels, and gzipped end-of-day handover manifests
// from a legacy SQL carrier-archive database into okuri's native SQLite store and WORM BlobStore.
func ImportCarrierArchiveFromSQL(
	ctx context.Context,
	src *sql.DB,
	dst *Store,
	blobs *BlobStore,
	tables ArchiveTableNames,
	logger *slog.Logger,
) (ArchiveImportReport, error) {
	if src == nil || dst == nil || blobs == nil {
		return ArchiveImportReport{}, errors.New("archive import requires source db, native store, and blob store")
	}
	tbls, err := normalizeArchiveTableNames(tables)
	if err != nil {
		return ArchiveImportReport{}, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	rep := ArchiveImportReport{}

	shipTrackByID, err := importArchiveShipments(ctx, src, dst, tbls.Shipments, nowISO, &rep)
	if err != nil {
		return rep, err
	}
	pkgTrackByID, err := importArchivePackages(ctx, src, dst, tbls.Packages, shipTrackByID, &rep)
	if err != nil {
		return rep, err
	}
	if err := importArchiveLabelDocuments(ctx, src, blobs, tbls.Documents, pkgTrackByID, &rep); err != nil {
		return rep, err
	}
	if err := importArchiveClosings(ctx, src, dst, tbls.Closings, &rep); err != nil {
		return rep, err
	}
	if err := importArchiveClosingDocuments(ctx, src, blobs, tbls.ClosingDocs, &rep, logger); err != nil {
		return rep, err
	}
	if err := refreshClosingCounts(ctx, dst); err != nil {
		return rep, err
	}

	rep.CompletedAt = time.Now().UTC().Format(time.RFC3339)
	_, _ = dst.AppendAuditEvent(ctx, AuditLedgerEntry{
		TimestampUTC: time.Now().UTC().Format(time.RFC3339Nano),
		Actor:        "cli-archive-import",
		Role:         "admin",
		Action:       "archive.import_sql",
		Resource:     "voucher_blobs",
		ResourceID:   "carrier_archive",
		Outcome:      "success",
		Detail: fmt.Sprintf("shipments=%d linked=%d packages=%d labels=%d closings=%d closing_docs=%d bytes=%d",
			rep.ShipmentsImported, rep.ShipmentsLinked, rep.PackagesImported,
			rep.LabelBlobsStored, rep.ClosingsImported, rep.ClosingBlobsStored, rep.TotalBytesWritten),
	})
	return rep, nil
}

func importArchiveShipments(
	ctx context.Context,
	src *sql.DB,
	dst *Store,
	table string,
	nowISO string,
	rep *ArchiveImportReport,
) (map[string]string, error) {
	//nolint:gosec // G202: table is strictly validated by isSafeSQLIdent in normalizeArchiveTableNames.
	query := `
		SELECT
			CONVERT(varchar(36), Shipment_ID),
			ISNULL(CONVERT(varchar(19), Send_VersandDatum, 120), ''),
			ISNULL(Send_Mandant, ''),
			ISNULL(Frachtfuehrer, ''),
			ISNULL(Send_ReferenzNr_01, ''),
			ISNULL(Send_ReferenzNr_02, ''),
			ISNULL(Shipment_TrackingId, ''),
			ISNULL(Empf_Adr_01, ''),
			ISNULL(Empf_Strasse, ''),
			ISNULL(Empf_PLZ, ''),
			ISNULL(Empf_Ort, ''),
			ISNULL(Empf_Land_Kurz, ''),
			ISNULL(Send_GewichtGesamt, 0),
			ISNULL(CONVERT(varchar(36), Shipment_Closing_Id), '')
		FROM dbo.` + table
	rows, err := src.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query Archive_Shipment: %w", err)
	}
	defer func() { _ = rows.Close() }()

	shipTrack := make(map[string]string)
	w := dst.h.Writer()
	for rows.Next() {
		var a ArchivedShipment
		if sErr := rows.Scan(
			&a.ExternalID, &a.ShipmentDate, &a.Mandant, &a.Carrier,
			&a.Reference1, &a.Reference2, &a.TrackingID,
			&a.RecipientName, &a.RecipientStreet, &a.RecipientPostal,
			&a.RecipientCity, &a.RecipientCountry, &a.GrossWeightKG, &a.ClosingID,
		); sErr != nil {
			return nil, fmt.Errorf("scan Archive_Shipment: %w", sErr)
		}
		a.ExternalID = strings.ToUpper(strings.TrimSpace(a.ExternalID))
		a.ClosingID = strings.ToUpper(strings.TrimSpace(a.ClosingID))
		a.TrackingID = strings.TrimSpace(a.TrackingID)
		a.Reference1 = strings.TrimSpace(a.Reference1)
		a.Carrier = normalizeCarrierCode(a.Carrier)
		a.ConsignmentID = dst.ResolveConsignmentIDForArchive(ctx, a.TrackingID, a.Reference1)
		if a.TrackingID != "" {
			shipTrack[a.ExternalID] = a.TrackingID
		}
		if a.ConsignmentID > 0 {
			rep.ShipmentsLinked++
		}
		if _, eErr := w.ExecContext(ctx, `
			INSERT INTO archived_shipments (
				external_id, shipment_date, mandant, carrier, reference_1, reference_2,
				tracking_id, recipient_name, recipient_street, recipient_postal_code,
				recipient_city, recipient_country, gross_weight_kg, closing_id, consignment_id, imported_at
			) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16)
			ON CONFLICT(external_id) DO UPDATE SET
				consignment_id = CASE WHEN excluded.consignment_id > 0 THEN excluded.consignment_id ELSE archived_shipments.consignment_id END`,
			a.ExternalID, a.ShipmentDate, strings.TrimSpace(a.Mandant), a.Carrier,
			a.Reference1, strings.TrimSpace(a.Reference2), a.TrackingID,
			strings.TrimSpace(a.RecipientName), strings.TrimSpace(a.RecipientStreet),
			strings.TrimSpace(a.RecipientPostal), strings.TrimSpace(a.RecipientCity),
			strings.TrimSpace(a.RecipientCountry), a.GrossWeightKG, a.ClosingID,
			a.ConsignmentID, nowISO,
		); eErr != nil {
			return nil, fmt.Errorf("upsert archived_shipment %s: %w", a.ExternalID, eErr)
		}
		rep.ShipmentsImported++
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate Archive_Shipment: %w", rErr)
	}
	return shipTrack, nil
}

func importArchivePackages(
	ctx context.Context,
	src *sql.DB,
	dst *Store,
	table string,
	shipTrack map[string]string,
	rep *ArchiveImportReport,
) (map[string]string, error) {
	//nolint:gosec // G202: table is strictly validated by isSafeSQLIdent in normalizeArchiveTableNames.
	query := `
		SELECT
			CONVERT(varchar(36), Package_ID),
			CONVERT(varchar(36), Shipment_ID),
			ISNULL(Package_TrackingId, ''),
			ISNULL(Send_AirwayBill_ID, ''),
			ISNULL(Send_Gewichteinzel, 0),
			ISNULL(Document_Count, 0)
		FROM dbo.` + table
	rows, err := src.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query Archive_Package: %w", err)
	}
	defer func() { _ = rows.Close() }()

	pkgTrack := make(map[string]string)
	w := dst.h.Writer()
	for rows.Next() {
		var p ArchivedPackage
		if sErr := rows.Scan(&p.ExternalID, &p.ShipmentExternalID, &p.TrackingID, &p.AirwayBillID, &p.WeightKG, &p.DocumentCount); sErr != nil {
			return nil, fmt.Errorf("scan Archive_Package: %w", sErr)
		}
		p.ExternalID = strings.ToUpper(strings.TrimSpace(p.ExternalID))
		p.ShipmentExternalID = strings.ToUpper(strings.TrimSpace(p.ShipmentExternalID))
		p.TrackingID = strings.TrimSpace(p.TrackingID)
		p.AirwayBillID = strings.TrimSpace(p.AirwayBillID)
		trackKey := p.TrackingID
		if trackKey == "" {
			trackKey = p.AirwayBillID
		}
		if trackKey == "" {
			trackKey = shipTrack[p.ShipmentExternalID]
		}
		if trackKey != "" {
			pkgTrack[p.ExternalID] = trackKey
		}
		if _, eErr := w.ExecContext(ctx, `
			INSERT OR IGNORE INTO archived_packages
				(external_id, shipment_external_id, tracking_id, airway_bill_id, weight_kg, document_count)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6)`,
			p.ExternalID, p.ShipmentExternalID, trackKey, p.AirwayBillID, p.WeightKG, p.DocumentCount,
		); eErr != nil {
			return nil, fmt.Errorf("insert archived_package %s: %w", p.ExternalID, eErr)
		}
		rep.PackagesImported++
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate Archive_Package: %w", rErr)
	}
	return pkgTrack, nil
}

func importArchiveLabelDocuments(
	ctx context.Context,
	src *sql.DB,
	blobs *BlobStore,
	table string,
	pkgTrack map[string]string,
	rep *ArchiveImportReport,
) error {
	//nolint:gosec // G202: table is strictly validated by isSafeSQLIdent in normalizeArchiveTableNames.
	query := `
		SELECT
			CONVERT(varchar(36), Document_Id),
			CONVERT(varchar(36), Package_Id),
			ISNULL(Name, ''),
			ISNULL(Mimetype, ''),
			ISNULL(FileName, ''),
			ISNULL(Content, '')
		FROM dbo.` + table
	rows, err := src.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("query Archive_Document: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var docID, pkgID, name, mimeType, fileName, rawContent string
		if sErr := rows.Scan(&docID, &pkgID, &name, &mimeType, &fileName, &rawContent); sErr != nil {
			return fmt.Errorf("scan Archive_Document: %w", sErr)
		}
		payload, ok := decodeBase64Payload(rawContent)
		if !ok || len(payload) == 0 {
			rep.LabelBlobsSkipped++
			continue
		}
		pkgKey := strings.ToUpper(strings.TrimSpace(pkgID))
		entityID := pkgTrack[pkgKey]
		entityType := "tracking"
		if entityID == "" {
			entityType = "package"
			entityID = pkgKey
		}
		cleanName := buildArchiveFilename(fileName, name, docID, mimeType, ".pdf")
		docType := "carrier_label"
		if strings.Contains(strings.ToLower(name), "custom") || strings.Contains(strings.ToLower(cleanName), "0exp") {
			docType = "carrier_customs_doc"
		}
		blob, putErr := blobs.Put(ctx, entityType, entityID, docType, cleanName, payload)
		if putErr != nil {
			return fmt.Errorf("store carrier label blob %s: %w", docID, putErr)
		}
		rep.LabelBlobsStored++
		rep.TotalBytesWritten += blob.SizeBytes
	}
	if rErr := rows.Err(); rErr != nil {
		return fmt.Errorf("iterate Archive_Document: %w", rErr)
	}
	return nil
}

func importArchiveClosings(ctx context.Context, src *sql.DB, dst *Store, table string, rep *ArchiveImportReport) error {
	//nolint:gosec // G202: table is strictly validated by isSafeSQLIdent in normalizeArchiveTableNames.
	query := `
		SELECT
			CONVERT(varchar(36), Id),
			ISNULL(CONVERT(varchar(19), Created, 120), ''),
			ISNULL(Carrier, ''),
			ISNULL(Mandator, '')
		FROM dbo.` + table
	rows, err := src.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("query closings table %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	w := dst.h.Writer()
	for rows.Next() {
		var id, created, carrier, mandator string
		if sErr := rows.Scan(&id, &created, &carrier, &mandator); sErr != nil {
			return fmt.Errorf("scan closings table %s: %w", table, sErr)
		}
		id = strings.ToUpper(strings.TrimSpace(id))
		if id == "" {
			continue
		}
		if _, eErr := w.ExecContext(ctx, `
			INSERT OR IGNORE INTO archived_closings (closing_id, closing_date, carrier, mandant)
			VALUES (?1, ?2, ?3, ?4)`,
			id, created, normalizeCarrierCode(carrier), strings.TrimSpace(mandator),
		); eErr != nil {
			return fmt.Errorf("insert archived_closing %s: %w", id, eErr)
		}
		rep.ClosingsImported++
	}
	if rErr := rows.Err(); rErr != nil {
		return fmt.Errorf("iterate closings table %s: %w", table, rErr)
	}
	return nil
}

func importArchiveClosingDocuments(
	ctx context.Context,
	src *sql.DB,
	blobs *BlobStore,
	table string,
	rep *ArchiveImportReport,
	logger *slog.Logger,
) error {
	//nolint:gosec // G202: table is strictly validated by isSafeSQLIdent in normalizeArchiveTableNames.
	query := `
		SELECT
			CONVERT(varchar(36), Id),
			CONVERT(varchar(36), Shipment_Closing_Id),
			ISNULL(Name, ''),
			ISNULL(Type, 0),
			ISNULL(Mimetype, ''),
			ISNULL(FileName, ''),
			Content,
			ISNULL(Compression, 0)
		FROM dbo.` + table
	rows, err := src.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("query closing documents table %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var id, closingID, name, mimeType, fileName string
		var docTypeNum, compression int
		var rawBytes []byte
		if sErr := rows.Scan(&id, &closingID, &name, &docTypeNum, &mimeType, &fileName, &rawBytes, &compression); sErr != nil {
			return fmt.Errorf("scan closing documents table %s: %w", table, sErr)
		}
		if len(rawBytes) == 0 {
			rep.ClosingBlobsSkipped++
			continue
		}
		payload, decErr := maybeGunzip(rawBytes, compression == 1)
		if decErr != nil || len(payload) == 0 {
			rep.ClosingBlobsSkipped++
			continue
		}
		closingID = strings.ToUpper(strings.TrimSpace(closingID))
		cleanName := buildArchiveFilename(fileName, name, id, mimeType, ".xml")
		docType := closingDocTypeLabel(docTypeNum)
		blob, putErr := blobs.Put(ctx, "closing", closingID, docType, cleanName, payload)
		if putErr != nil {
			return fmt.Errorf("store closing blob %s: %w", id, putErr)
		}
		rep.ClosingBlobsStored++
		rep.TotalBytesWritten += blob.SizeBytes
		if rep.ClosingBlobsStored%closingBatchLogMod == 0 {
			logger.InfoContext(ctx, "archived closing documents progress", "stored", rep.ClosingBlobsStored)
		}
	}
	if rErr := rows.Err(); rErr != nil {
		return fmt.Errorf("iterate closing documents table %s: %w", table, rErr)
	}
	return nil
}

func refreshClosingCounts(ctx context.Context, dst *Store) error {
	_, err := dst.h.Writer().ExecContext(ctx, `
		UPDATE archived_closings
		SET shipment_count = (
				SELECT COUNT(*) FROM archived_shipments s WHERE s.closing_id = archived_closings.closing_id
			),
			document_count = (
				SELECT COUNT(*) FROM voucher_blobs b
				WHERE b.entity_type = 'closing' AND UPPER(b.entity_id) = archived_closings.closing_id
			)`)
	if err != nil {
		return fmt.Errorf("refresh archived_closings counts: %w", err)
	}
	return nil
}

func decodeBase64Payload(raw string) ([]byte, bool) {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		default:
			return r
		}
	}, raw)
	if cleaned == "" {
		return nil, false
	}
	if out, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return out, true
	}
	if out, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "=")); err == nil {
		return out, true
	}
	return nil, false
}

func maybeGunzip(data []byte, compressed bool) ([]byte, error) {
	hasGzipMagic := len(data) >= refCompanyNumParts && data[0] == gzipMagicByte0 && data[1] == gzipMagicByte1
	if !compressed && !hasGzipMagic {
		return data, nil
	}
	if !hasGzipMagic {
		return data, nil
	}
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("open gzip stream: %w", err)
	}
	defer func() { _ = gr.Close() }()
	out, err := io.ReadAll(io.LimitReader(gr, maxGunzipBytes+1))
	if err != nil {
		return nil, fmt.Errorf("gunzip closing payload: %w", err)
	}
	if len(out) > maxGunzipBytes {
		return nil, errors.New("gunzipped payload exceeds safety limit")
	}
	return out, nil
}

func buildArchiveFilename(fileName, name, fallbackID, mimeType, defaultExt string) string {
	cand := filepath.Base(strings.TrimSpace(fileName))
	if cand == "" || cand == "." || cand == "/" {
		cand = filepath.Base(strings.TrimSpace(name))
	}
	if cand == "" || cand == "." || cand == "/" {
		cand = strings.TrimSpace(fallbackID)
	}
	if filepath.Ext(cand) == "" {
		switch strings.ToLower(strings.TrimSpace(mimeType)) {
		case "application/pdf":
			cand += ".pdf"
		case "application/xml", "text/xml", "image/list&label":
			cand += ".xml"
		default:
			cand += defaultExt
		}
	}
	return cand
}

func closingDocTypeLabel(docType int) string {
	switch docType {
	case closingDocTypeWorkItem:
		return "closing_workitem"
	case closingDocTypeShipments:
		return "closing_shipments"
	case closingDocTypeEDI:
		return "closing_edi"
	case closingDocTypeManifest:
		return "closing_manifest"
	default:
		return fmt.Sprintf("closing_doc_%d", docType)
	}
}

func normalizeCarrierCode(raw string) string {
	u := strings.ToUpper(strings.TrimSpace(raw))
	switch u {
	case "FED", "FDX", "FEDEX":
		return carrierFedEx
	case carrierDHL, "DHLX", "DHLE":
		return carrierDHL
	case carrierUPS:
		return carrierUPS
	default:
		return strings.TrimSpace(raw)
	}
}
