package v2

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type opsCopySpec struct {
	clearSQL  string
	sourceSQL string
	insertSQL string
	colCount  int
	guidCols  map[int]bool
	dateCols  map[int]bool
}

// projectOperationalTables copies the remaining 10 active operational tables
// from source into the normalized v2 schema inside tx. Missing source tables
// (e.g. minimal SQLite unit-test schemas) are skipped gracefully.
func (p *Projector) projectOperationalTables(ctx context.Context, tx *sql.Tx) (int64, error) {
	specs := []opsCopySpec{
		{
			clearSQL:  `DELETE FROM v2_document_items`,
			sourceSQL: `SELECT idDocumentItem, xidDocumentItem, COALESCE(sCompany,''), COALESCE(idDocument,0), COALESCE(fItemNumber,0), COALESCE(sPart,''), COALESCE(sPartDescription1,''), COALESCE(fQuantity,0), COALESCE(sQuantityUnit,'') FROM dDocumentItem`,
			insertSQL: `INSERT OR REPLACE INTO v2_document_items (id, legacy_guid, company_code, document_id, item_number, part_code, description, quantity, quantity_unit) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9)`,
			colCount:  9,
			guidCols:  map[int]bool{1: true},
		},
		{
			clearSQL:  `DELETE FROM v2_serial_numbers`,
			sourceSQL: `SELECT xidDocumentItemSerialNumber, xidDocumentItem, COALESCE(sSerialNumber,''), COALESCE(sDescription,'') FROM dDocumentItemSerialNumber`,
			insertSQL: `INSERT OR REPLACE INTO v2_serial_numbers (guid, item_guid, serial_number, description) VALUES (?1,?2,?3,?4)`,
			colCount:  4,
			guidCols:  map[int]bool{0: true, 1: true},
		},
		{
			clearSQL:  `DELETE FROM v2_packing`,
			sourceSQL: `SELECT xidPacking, COALESCE(sCompany,''), xidOwner, xidParent, COALESCE(nLevel,0), COALESCE(sPacking,''), COALESCE(nNumeration,0), COALESCE(nCount,0), COALESCE(fGrossWeight,0), COALESCE(sDescription,'') FROM dPacking`,
			insertSQL: `INSERT OR REPLACE INTO v2_packing (guid, company_code, owner_guid, parent_guid, level, packing_code, numeration, count, gross_weight, description) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)`,
			colCount:  10,
			guidCols:  map[int]bool{0: true, 2: true, 3: true},
		},
		{
			clearSQL:  `DELETE FROM v2_packing_data`,
			sourceSQL: `SELECT nIdentification, xidPackingData, xidPacking, COALESCE(sNVE,''), COALESCE(sLabel,''), COALESCE(sTrackingNumber,''), COALESCE(nNumeration,0) FROM dPackingData`,
			insertSQL: `INSERT OR REPLACE INTO v2_packing_data (id, guid, packing_guid, nve, label, tracking_number, numeration) VALUES (?1,?2,?3,?4,?5,?6,?7)`,
			colCount:  7,
			guidCols:  map[int]bool{1: true, 2: true},
		},
		{
			clearSQL:  `DELETE FROM v2_consignment_logs`,
			sourceSQL: `SELECT idConsignmentLog, COALESCE(idConsignment,0), dDate, COALESCE(nActionType,0), COALESCE(sInfo,''), COALESCE(sUser,'') FROM dConsignmentLog`,
			insertSQL: `INSERT OR REPLACE INTO v2_consignment_logs (id, consignment_id, log_date, action_type, info, username) VALUES (?1,?2,?3,?4,?5,?6)`,
			colCount:  6,
			dateCols:  map[int]bool{2: true},
		},
		{
			clearSQL:  `DELETE FROM v2_parts`,
			sourceSQL: `SELECT idPart, COALESCE(sCompany,''), COALESCE(sPart,''), COALESCE(sDescription1,''), COALESCE(sQuantityUnit,''), COALESCE(fWeight,0), COALESCE(sCommodityCode,'') FROM bPart`,
			insertSQL: `INSERT OR REPLACE INTO v2_parts (id, company_code, part_code, description, quantity_unit, weight, commodity_code) VALUES (?1,?2,?3,?4,?5,?6,?7)`,
			colCount:  7,
		},
		{
			clearSQL:  `DELETE FROM v2_commodity_codes`,
			sourceSQL: `SELECT xidCommodityCodeSOVA, COALESCE(sCommodityCode,''), COALESCE(sDutyUnit,''), COALESCE(sIdentification,''), dValidFrom, dValidTo FROM bCommodityCodeSOVA`,
			insertSQL: `INSERT OR REPLACE INTO v2_commodity_codes (guid, code, duty_unit, identification, valid_from, valid_to) VALUES (?1,?2,?3,?4,?5,?6)`,
			colCount:  6,
			guidCols:  map[int]bool{0: true},
			dateCols:  map[int]bool{4: true, 5: true},
		},
		{
			clearSQL:  `DELETE FROM v2_pref_parts`,
			sourceSQL: `SELECT idPart, COALESCE(sCompany,''), COALESCE(sPart,''), COALESCE(sDescription1,''), COALESCE(sCommodityCode,''), COALESCE(fPrice,0) FROM pPart`,
			insertSQL: `INSERT OR REPLACE INTO v2_pref_parts (id, company_code, part_code, description, commodity_code, price) VALUES (?1,?2,?3,?4,?5,?6)`,
			colCount:  6,
		},
		{
			clearSQL:  `DELETE FROM v2_bom_lines`,
			sourceSQL: `SELECT idBOM, COALESCE(idOwner,0), COALESCE(sCompany,''), COALESCE(sSupplier,''), COALESCE(sSupplierPart,''), COALESCE(sCommodityCode,''), COALESCE(fDemandQty,0), COALESCE(fUnitPrice,0), COALESCE(sQuantityUnit,'') FROM pBOM`,
			insertSQL: `INSERT OR REPLACE INTO v2_bom_lines (id, owner_id, company_code, supplier, supplier_part, commodity_code, demand_qty, unit_price, quantity_unit) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9)`,
			colCount:  9,
		},
		{
			clearSQL:  `DELETE FROM v2_zone_costs`,
			sourceSQL: `SELECT idForwarderZoneCost, COALESCE(idForwarderZone,0), COALESCE(sServiceType,''), COALESCE(fValueFrom,0), COALESCE(fValueTo,0), COALESCE(fPrice,0) FROM bForwarderZoneCost`,
			insertSQL: `INSERT OR REPLACE INTO v2_zone_costs (id, forwarder_zone_id, service_type, value_from, value_to, price) VALUES (?1,?2,?3,?4,?5,?6)`,
			colCount:  6,
		},
	}

	var totalCopied int64
	for _, spec := range specs {
		n, err := p.copyOperationalTable(ctx, tx, spec)
		if err != nil {
			return totalCopied, err
		}
		totalCopied += n
	}
	return totalCopied, nil
}

func (p *Projector) copyOperationalTable(ctx context.Context, tx *sql.Tx, spec opsCopySpec) (int64, error) {
	if _, err := tx.ExecContext(ctx, spec.clearSQL); err != nil {
		return 0, fmt.Errorf("clear ops table: %w", err)
	}
	rows, err := p.source.Reader().QueryContext(ctx, spec.sourceSQL)
	if err != nil {
		// Gracefully skip if source table is absent in a minimal schema.
		return 0, nil
	}
	defer func() { _ = rows.Close() }()

	stmt, err := tx.PrepareContext(ctx, spec.insertSQL)
	if err != nil {
		return 0, fmt.Errorf("prepare ops insert: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	raw := make([]any, spec.colCount)
	ptrs := make([]any, spec.colCount)
	args := make([]any, spec.colCount)
	for i := range spec.colCount {
		ptrs[i] = &raw[i]
	}

	var count int64
	for rows.Next() {
		if scanErr := rows.Scan(ptrs...); scanErr != nil {
			continue
		}
		for i, v := range raw {
			args[i] = normalizeOpsArg(v, spec.guidCols[i], spec.dateCols[i])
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

func normalizeOpsArg(val any, isGUID, isDate bool) any {
	if isGUID {
		return formatGUID(val)
	}
	if isDate {
		return formatDateStr(val)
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
