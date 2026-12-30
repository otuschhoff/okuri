package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
)

// PrefCalcStore manages preference parts (pPart) and bills of materials (pBOM).
type PrefCalcStore struct {
	h   *db.Handle
	now func() time.Time
}

// NewPrefCalcStore constructs a [PrefCalcStore] backed by h.
func NewPrefCalcStore(h *db.Handle) *PrefCalcStore {
	return &PrefCalcStore{h: h, now: time.Now}
}

// CreatePrefPart inserts a preference part into pPart.
func (s *PrefCalcStore) CreatePrefPart(
	ctx context.Context,
	tx *sql.Tx,
	pp domain.PrefPart,
	actor string,
) (domain.PrefPart, error) {
	if err := pp.Validate(); err != nil {
		return domain.PrefPart{}, fmt.Errorf("validate pref part: %w", err)
	}
	cols := "idOwner, nOwnerTableId, sCompany, sPart, sDescription1, sDescription2, sDescription3, sDescription4, " +
		"sSelection, sMatchCode, sCommodityCode, sQuantityUnit"
	vals := []any{
		pp.OwnerID, pp.OwnerTableID, pp.Company, pp.PartCode,
		pp.Description1, pp.Description2, pp.Description3, pp.Description4,
		pp.Selection, pp.MatchCode, pp.CommodityCode, pp.QuantityUnit,
	}
	lastID, meta, err := execAuditedInsert(ctx, s.h, tx, "pPart", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.PrefPart{}, err
	}
	pp.ID = int(lastID)
	pp.Audit = meta
	return pp, nil
}

// GetPrefPart returns a preference part by primary key ID.
func (s *PrefCalcStore) GetPrefPart(ctx context.Context, id int) (domain.PrefPart, error) {
	d := s.h.Dialect()
	query := `SELECT idPart, idOwner, nOwnerTableId, sCompany, sPart,
		sDescription1, sDescription2, sDescription3, sDescription4,
		sSelection, sMatchCode, sCommodityCode, sQuantityUnit,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM pPart WHERE idPart = ` + d.Placeholder(1)
	var pp domain.PrefPart
	var insT, chgT sqlTime
	var rv []byte
	err := s.h.Reader().QueryRowContext(ctx, query, id).Scan(
		&pp.ID, &pp.OwnerID, &pp.OwnerTableID, &pp.Company, &pp.PartCode,
		&pp.Description1, &pp.Description2, &pp.Description3, &pp.Description4,
		&pp.Selection, &pp.MatchCode, &pp.CommodityCode, &pp.QuantityUnit,
		&pp.Audit.InsertUser, &insT, &pp.Audit.Changed, &pp.Audit.ChangeUser, &chgT, &rv,
	)
	if err != nil {
		return domain.PrefPart{}, fmt.Errorf("get pref part %d: %w", id, mapNotFound(err))
	}
	pp.Audit.InsertTime = insT.t
	pp.Audit.ChangeTime = chgT.ptr()
	pp.Audit.RowVersion = rv
	return pp, nil
}

// CreateBOMLine inserts a BOM component line into pBOM.
//
//nolint:dupl // distinct SQL table (pBOM) with matching 9-column CRUD arity to bForwarderZoneCost.
func (s *PrefCalcStore) CreateBOMLine(
	ctx context.Context,
	tx *sql.Tx,
	bl domain.BOMLine,
	actor string,
) (domain.BOMLine, error) {
	if err := bl.Validate(); err != nil {
		return domain.BOMLine{}, fmt.Errorf("validate bom line: %w", err)
	}
	cols := "idOwner, nOwnerTableId, sCompany, sSupplier, sSupplierPart, sCommodityCode, fDemandQty, fUnitPrice, sQuantityUnit"
	vals := []any{
		bl.OwnerID, bl.OwnerTableID, bl.Company, bl.Supplier, bl.SupplierPart,
		bl.CommodityCode, bl.DemandQty, bl.UnitPrice, bl.QuantityUnit,
	}
	lastID, meta, err := execAuditedInsert(ctx, s.h, tx, "pBOM", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.BOMLine{}, err
	}
	bl.ID = int(lastID)
	bl.Audit = meta
	return bl, nil
}

// ListBOMLines returns all BOM lines belonging to ownerID and company.
func (s *PrefCalcStore) ListBOMLines(ctx context.Context, ownerID int, company string) ([]domain.BOMLine, error) {
	pb := paramBuilder{dialect: s.h.Dialect()}
	pOwner := pb.add(ownerID)
	pCompany := pb.add(company)
	query := `SELECT idBOM, idOwner, nOwnerTableId, sCompany, sSupplier, sSupplierPart, sCommodityCode,
		fDemandQty, fUnitPrice, sQuantityUnit,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM pBOM WHERE idOwner = ` + pOwner + ` AND sCompany = ` + pCompany + ` ORDER BY idBOM ASC`
	return queryList(ctx, s.h.Reader(), "bom lines", 0, query, pb.args, func(rows *sql.Rows) (domain.BOMLine, error) {
		var bl domain.BOMLine
		err := scanWithAudit(rows, &bl.Audit,
			&bl.ID, &bl.OwnerID, &bl.OwnerTableID, &bl.Company,
			&bl.Supplier, &bl.SupplierPart, &bl.CommodityCode,
			&bl.DemandQty, &bl.UnitPrice, &bl.QuantityUnit,
		)
		return bl, err
	})
}
