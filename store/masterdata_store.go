package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
)

// MasterDataStore manages bAddress, bPart, bCommodityCodeSOVA, bForwarderRouting, and bForwarderZoneCost.
type MasterDataStore struct {
	h   *db.Handle
	now func() time.Time
}

// NewMasterDataStore constructs a [MasterDataStore] backed by h.
func NewMasterDataStore(h *db.Handle) *MasterDataStore {
	return &MasterDataStore{h: h, now: time.Now}
}

// CreateAddress inserts an address into bAddress.
func (s *MasterDataStore) CreateAddress(
	ctx context.Context,
	tx *sql.Tx,
	a domain.Address,
	actor string,
) (domain.Address, error) {
	if err := a.Validate(); err != nil {
		return domain.Address{}, fmt.Errorf("validate address: %w", err)
	}
	if strings.TrimSpace(a.GUID) == "" {
		a.GUID = uuid.NewString()
	}
	cols := "xidAddress, xidOwner, sType, nOrder, sCompany, sOwnerId, sFirstName, sName1, sName2, sName3, " +
		"sStreet1, sStreet2, sHouseNumber, sZip, sCity"
	vals := []any{
		a.GUID, a.OwnerGUID, a.Type, a.Order, a.Company, a.OwnerID, a.FirstName,
		a.Name1, a.Name2, a.Name3, a.Street1, a.Street2, a.HouseNumber, a.Zip, a.City,
	}
	lastID, meta, err := execAuditedInsert(ctx, s.h, tx, "bAddress", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.Address{}, err
	}
	a.ID = int(lastID)
	a.Audit = meta
	return a, nil
}

// ListAddresses returns a bounded page of addresses filtered by company and optional name/city substring.
func (s *MasterDataStore) ListAddresses(
	ctx context.Context,
	company string,
	search string,
	page PageRequest,
) ([]domain.Address, error) {
	d := s.h.Dialect()
	pb := paramBuilder{dialect: d}
	where := make([]string, 0, 2)
	if v := strings.TrimSpace(company); v != "" {
		where = append(where, "sCompany = "+pb.add(v))
	}
	if v := strings.TrimSpace(search); v != "" {
		like := "%" + v + "%"
		p1 := pb.add(like)
		p2 := pb.add(like)
		where = append(where, "(sName1 LIKE "+p1+" OR sCity LIKE "+p2+")")
	}

	limit, offset := page.normalize()
	pb.args = append(pb.args, limit)
	limitIdx := len(pb.args)
	pb.args = append(pb.args, offset)
	offsetIdx := len(pb.args)

	var q strings.Builder
	q.WriteString(`SELECT idAddress, xidAddress, xidOwner, sType, nOrder, sCompany, sOwnerId,
		sFirstName, sName1, sName2, sName3, sStreet1, sStreet2, sHouseNumber, sZip, sCity,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion FROM bAddress`)
	if len(where) > 0 {
		q.WriteString(" WHERE ")
		q.WriteString(strings.Join(where, " AND "))
	}
	q.WriteString(" ORDER BY sName1 ASC, idAddress ASC ")
	q.WriteString(d.LimitOffset(limitIdx, offsetIdx))

	//nolint:dupl // distinct SQL table (bAddress) with identical 16-field scan arity to dDocumentItem.
	return queryList(ctx, s.h.Reader(), "addresses", limit, q.String(), pb.args, func(rows *sql.Rows) (domain.Address, error) {
		var a domain.Address
		err := scanWithAudit(rows, &a.Audit,
			&a.ID, &a.GUID, &a.OwnerGUID, &a.Type, &a.Order, &a.Company, &a.OwnerID,
			&a.FirstName, &a.Name1, &a.Name2, &a.Name3, &a.Street1, &a.Street2, &a.HouseNumber, &a.Zip, &a.City,
		)
		return a, err
	})
}

// CreatePart inserts a part into bPart.
func (s *MasterDataStore) CreatePart(
	ctx context.Context,
	tx *sql.Tx,
	p domain.Part,
	actor string,
) (domain.Part, error) {
	if err := p.Validate(); err != nil {
		return domain.Part{}, fmt.Errorf("validate part: %w", err)
	}
	cols := "sCompany, sPart, sMatchCode, sSelection, sDescription1, sDescription2, sDescription3, sDescription4, " +
		"nPartType, sQuantityUnit, fWeight, fCapacity, fCapacityWeight, sComment, sCommodityCode"
	vals := []any{
		p.Company, p.PartCode, p.MatchCode, p.Selection, p.Description1, p.Description2,
		p.Description3, p.Description4, p.PartType, p.QuantityUnit, p.Weight, p.Capacity,
		p.CapacityWeight, p.Comment, p.CommodityCode,
	}
	lastID, meta, err := execAuditedInsert(ctx, s.h, tx, "bPart", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.Part{}, err
	}
	p.ID = int(lastID)
	p.Audit = meta
	return p, nil
}

// GetPartByCode fetches a part by company and part code.
func (s *MasterDataStore) GetPartByCode(ctx context.Context, company, partCode string) (domain.Part, error) {
	pb := paramBuilder{dialect: s.h.Dialect()}
	pCompany := pb.add(company)
	pCode := pb.add(partCode)
	query := `SELECT idPart, sCompany, sPart, sMatchCode, sSelection,
		sDescription1, sDescription2, sDescription3, sDescription4,
		nPartType, sQuantityUnit, fWeight, fCapacity, fCapacityWeight, sComment, sCommodityCode,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM bPart WHERE sCompany = ` + pCompany + ` AND sPart = ` + pCode
	var p domain.Part
	var insT, chgT sqlTime
	var rv []byte
	err := s.h.Reader().QueryRowContext(ctx, query, pb.args...).Scan(
		&p.ID, &p.Company, &p.PartCode, &p.MatchCode, &p.Selection,
		&p.Description1, &p.Description2, &p.Description3, &p.Description4,
		&p.PartType, &p.QuantityUnit, &p.Weight, &p.Capacity, &p.CapacityWeight, &p.Comment, &p.CommodityCode,
		&p.Audit.InsertUser, &insT, &p.Audit.Changed, &p.Audit.ChangeUser, &chgT, &rv,
	)
	if err != nil {
		return domain.Part{}, fmt.Errorf("get part %q: %w", partCode, mapNotFound(err))
	}
	p.Audit.InsertTime = insT.t
	p.Audit.ChangeTime = chgT.ptr()
	p.Audit.RowVersion = rv
	return p, nil
}

// UpsertCommodityCode inserts a commodity-code validity row into bCommodityCodeSOVA.
func (s *MasterDataStore) UpsertCommodityCode(
	ctx context.Context,
	tx *sql.Tx,
	cc domain.CommodityCode,
	actor string,
) (domain.CommodityCode, error) {
	if err := cc.Validate(); err != nil {
		return domain.CommodityCode{}, fmt.Errorf("validate commodity code: %w", err)
	}
	if strings.TrimSpace(cc.GUID) == "" {
		cc.GUID = uuid.NewString()
	}
	d := s.h.Dialect()
	cols := "xidCommodityCodeSOVA, dValidFrom, dValidTo, sCommodityCode, sDutyUnit, sIdentification"
	vals := []any{
		cc.GUID, formatDateParam(d, cc.ValidFrom), formatNullableDateParam(d, cc.ValidTo),
		cc.Code, cc.DutyUnit, cc.Identification,
	}
	_, meta, err := execAuditedInsert(ctx, s.h, tx, "bCommodityCodeSOVA", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.CommodityCode{}, err
	}
	cc.Audit = meta
	return cc, nil
}

// ListCommodityCodes returns all rows matching code ordered by validity start descending.
func (s *MasterDataStore) ListCommodityCodes(ctx context.Context, code string) ([]domain.CommodityCode, error) {
	d := s.h.Dialect()
	query := `SELECT xidCommodityCodeSOVA, dValidFrom, dValidTo, sCommodityCode, sDutyUnit, sIdentification,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM bCommodityCodeSOVA WHERE sCommodityCode = ` + d.Placeholder(1) + ` ORDER BY dValidFrom DESC`
	return queryList(ctx, s.h.Reader(), "commodity codes", 0, query, []any{code}, func(rows *sql.Rows) (domain.CommodityCode, error) {
		var cc domain.CommodityCode
		var vFrom, vTo, insT, chgT sqlTime
		var rv []byte
		if err := rows.Scan(
			&cc.GUID, &vFrom, &vTo, &cc.Code, &cc.DutyUnit, &cc.Identification,
			&cc.Audit.InsertUser, &insT, &cc.Audit.Changed, &cc.Audit.ChangeUser, &chgT, &rv,
		); err != nil {
			return domain.CommodityCode{}, fmt.Errorf("scan: %w", err)
		}
		cc.ValidFrom = vFrom.t
		cc.ValidTo = vTo.ptr()
		cc.Audit.InsertTime = insT.t
		cc.Audit.ChangeTime = chgT.ptr()
		cc.Audit.RowVersion = rv
		return cc, nil
	})
}

// CreateForwarderRouting inserts a routing rule into bForwarderRouting.
func (s *MasterDataStore) CreateForwarderRouting(
	ctx context.Context,
	tx *sql.Tx,
	fr domain.ForwarderRouting,
	actor string,
) (domain.ForwarderRouting, error) {
	if err := fr.Validate(); err != nil {
		return domain.ForwarderRouting{}, fmt.Errorf("validate forwarder routing: %w", err)
	}
	if strings.TrimSpace(fr.GUID) == "" {
		fr.GUID = uuid.NewString()
	}
	d := s.h.Dialect()
	cols := "xidForwarderRouting, sCompany, sForwarder, dValidFrom, dValidTo, sCountry, sCountryISO, " +
		"sZipFrom, sZipTo, sRoutingNumber, sIATACode, nTourNumber, nRegionCode, sAbbreviation, sDescription"
	vals := []any{
		fr.GUID, fr.Company, fr.Forwarder,
		formatDateParam(d, fr.ValidFrom), formatNullableDateParam(d, fr.ValidTo),
		fr.Country, fr.CountryISO, fr.ZipFrom, fr.ZipTo, fr.RoutingNumber, fr.IATACode,
		fr.TourNumber, fr.RegionCode, fr.Abbreviation, fr.Description,
	}
	_, meta, err := execAuditedInsert(ctx, s.h, tx, "bForwarderRouting", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.ForwarderRouting{}, err
	}
	fr.Audit = meta
	return fr, nil
}

// ListForwarderRouting returns candidate routing rules for company and countryISO.
func (s *MasterDataStore) ListForwarderRouting(
	ctx context.Context,
	company string,
	countryISO string,
) ([]domain.ForwarderRouting, error) {
	pb := paramBuilder{dialect: s.h.Dialect()}
	pCompany := pb.add(company)
	pCountry := pb.add(countryISO)
	query := `SELECT xidForwarderRouting, sCompany, sForwarder, dValidFrom, dValidTo, sCountry, sCountryISO,
		sZipFrom, sZipTo, sRoutingNumber, sIATACode, nTourNumber, nRegionCode, sAbbreviation, sDescription,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM bForwarderRouting WHERE sCompany = ` + pCompany + ` AND sCountryISO = ` + pCountry +
		` ORDER BY sForwarder ASC, sZipFrom ASC`
	return queryList(ctx, s.h.Reader(), "forwarder routing", 0, query, pb.args, func(rows *sql.Rows) (domain.ForwarderRouting, error) {
		var fr domain.ForwarderRouting
		var vFrom, vTo, insT, chgT sqlTime
		var rv []byte
		if err := rows.Scan(
			&fr.GUID, &fr.Company, &fr.Forwarder, &vFrom, &vTo, &fr.Country, &fr.CountryISO,
			&fr.ZipFrom, &fr.ZipTo, &fr.RoutingNumber, &fr.IATACode, &fr.TourNumber, &fr.RegionCode,
			&fr.Abbreviation, &fr.Description,
			&fr.Audit.InsertUser, &insT, &fr.Audit.Changed, &fr.Audit.ChangeUser, &chgT, &rv,
		); err != nil {
			return domain.ForwarderRouting{}, fmt.Errorf("scan: %w", err)
		}
		fr.ValidFrom = vFrom.t
		fr.ValidTo = vTo.ptr()
		fr.Audit.InsertTime = insT.t
		fr.Audit.ChangeTime = chgT.ptr()
		fr.Audit.RowVersion = rv
		return fr, nil
	})
}

// CreateForwarderZoneCost inserts a shipping cost tier into bForwarderZoneCost.
//
//nolint:dupl // distinct SQL table (bForwarderZoneCost) with matching 9-column CRUD arity to pBOM.
func (s *MasterDataStore) CreateForwarderZoneCost(
	ctx context.Context,
	tx *sql.Tx,
	zc domain.ForwarderZoneCost,
	actor string,
) (domain.ForwarderZoneCost, error) {
	if err := zc.Validate(); err != nil {
		return domain.ForwarderZoneCost{}, fmt.Errorf("validate forwarder zone cost: %w", err)
	}
	cols := "idForwarderZone, sServiceType, fValueFrom, fValueTo, fDistanceFrom, fDistanceTo, fPrice, fPriceAdd, fValueAdd"
	vals := []any{
		zc.ForwarderZoneID, zc.ServiceType, zc.ValueFrom, zc.ValueTo,
		zc.DistanceFrom, zc.DistanceTo, zc.Price, zc.PriceAdd, zc.ValueAdd,
	}
	lastID, meta, err := execAuditedInsert(ctx, s.h, tx, "bForwarderZoneCost", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.ForwarderZoneCost{}, err
	}
	zc.ID = int(lastID)
	zc.Audit = meta
	return zc, nil
}

// ListForwarderZoneCosts returns all tariff tiers for zoneID and serviceType.
func (s *MasterDataStore) ListForwarderZoneCosts(
	ctx context.Context,
	zoneID int,
	serviceType string,
) ([]domain.ForwarderZoneCost, error) {
	pb := paramBuilder{dialect: s.h.Dialect()}
	pZone := pb.add(zoneID)
	pService := pb.add(serviceType)
	query := `SELECT idForwarderZoneCost, idForwarderZone, sServiceType,
		fValueFrom, fValueTo, fDistanceFrom, fDistanceTo, fPrice, fPriceAdd, fValueAdd,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM bForwarderZoneCost WHERE idForwarderZone = ` + pZone +
		` AND sServiceType = ` + pService + ` ORDER BY idForwarderZoneCost ASC`
	return queryList(ctx, s.h.Reader(), "forwarder zone costs", 0, query, pb.args, func(rows *sql.Rows) (domain.ForwarderZoneCost, error) {
		var zc domain.ForwarderZoneCost
		err := scanWithAudit(rows, &zc.Audit,
			&zc.ID, &zc.ForwarderZoneID, &zc.ServiceType,
			&zc.ValueFrom, &zc.ValueTo, &zc.DistanceFrom, &zc.DistanceTo,
			&zc.Price, &zc.PriceAdd, &zc.ValueAdd,
		)
		return zc, err
	})
}
