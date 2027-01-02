package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
)

const (
	zeroUUIDString         = "00000000-0000-0000-0000-000000000000"
	packingInBatchMax      = 250
	defaultHandlingUnitLim = 50
	maxHandlingUnitLim     = 200
	weightRoundDecimals    = 2
	summaryPreviewParts    = 2
)

// NormalizeParentGUID normalizes empty and all-zero legacy root parent UUIDs
// (00000000-0000-0000-0000-000000000000) to the empty string so callers can
// identify root handling units consistently across MSSQL and SQLite.
func NormalizeParentGUID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, zeroUUIDString) {
		return ""
	}
	return trimmed
}

// CountHandlingUnits returns the number of physical container / handling-unit nodes
// (!IsPart) in a shipment's dPacking slice. Packed-item assignment rows (IsPart == true)
// represent contents inside a box rather than separate physical parcels.
func CountHandlingUnits(nodes []domain.Packing) int {
	count := 0
	for _, n := range nodes {
		if !n.IsPart {
			count++
		}
	}
	return count
}

// PackingTypeSummary aggregates usage and physical dimensions for one packaging type
// (e.g. "Karton", "Umschlag DHL", "Palette") across consignment handling units.
type PackingTypeSummary struct {
	PackageType        string  `json:"package_type"`
	UnitCount          int     `json:"unit_count"`
	ShipmentCount      int     `json:"shipment_count"`
	AvgGrossWeightKg   float64 `json:"avg_gross_weight_kg"`
	TotalGrossWeightKg float64 `json:"total_gross_weight_kg"`
	AvgLengthMM        float64 `json:"avg_length_mm"`
	AvgWidthMM         float64 `json:"avg_width_mm"`
	AvgHeightMM        float64 `json:"avg_height_mm"`
	LastUsedDate       string  `json:"last_used_date,omitempty"`
}

// PackingSummary is the top-level catalog response returned by GET /api/packing/summary.
type PackingSummary struct {
	Types              []PackingTypeSummary `json:"types"`
	TotalUnits         int                  `json:"total_units"`
	TotalShipments     int                  `json:"total_shipments"`
	TotalGrossWeightKg float64              `json:"total_gross_weight_kg"`
}

// HandlingUnitRow represents a physical handling unit (dPacking where bPart = 0)
// joined with its owning shipment (dConsignment), per-parcel tracking (dPackingData),
// and a summary of packed parts (child dPacking rows where bPart = 1).
type HandlingUnitRow struct {
	GUID               string                  `json:"guid"`
	OwnerGUID          string                  `json:"owner_guid"`
	ConsignmentID      int                     `json:"consignment_id"`
	ConsignmentNumber  int                     `json:"consignment_number"`
	ConsignmentDate    time.Time               `json:"consignment_date"`
	Company            string                  `json:"company"`
	DestinationCountry string                  `json:"destination_country"`
	State              domain.ConsignmentState `json:"state"`
	EffectiveState     domain.ConsignmentState `json:"effective_state,omitempty"`
	RecipientID        int64                   `json:"recipient_id,omitempty"`
	RecipientName      string                  `json:"recipient_name,omitempty"`
	PackageType        string                  `json:"package_type"`
	Description        string                  `json:"description,omitempty"`
	Numeration         int                     `json:"numeration"`
	Level              int                     `json:"level"`
	GrossWeight        domain.Decimal          `json:"gross_weight"`
	Tare               domain.Decimal          `json:"tare,omitzero"`
	Length             domain.Decimal          `json:"length,omitzero"`
	Width              domain.Decimal          `json:"width,omitzero"`
	Height             domain.Decimal          `json:"height,omitzero"`
	TrackingNumber     string                  `json:"tracking_number,omitempty"`
	NVE                string                  `json:"nve,omitempty"`
	PackedItemCount    int                     `json:"packed_item_count"`
	PackedPartsSummary string                  `json:"packed_parts_summary,omitempty"`
}

// HandlingUnitFilter filters and paginates [PackingStore.ListHandlingUnits].
type HandlingUnitFilter struct {
	Search      string
	PackageType string
	Company     string
	Limit       int
	Offset      int
}

func (f HandlingUnitFilter) normalizeLimitOffset() (int, int) {
	lim := f.Limit
	if lim <= 0 {
		lim = defaultHandlingUnitLim
	}
	if lim > maxHandlingUnitLim {
		lim = maxHandlingUnitLim
	}
	off := max(f.Offset, 0)
	return lim, off
}

func sqlFloatExpr(d db.Dialect, col string) string {
	if d == db.DialectSQLite {
		return "CAST(COALESCE(NULLIF(TRIM(" + col + "), ''), '0') AS REAL)"
	}
	return "CAST(COALESCE(" + col + ", 0) AS FLOAT)"
}

func sqlPositiveAvgExpr(d db.Dialect, col string) string {
	expr := sqlFloatExpr(d, col)
	return "COALESCE(AVG(CASE WHEN " + expr + " > 0 THEN " + expr + " END), 0)"
}

func roundMetric(v float64, decimals int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	scale := math.Pow10(decimals)
	return math.Round(v*scale) / scale
}

// enrichPackingData attaches primary tracking number / NVE from dPackingData to each container node
// in a single batched query (zero N+1 queries).
func (s *PackingStore) enrichPackingData(ctx context.Context, nodes []domain.Packing) {
	if len(nodes) == 0 {
		return
	}
	guids := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if !n.IsPart && strings.TrimSpace(n.GUID) != "" {
			guids = append(guids, n.GUID)
		}
	}
	if len(guids) == 0 {
		return
	}
	byGUID, err := s.lookupPackingDataBatch(ctx, guids)
	if err != nil {
		return
	}
	for i := range nodes {
		if info, ok := byGUID[strings.ToLower(nodes[i].GUID)]; ok {
			nodes[i].TrackingNumber = info.tracking
			nodes[i].NVE = info.nve
		}
	}
}

type packingDataBrief struct {
	tracking string
	nve      string
}

func (s *PackingStore) lookupPackingDataBatch(ctx context.Context, guids []string) (map[string]packingDataBrief, error) {
	out := make(map[string]packingDataBrief, len(guids))
	for start := 0; start < len(guids); start += packingInBatchMax {
		end := min(start+packingInBatchMax, len(guids))
		if err := s.lookupPackingDataChunk(ctx, guids[start:end], out); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (s *PackingStore) lookupPackingDataChunk(ctx context.Context, chunk []string, out map[string]packingDataBrief) error {
	pb := paramBuilder{dialect: s.h.Dialect()}
	holders := make([]string, 0, len(chunk))
	for _, g := range chunk {
		holders = append(holders, pb.add(g))
	}
	query := `SELECT xidPacking, sTrackingNumber, sNVE
		FROM dPackingData
		WHERE xidPacking IN (` + strings.Join(holders, ", ") + `)
		ORDER BY nNumeration ASC, nIdentification ASC`
	rows, err := s.h.Reader().QueryContext(ctx, query, pb.args...)
	if err != nil {
		return fmt.Errorf("batch packing data: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var pguid, trk, nve string
		if scanErr := scanNullSafe(rows, &pguid, &trk, &nve); scanErr != nil {
			return fmt.Errorf("scan batch packing data: %w", scanErr)
		}
		key := strings.ToLower(strings.TrimSpace(pguid))
		cur := out[key]
		if cur.tracking == "" {
			cur.tracking = strings.TrimSpace(trk)
		}
		if cur.nve == "" {
			cur.nve = strings.TrimSpace(nve)
		}
		out[key] = cur
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate batch packing data: %w", err)
	}
	return nil
}

// GetPackingSummary returns aggregated statistics per packaging type across all
// shipment-owned physical handling units (dPacking.bPart = 0 joined to dConsignment),
// respecting excludeCompanies so hidden demo companies do not skew production metrics.
func (s *PackingStore) GetPackingSummary(ctx context.Context, excludeCompanies ...string) (PackingSummary, error) {
	d := s.h.Dialect()
	trimComp := sqlTrimExpr(d, "c.sCompany")
	trimPack := sqlTrimExpr(d, "p.sPacking")
	grossExpr := sqlFloatExpr(d, "p.fGrossWeight")

	pb := paramBuilder{dialect: d}
	conds := []string{
		"COALESCE(p.bPart, 0) = 0",
		trimPack + " <> ''",
	}
	if clause := buildNotInClause(&pb, trimComp, excludeCompanies); clause != "" {
		conds = append(conds, clause)
	}

	whereClause := "WHERE " + strings.Join(conds, " AND ")
	query := `SELECT ` + trimPack + ` AS pkg_type,
		COUNT(*) AS unit_cnt,
		COUNT(DISTINCT c.idConsignment) AS ship_cnt,
		` + sqlPositiveAvgExpr(d, "p.fGrossWeight") + ` AS avg_gross,
		COALESCE(SUM(` + grossExpr + `), 0) AS total_gross,
		` + sqlPositiveAvgExpr(d, "p.fLength") + ` AS avg_len,
		` + sqlPositiveAvgExpr(d, "p.fWidth") + ` AS avg_wid,
		` + sqlPositiveAvgExpr(d, "p.fHeight") + ` AS avg_hei,
		MAX(c.dConsignmentDate) AS last_used
		FROM dPacking p
		INNER JOIN dConsignment c ON c.xidConsignment = p.xidOwner
		` + whereClause + `
		GROUP BY ` + trimPack + `
		ORDER BY unit_cnt DESC, pkg_type ASC`

	types, err := queryList(ctx, s.h.Reader(), "packing summary", 0, query, pb.args, func(rows *sql.Rows) (PackingTypeSummary, error) {
		var t PackingTypeSummary
		var lastT sqlTime
		if err := scanNullSafe(rows,
			&t.PackageType, &t.UnitCount, &t.ShipmentCount,
			&t.AvgGrossWeightKg, &t.TotalGrossWeightKg,
			&t.AvgLengthMM, &t.AvgWidthMM, &t.AvgHeightMM,
			&lastT,
		); err != nil {
			return PackingTypeSummary{}, fmt.Errorf("scan packing summary: %w", err)
		}
		t.PackageType = strings.TrimSpace(t.PackageType)
		t.AvgGrossWeightKg = roundMetric(t.AvgGrossWeightKg, weightRoundDecimals)
		t.TotalGrossWeightKg = roundMetric(t.TotalGrossWeightKg, weightRoundDecimals)
		t.AvgLengthMM = roundMetric(t.AvgLengthMM, 0)
		t.AvgWidthMM = roundMetric(t.AvgWidthMM, 0)
		t.AvgHeightMM = roundMetric(t.AvgHeightMM, 0)
		if lastT.valid && !lastT.t.IsZero() {
			t.LastUsedDate = lastT.t.UTC().Format(sqlDateLayout)
		}
		return t, nil
	})
	if err != nil {
		return PackingSummary{}, err
	}

	// Compute distinct shipment count and grand totals with the same filter so
	// multi-package-type shipments are not double-counted in TotalShipments.
	var totalUnits, totalShipments int
	var totalGross float64
	totQuery := `SELECT COUNT(*), COUNT(DISTINCT c.idConsignment), COALESCE(SUM(` + grossExpr + `), 0)
		FROM dPacking p
		INNER JOIN dConsignment c ON c.xidConsignment = p.xidOwner
		` + whereClause
	if err := s.h.Reader().QueryRowContext(ctx, totQuery, pb.args...).Scan(&totalUnits, &totalShipments, &totalGross); err != nil {
		return PackingSummary{}, fmt.Errorf("packing summary totals: %w", err)
	}

	return PackingSummary{
		Types:              types,
		TotalUnits:         totalUnits,
		TotalShipments:     totalShipments,
		TotalGrossWeightKg: roundMetric(totalGross, weightRoundDecimals),
	}, nil
}

// ListHandlingUnits returns a paginated, searchable list of physical handling units
// (dPacking where bPart = 0 joined to dConsignment), along with the matching total count,
// enriched with per-parcel tracking numbers (dPackingData) and packed-item summaries.
func (s *PackingStore) ListHandlingUnits(
	ctx context.Context,
	f HandlingUnitFilter,
	excludeCompanies ...string,
) ([]HandlingUnitRow, int, error) {
	d := s.h.Dialect()
	trimComp := sqlTrimExpr(d, "c.sCompany")
	trimPack := sqlTrimExpr(d, "p.sPacking")
	limit, offset := f.normalizeLimitOffset()

	pb := paramBuilder{dialect: d}
	conds := []string{
		"COALESCE(p.bPart, 0) = 0",
	}
	if clause := buildNotInClause(&pb, trimComp, excludeCompanies); clause != "" {
		conds = append(conds, clause)
	}
	if comp := strings.TrimSpace(f.Company); comp != "" {
		conds = append(conds, trimComp+" = "+pb.add(comp))
	}
	if pkg := strings.TrimSpace(f.PackageType); pkg != "" {
		conds = append(conds, trimPack+" = "+pb.add(pkg))
	}
	if q := strings.TrimSpace(f.Search); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		pPack := pb.add(like)
		pDesc := pb.add(like)
		pCountry := pb.add(like)
		pTrk := pb.add(like)
		pNve := pb.add(like)
		pPart := pb.add(like)
		pChildDesc := pb.add(like)

		searchParts := []string{
			"LOWER(COALESCE(p.sPacking, '')) LIKE " + pPack,
			"LOWER(COALESCE(p.sDescription, '')) LIKE " + pDesc,
			"LOWER(COALESCE(c.sDestinationCountry, '')) LIKE " + pCountry,
			"EXISTS (SELECT 1 FROM dPackingData pd WHERE pd.xidPacking = p.xidPacking AND (LOWER(COALESCE(pd.sTrackingNumber, '')) LIKE " + pTrk + " OR LOWER(COALESCE(pd.sNVE, '')) LIKE " + pNve + "))",
			"EXISTS (SELECT 1 FROM dPacking ch WHERE ch.xidParent = p.xidPacking AND COALESCE(ch.bPart, 0) = 1 AND (LOWER(COALESCE(ch.sPart, '')) LIKE " + pPart + " OR LOWER(COALESCE(ch.sDescription, '')) LIKE " + pChildDesc + "))",
		}
		if num, err := strconv.Atoi(strings.TrimPrefix(q, "#")); err == nil && num > 0 {
			searchParts = append(searchParts, "c.nConsignmentNumber = "+pb.add(num))
		}
		conds = append(conds, "("+strings.Join(searchParts, " OR ")+")")
	}

	whereClause := "WHERE " + strings.Join(conds, " AND ")

	var total int
	countQuery := `SELECT COUNT(*)
		FROM dPacking p
		INNER JOIN dConsignment c ON c.xidConsignment = p.xidOwner
		` + whereClause
	if err := s.h.Reader().QueryRowContext(ctx, countQuery, pb.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count handling units: %w", err)
	}
	if total == 0 {
		return []HandlingUnitRow{}, 0, nil
	}

	pageClause := ""
	if d == db.DialectSQLite {
		pageClause = " LIMIT " + pb.add(limit) + " OFFSET " + pb.add(offset)
	} else {
		pageClause = " OFFSET " + pb.add(offset) + " ROWS FETCH NEXT " + pb.add(limit) + " ROWS ONLY"
	}

	query := `SELECT p.xidPacking, p.xidOwner, c.idConsignment, c.nConsignmentNumber, c.dConsignmentDate,
		` + trimComp + `, COALESCE(c.sDestinationCountry, ''), COALESCE(c.sState, ''),
		` + trimPack + `, COALESCE(p.sDescription, ''), p.nNumeration, p.nLevel,
		p.fGrossWeight, p.fTare, p.fLength, p.fWidth, p.fHeight
		FROM dPacking p
		INNER JOIN dConsignment c ON c.xidConsignment = p.xidOwner
		` + whereClause + `
		ORDER BY c.dConsignmentDate DESC, c.idConsignment DESC, p.nLevel ASC, p.nNumeration ASC` + pageClause

	items, err := queryList(ctx, s.h.Reader(), "handling units", limit, query, pb.args, func(rows *sql.Rows) (HandlingUnitRow, error) {
		var r HandlingUnitRow
		var dt sqlTime
		var stateStr string
		if err := scanNullSafe(rows,
			&r.GUID, &r.OwnerGUID, &r.ConsignmentID, &r.ConsignmentNumber, &dt,
			&r.Company, &r.DestinationCountry, &stateStr,
			&r.PackageType, &r.Description, &r.Numeration, &r.Level,
			&r.GrossWeight, &r.Tare, &r.Length, &r.Width, &r.Height,
		); err != nil {
			return HandlingUnitRow{}, fmt.Errorf("scan handling unit: %w", err)
		}
		r.ConsignmentDate = dt.t
		r.Company = strings.TrimSpace(r.Company)
		r.DestinationCountry = strings.TrimSpace(r.DestinationCountry)
		r.State = domain.ConsignmentState(strings.TrimSpace(stateStr))
		r.PackageType = strings.TrimSpace(r.PackageType)
		r.Description = strings.TrimSpace(r.Description)
		return r, nil
	})
	if err != nil {
		return nil, 0, err
	}

	s.enrichHandlingUnitRows(ctx, items)
	return items, total, nil
}

func (s *PackingStore) enrichHandlingUnitRows(ctx context.Context, items []HandlingUnitRow) {
	if len(items) == 0 {
		return
	}
	guids := make([]string, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.GUID) != "" {
			guids = append(guids, it.GUID)
		}
	}
	if len(guids) == 0 {
		return
	}
	if pdMap, err := s.lookupPackingDataBatch(ctx, guids); err == nil {
		for i := range items {
			if info, ok := pdMap[strings.ToLower(items[i].GUID)]; ok {
				items[i].TrackingNumber = info.tracking
				items[i].NVE = info.nve
			}
		}
	}
	if partMap, err := s.lookupPackedPartsBatch(ctx, guids); err == nil {
		for i := range items {
			if summary, ok := partMap[strings.ToLower(items[i].GUID)]; ok {
				items[i].PackedItemCount = summary.count
				items[i].PackedPartsSummary = summary.text
			}
		}
	}
}

type packedPartsSummary struct {
	count int
	text  string
}

type packedPartsAcc struct {
	count int
	parts []string
	seen  map[string]struct{}
}

func (a *packedPartsAcc) add(part, desc string) {
	a.count++
	label := strings.TrimSpace(part)
	if label == "" {
		label = strings.TrimSpace(desc)
	}
	if label == "" {
		return
	}
	if _, dup := a.seen[label]; dup {
		return
	}
	a.seen[label] = struct{}{}
	a.parts = append(a.parts, label)
}

func formatPackedPartsPreview(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	case summaryPreviewParts:
		return parts[0] + ", " + parts[1]
	default:
		return fmt.Sprintf("%s, %s +%d", parts[0], parts[1], len(parts)-summaryPreviewParts)
	}
}

func (s *PackingStore) lookupPackedPartsBatch(ctx context.Context, parentGUIDs []string) (map[string]packedPartsSummary, error) {
	byParent := make(map[string]*packedPartsAcc, len(parentGUIDs))
	for start := 0; start < len(parentGUIDs); start += packingInBatchMax {
		end := min(start+packingInBatchMax, len(parentGUIDs))
		if err := s.lookupPackedPartsChunk(ctx, parentGUIDs[start:end], byParent); err != nil {
			return nil, err
		}
	}
	out := make(map[string]packedPartsSummary, len(byParent))
	for key, entry := range byParent {
		out[key] = packedPartsSummary{
			count: entry.count,
			text:  formatPackedPartsPreview(entry.parts),
		}
	}
	return out, nil
}

func (s *PackingStore) lookupPackedPartsChunk(ctx context.Context, chunk []string, byParent map[string]*packedPartsAcc) error {
	pb := paramBuilder{dialect: s.h.Dialect()}
	holders := make([]string, 0, len(chunk))
	for _, g := range chunk {
		holders = append(holders, pb.add(g))
	}
	query := `SELECT xidParent, sPart, sDescription
		FROM dPacking
		WHERE xidParent IN (` + strings.Join(holders, ", ") + `) AND COALESCE(bPart, 0) = 1
		ORDER BY nNumeration ASC`
	rows, err := s.h.Reader().QueryContext(ctx, query, pb.args...)
	if err != nil {
		return fmt.Errorf("batch packed parts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var parent, part, desc string
		if scanErr := scanNullSafe(rows, &parent, &part, &desc); scanErr != nil {
			return fmt.Errorf("scan packed parts: %w", scanErr)
		}
		key := strings.ToLower(strings.TrimSpace(parent))
		entry, ok := byParent[key]
		if !ok {
			entry = &packedPartsAcc{seen: make(map[string]struct{})}
			byParent[key] = entry
		}
		entry.add(part, desc)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate packed parts: %w", err)
	}
	return nil
}
