package v2

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

type opsCopySpec struct {
	clearSQL    string
	sourceSQL   string
	insertSQL   string
	guidCols    map[int]bool
	dateCols    map[int]bool
	textCols    map[int]bool
	floatCols   map[int]bool
	unitCols    map[int]bool
	appendStamp bool
}

// projectOperationalTables copies the remaining 10 active operational tables
// from source into the normalized native schema inside tx. Missing source tables
// (e.g. minimal SQLite unit-test schemas) are skipped gracefully.
func (p *Projector) projectOperationalTables(ctx context.Context, tx *sql.Tx, nowISO string) (int64, error) {
	specs := []opsCopySpec{
		{
			clearSQL:  `DELETE FROM document_items`,
			sourceSQL: `SELECT idDocumentItem, xidDocumentItem, COALESCE(sCompany,''), COALESCE(idDocument,0), COALESCE(fItemNumber,0), COALESCE(sPart,''), COALESCE(sPartDescription1,''), COALESCE(fQuantity,0), COALESCE(sQuantityUnit,'') FROM dDocumentItem`,
			insertSQL: `INSERT OR REPLACE INTO document_items (id, legacy_guid, company_code, document_id, item_number, part_code, description, quantity, unit) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9)`,
			guidCols:  map[int]bool{1: true},
			textCols:  map[int]bool{4: true, 7: true},
			unitCols:  map[int]bool{8: true},
		},
		{
			clearSQL:  `DELETE FROM serial_numbers`,
			sourceSQL: `SELECT xidDocumentItemSerialNumber, xidDocumentItem, COALESCE(sSerialNumber,''), COALESCE(sDescription,'') FROM dDocumentItemSerialNumber`,
			insertSQL: `INSERT OR REPLACE INTO serial_numbers (legacy_guid, item_guid, serial_number, description) VALUES (?1,?2,?3,?4)`,
			guidCols:  map[int]bool{0: true, 1: true},
		},
		{
			clearSQL:  `DELETE FROM packing_units`,
			sourceSQL: `SELECT xidPacking, COALESCE(sCompany,''), xidOwner, xidParent, COALESCE(nLevel,0), COALESCE(sPacking,''), COALESCE(nNumeration,0), COALESCE(nCount,0), COALESCE(fGrossWeight,0), COALESCE(sDescription,'') FROM dPacking`,
			insertSQL: `INSERT OR REPLACE INTO packing_units (legacy_guid, company_code, owner_guid, parent_guid, level, packing_code, sequence_no, count, gross_weight, description) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)`,
			guidCols:  map[int]bool{0: true, 2: true, 3: true},
			textCols:  map[int]bool{8: true},
		},
		{
			clearSQL:  `DELETE FROM packing_labels`,
			sourceSQL: `SELECT nIdentification, xidPackingData, xidPacking, COALESCE(sNVE,''), COALESCE(sLabel,''), COALESCE(sTrackingNumber,''), COALESCE(nNumeration,0) FROM dPackingData`,
			insertSQL: `INSERT OR REPLACE INTO packing_labels (id, legacy_guid, packing_guid, nve, label, tracking_number, sequence_no) VALUES (?1,?2,?3,?4,?5,?6,?7)`,
			guidCols:  map[int]bool{1: true, 2: true},
		},
		{
			clearSQL:  `DELETE FROM consignment_logs`,
			sourceSQL: `SELECT idConsignmentLog, COALESCE(idConsignment,0), dDate, COALESCE(nActionType,0), COALESCE(sInfo,''), COALESCE(sUser,'') FROM dConsignmentLog`,
			insertSQL: `INSERT OR REPLACE INTO consignment_logs (id, consignment_id, logged_at, action_type, info, username) VALUES (?1,?2,?3,?4,?5,?6)`,
			dateCols:  map[int]bool{2: true},
		},
		{
			clearSQL:    `DELETE FROM parts`,
			sourceSQL:   `SELECT idPart, COALESCE(sCompany,''), COALESCE(sPart,''), COALESCE(sDescription1,''), COALESCE(sQuantityUnit,''), COALESCE(fWeight,0), COALESCE(sCommodityCode,'') FROM bPart`,
			insertSQL:   `INSERT OR REPLACE INTO parts (id, company_code, part_code, description, unit, weight, commodity_code, created_at, updated_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9)`,
			textCols:    map[int]bool{5: true},
			unitCols:    map[int]bool{4: true},
			appendStamp: true,
		},
		{
			clearSQL:  `DELETE FROM commodity_codes`,
			sourceSQL: `SELECT xidCommodityCodeSOVA, COALESCE(sCommodityCode,''), COALESCE(sDutyUnit,''), COALESCE(sIdentification,''), dValidFrom, dValidTo FROM bCommodityCodeSOVA`,
			insertSQL: `INSERT OR REPLACE INTO commodity_codes (legacy_guid, code, duty_unit, identification, valid_from, valid_to) VALUES (?1,?2,?3,?4,?5,?6)`,
			guidCols:  map[int]bool{0: true},
			dateCols:  map[int]bool{4: true, 5: true},
		},
		{
			clearSQL:  `DELETE FROM preference_parts`,
			sourceSQL: `SELECT idPart, COALESCE(sCompany,''), COALESCE(sPart,''), COALESCE(sDescription1,''), COALESCE(sCommodityCode,''), COALESCE(fPrice,0) FROM pPart`,
			insertSQL: `INSERT OR REPLACE INTO preference_parts (id, company_code, part_code, description, commodity_code, price) VALUES (?1,?2,?3,?4,?5,?6)`,
			textCols:  map[int]bool{5: true},
		},
		{
			clearSQL:  `DELETE FROM bom_lines`,
			sourceSQL: `SELECT idBOM, COALESCE(idOwner,0), COALESCE(sCompany,''), COALESCE(sSupplier,''), COALESCE(sSupplierPart,''), COALESCE(sCommodityCode,''), COALESCE(fDemandQty,0), COALESCE(fUnitPrice,0), COALESCE(sQuantityUnit,'') FROM pBOM`,
			insertSQL: `INSERT OR REPLACE INTO bom_lines (id, owner_id, company_code, supplier, supplier_part, commodity_code, demand_qty, unit_price, unit) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9)`,
			textCols:  map[int]bool{6: true, 7: true},
			unitCols:  map[int]bool{8: true},
		},
		{
			clearSQL:    `DELETE FROM zone_costs`,
			sourceSQL:   `SELECT idForwarderZoneCost, COALESCE(idForwarderZone,0), COALESCE(sServiceType,''), COALESCE(fValueFrom,0), COALESCE(fValueTo,0), COALESCE(fPrice,0) FROM bForwarderZoneCost`,
			insertSQL:   `INSERT OR REPLACE INTO zone_costs (id, forwarder_zone_id, service_type, value_from, value_to, price, created_at, updated_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8)`,
			floatCols:   map[int]bool{3: true, 4: true},
			textCols:    map[int]bool{5: true},
			appendStamp: true,
		},
	}

	var totalCopied int64
	for _, spec := range specs {
		n, err := p.copyOperationalTable(ctx, tx, spec, nowISO)
		if err != nil {
			return totalCopied, err
		}
		totalCopied += n
	}
	return totalCopied, nil
}

func (p *Projector) copyOperationalTable(ctx context.Context, tx *sql.Tx, spec opsCopySpec, nowISO string) (int64, error) {
	if _, err := tx.ExecContext(ctx, spec.clearSQL); err != nil {
		return 0, fmt.Errorf("clear ops table: %w", err)
	}
	rows, err := p.source.Reader().QueryContext(ctx, spec.sourceSQL)
	if err != nil {
		// Gracefully skip if source table is absent in a minimal schema.
		return 0, nil
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return 0, fmt.Errorf("read ops columns: %w", err)
	}
	colCount := len(cols)
	argCount := colCount
	if spec.appendStamp {
		argCount += 2
	}

	stmt, err := tx.PrepareContext(ctx, spec.insertSQL)
	if err != nil {
		return 0, fmt.Errorf("prepare ops insert: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	raw := make([]any, colCount)
	ptrs := make([]any, colCount)
	args := make([]any, argCount)
	for i := range colCount {
		ptrs[i] = &raw[i]
	}

	var count int64
	for rows.Next() {
		if scanErr := rows.Scan(ptrs...); scanErr != nil {
			continue
		}
		for i, v := range raw {
			args[i] = normalizeOpsArg(v, spec.guidCols[i], spec.dateCols[i], spec.textCols[i], spec.floatCols[i], spec.unitCols[i])
		}
		if spec.appendStamp {
			args[colCount] = nowISO
			args[colCount+1] = nowISO
		}
		if _, eErr := stmt.ExecContext(ctx, args...); eErr != nil {
			return count, fmt.Errorf("exec ops insert: %w", eErr)
		}
		count++
	}
	if rErr := rows.Err(); rErr != nil {
		return count, fmt.Errorf("iterate ops source: %w", rErr)
	}
	return count, nil
}

func normalizeOpsArg(val any, isGUID, isDate, forceText, forceFloat, isUnit bool) any {
	if isGUID {
		return formatGUID(val)
	}
	if isDate {
		return formatDateStr(val)
	}
	if isUnit {
		return NormalizeUnitCode(toTrimmedString(val))
	}
	if forceFloat {
		return toFloat64(val)
	}
	if forceText {
		return toTrimmedString(val)
	}
	switch v := val.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case []byte:
		return strings.TrimSpace(string(v))
	default:
		return v
	}
}

func toTrimmedString(val any) string {
	switch v := val.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case []byte:
		return strings.TrimSpace(string(v))
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func toFloat64(val any) float64 {
	switch v := val.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int64:
		return float64(v)
	case int:
		return float64(v)
	case []byte:
		f, _ := strconv.ParseFloat(strings.TrimSpace(string(v)), 64)
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f
	default:
		return 0
	}
}
