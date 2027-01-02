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

// ListCompanyNames returns a map of trimmed sCompany code to human-readable company name
// resolved via bCompany -> bAddress.sName1. Returns an empty map if bCompany is absent.
func (s *MasterDataStore) ListCompanyNames(ctx context.Context) (map[string]string, error) {
	query := `SELECT c.sCompany, a.sName1
		FROM bCompany c
		LEFT JOIN bAddress a ON c.xidAddress = a.xidAddress`
	rows, err := s.h.Reader().QueryContext(ctx, query)
	if err != nil {
		// Minimal SQLite schemas without legacy bCompany gracefully return an empty map.
		return map[string]string{}, nil
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]string)
	for rows.Next() {
		var code, name string
		if scanErr := scanNullSafe(rows, &code, &name); scanErr != nil {
			return nil, fmt.Errorf("scan company name: %w", scanErr)
		}
		code = strings.TrimSpace(code)
		name = strings.TrimSpace(name)
		if code != "" && name != "" {
			out[code] = name
		}
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate company names: %w", rErr)
	}
	return out, nil
}

// ResolveCompanyAddress returns the bAddress record linked to companyCode via bCompany.xidAddress.
// Returns an empty Address with nil error when bCompany is absent or has no address for companyCode.
func (s *MasterDataStore) ResolveCompanyAddress(ctx context.Context, companyCode string) (domain.Address, error) {
	code := strings.TrimSpace(companyCode)
	if code == "" {
		return domain.Address{}, nil
	}
	d := s.h.Dialect()
	query := `SELECT a.idAddress, a.xidAddress, a.xidOwner, a.sType, a.nOrder, a.sCompany, a.sOwnerId,
		a.sFirstName, a.sName1, a.sName2, a.sName3, a.sStreet1, a.sStreet2, a.sHouseNumber, a.sZip, a.sCity,
		a.xsInsertUser, a.xdInsertTime, a.xbChanged, a.xsChangeUser, a.xdChangeTime, a.xRowVersion
		FROM bCompany c
		JOIN bAddress a ON c.xidAddress = a.xidAddress
		WHERE c.sCompany = ` + d.Placeholder(1)
	addr, _ := s.queryFirstAddress(ctx, query, code)
	return addr, nil
}

// TableRowCount describes a populated database table and its approximate/exact row count.
type TableRowCount struct {
	TableName string `json:"table_name"`
	RowCount  int64  `json:"row_count"`
}

// ListPopulatedTables returns all tables with at least 1 row ordered by descending row count.
func (s *MasterDataStore) ListPopulatedTables(ctx context.Context, limit int) ([]TableRowCount, error) {
	if limit <= 0 || limit > MaxPageLimit {
		limit = DefaultPageLimit
	}
	if s.h.Dialect() == db.DialectMSSQL {
		query := fmt.Sprintf(`SELECT TOP %d t.name, SUM(p.rows) AS cnt
			FROM sys.tables t
			JOIN sys.partitions p ON t.object_id = p.object_id AND p.index_id IN (0, 1)
			GROUP BY t.name
			HAVING SUM(p.rows) > 0
			ORDER BY cnt DESC, t.name ASC`, limit)
		return queryList(ctx, s.h.Reader(), "populated tables", limit, query, nil, func(rows *sql.Rows) (TableRowCount, error) {
			var tr TableRowCount
			if err := rows.Scan(&tr.TableName, &tr.RowCount); err != nil {
				return TableRowCount{}, fmt.Errorf("scan: %w", err)
			}
			return tr, nil
		})
	}
	rows, err := s.h.Reader().QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name ASC`)
	if err != nil {
		return nil, fmt.Errorf("list sqlite tables: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr != nil {
			return nil, fmt.Errorf("scan sqlite table name: %w", scanErr)
		}
		names = append(names, name)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate sqlite tables: %w", rErr)
	}
	out := make([]TableRowCount, 0, len(names))
	for _, name := range names {
		var cnt int64
		q := "SELECT COUNT(*) FROM " + db.DialectSQLite.QuoteIdent(name)
		if qErr := s.h.Reader().QueryRowContext(ctx, q).Scan(&cnt); qErr == nil && cnt > 0 {
			out = append(out, TableRowCount{TableName: name, RowCount: cnt})
		}
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// ConsignmentDocument describes a referenced dDocument header associated with a consignment.
type ConsignmentDocument struct {
	ID              int    `json:"id"`
	GUID            string `json:"guid"`
	Company         string `json:"company"`
	DocumentType    string `json:"document_type"`
	DocNumber       string `json:"doc_number"`
	DocDate         string `json:"doc_date,omitempty"`
	OrderNumber     string `json:"order_number,omitempty"`
	CustomerOrderNr string `json:"customer_order_nr,omitempty"`
	DeliveryNoteNo  string `json:"delivery_note_number,omitempty"`
	InvoiceNumber   string `json:"invoice_number,omitempty"`
	ReferenceNumber string `json:"reference_number,omitempty"`
	Incoterm        string `json:"incoterm,omitempty"`
	Currency        string `json:"currency,omitempty"`
	TotalSum        string `json:"total_sum,omitempty"`
	GrossWeight     string `json:"gross_weight,omitempty"`
	Forwarder       string `json:"forwarder,omitempty"`
	ForwarderName   string `json:"forwarder_name,omitempty"`
	SalesExecutive  string `json:"sales_executive,omitempty"`
	Printed         bool   `json:"printed,omitempty"`
}

// StoredFile holds metadata for an archived binary attachment in dFile.
type StoredFile struct {
	ID        int    `json:"id"`
	FileName  string `json:"file_name"`
	Category  string `json:"category,omitempty"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt string `json:"created_at,omitempty"`
}

// ResolveConsignmentRecipient looks up the Delivery ('D') or Invoice ('I') recipient
// address for c via its main dDocument owner GUID, CustomerAddressGUID, or consignment GUID.
func (s *MasterDataStore) ResolveConsignmentRecipient(ctx context.Context, c domain.Consignment) (domain.Address, error) {
	d := s.h.Dialect()
	const selectCols = `SELECT idAddress, xidAddress, xidOwner, sType, nOrder, sCompany, sOwnerId,
		sFirstName, sName1, sName2, sName3, sStreet1, sStreet2, sHouseNumber, sZip, sCity,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion FROM bAddress `

	// 1. Primary: dDocument.xidDocument -> bAddress.xidOwner (prefer 'D' Delivery over 'I' Invoice).
	if c.MainDocumentID > 0 {
		var docGUID string
		docQuery := `SELECT xidDocument FROM dDocument WHERE idDocument = ` + d.Placeholder(1)
		if err := scanNullSafe(s.h.Reader().QueryRowContext(ctx, docQuery, c.MainDocumentID), &docGUID); err == nil && strings.TrimSpace(docGUID) != "" {
			q := selectCols + `WHERE xidOwner = ` + d.Placeholder(1) + ` AND sType IN ('D', 'I') ORDER BY CASE sType WHEN 'D' THEN 0 ELSE 1 END ASC`
			if addr, ok := s.queryFirstAddress(ctx, q, docGUID); ok {
				return addr, nil
			}
		}
	}

	// 2. Fallback: direct xidAddress match on c.CustomerAddressGUID.
	if strings.TrimSpace(c.CustomerAddressGUID) != "" {
		q := selectCols + `WHERE xidAddress = ` + d.Placeholder(1)
		if addr, ok := s.queryFirstAddress(ctx, q, c.CustomerAddressGUID); ok {
			return addr, nil
		}
	}

	// 3. Fallback: consignment GUID as owner.
	if strings.TrimSpace(c.GUID) != "" {
		q := selectCols + `WHERE xidOwner = ` + d.Placeholder(1) + ` AND sType IN ('D', 'I') ORDER BY CASE sType WHEN 'D' THEN 0 ELSE 1 END ASC`
		if addr, ok := s.queryFirstAddress(ctx, q, c.GUID); ok {
			return addr, nil
		}
	}
	return domain.Address{}, nil
}

func (s *MasterDataStore) queryFirstAddress(ctx context.Context, query string, arg any) (domain.Address, bool) {
	rows, err := s.h.Reader().QueryContext(ctx, query, arg)
	if err != nil {
		return domain.Address{}, false
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		_ = rows.Err()
		return domain.Address{}, false
	}
	var a domain.Address
	if scanErr := scanWithAudit(
		rows, &a.Audit,
		&a.ID, &a.GUID, &a.OwnerGUID, &a.Type, &a.Order, &a.Company, &a.OwnerID,
		&a.FirstName, &a.Name1, &a.Name2, &a.Name3, &a.Street1, &a.Street2, &a.HouseNumber, &a.Zip, &a.City,
	); scanErr != nil {
		return domain.Address{}, false
	}
	if rows.Err() != nil {
		return domain.Address{}, false
	}
	return a, true
}

// ListConsignmentDocuments returns referenced dDocument rows for a consignment
// (matching either its idConsignment or its MainDocumentID) with relevant business metadata.
func (s *MasterDataStore) ListConsignmentDocuments(ctx context.Context, consignmentID, mainDocumentID int) ([]ConsignmentDocument, error) {
	if consignmentID <= 0 && mainDocumentID <= 0 {
		return []ConsignmentDocument{}, nil
	}
	d := s.h.Dialect()
	pb := paramBuilder{dialect: d}
	var conds []string
	if mainDocumentID > 0 {
		conds = append(conds, "idDocument = "+pb.add(mainDocumentID))
	}
	if consignmentID > 0 {
		conds = append(conds, "idConsignment = "+pb.add(consignmentID))
	}
	query := `SELECT idDocument, xidDocument, sCompany, sDocumentType, sDocNumber,
		dDocDate, sOrderNumber, sCustomerOrderNr, sDeliveryNoteNumber, sInvoiceNumber,
		sReferenceNumber, sIncoterm, sCurrency, fTotalSumFC, fTotalGrossWeight,
		sForwarder, sSalesExecutive, bPrinted
		FROM dDocument WHERE ` + strings.Join(conds, " OR ") + ` ORDER BY idDocument ASC`
	rows, err := s.h.Reader().QueryContext(ctx, query, pb.args...)
	if err != nil {
		// Minimal SQLite test schemas without legacy dDocument return an empty slice.
		return []ConsignmentDocument{}, nil
	}
	defer func() { _ = rows.Close() }()

	var out []ConsignmentDocument
	for rows.Next() {
		var doc ConsignmentDocument
		var docDate time.Time
		if scanErr := scanNullSafe(
			rows,
			&doc.ID, &doc.GUID, &doc.Company, &doc.DocumentType, &doc.DocNumber,
			&docDate, &doc.OrderNumber, &doc.CustomerOrderNr, &doc.DeliveryNoteNo, &doc.InvoiceNumber,
			&doc.ReferenceNumber, &doc.Incoterm, &doc.Currency, &doc.TotalSum, &doc.GrossWeight,
			&doc.Forwarder, &doc.SalesExecutive, &doc.Printed,
		); scanErr != nil {
			return nil, fmt.Errorf("scan consignment document: %w", scanErr)
		}
		if !docDate.IsZero() {
			doc.DocDate = docDate.Format(time.DateOnly)
		}
		out = append(out, doc)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate consignment documents: %w", rErr)
	}
	return out, nil
}

// ListFilesByOwner returns archived binary file metadata from dFile linked to ownerGUID.
func (s *MasterDataStore) ListFilesByOwner(ctx context.Context, ownerGUID string) ([]StoredFile, error) {
	ownerGUID = strings.TrimSpace(ownerGUID)
	if ownerGUID == "" {
		return []StoredFile{}, nil
	}
	d := s.h.Dialect()
	lenExpr := "DATALENGTH(iData)"
	if d == db.DialectSQLite {
		lenExpr = "LENGTH(iData)"
	}
	query := `SELECT idFile, sOriginalFileName, sCategory, COALESCE(` + lenExpr + `, 0), xdInsertTime
		FROM dFile WHERE xidOwner = ` + d.Placeholder(1) + ` AND ` + lenExpr + ` > 0 ORDER BY idFile DESC`
	rows, err := s.h.Reader().QueryContext(ctx, query, ownerGUID)
	if err != nil {
		return []StoredFile{}, nil
	}
	defer func() { _ = rows.Close() }()

	var out []StoredFile
	for rows.Next() {
		var f StoredFile
		var createdAt time.Time
		if scanErr := scanNullSafe(rows, &f.ID, &f.FileName, &f.Category, &f.SizeBytes, &createdAt); scanErr != nil {
			return nil, fmt.Errorf("scan stored file: %w", scanErr)
		}
		if !createdAt.IsZero() {
			f.CreatedAt = createdAt.Format(time.DateOnly)
		}
		out = append(out, f)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate stored files: %w", rErr)
	}
	return out, nil
}

// GetFileContent fetches a single archived file's filename and binary payload from dFile.
func (s *MasterDataStore) GetFileContent(ctx context.Context, id int) (string, []byte, error) {
	if id <= 0 {
		return "", nil, fmt.Errorf("%w: invalid file id", domain.ErrValidation)
	}
	d := s.h.Dialect()
	query := `SELECT sOriginalFileName, iData FROM dFile WHERE idFile = ` + d.Placeholder(1)
	var name string
	var data []byte
	if err := s.h.Reader().QueryRowContext(ctx, query, id).Scan(&name, &data); err != nil {
		return "", nil, fmt.Errorf("get file %d: %w", id, mapNotFound(err))
	}
	if len(data) == 0 {
		return "", nil, fmt.Errorf("%w: file %d has no binary content", domain.ErrNotFound, id)
	}
	return strings.TrimSpace(name), data, nil
}

// CompanyOrigin holds the shipper origin country/postal/city for a sender company code.
type CompanyOrigin struct {
	CountryCode string
	PostalCode  string
	City        string
}

// ResolveCompanyOrigin looks up the shipper address for companyCode from bCompany + bAddress.
// Returns an empty CompanyOrigin without error if bCompany is absent or has no address linked.
func (s *MasterDataStore) ResolveCompanyOrigin(ctx context.Context, companyCode string) CompanyOrigin {
	comp := strings.TrimSpace(companyCode)
	if comp == "" {
		return CompanyOrigin{}
	}
	d := s.h.Dialect()
	trimComp := sqlTrimExpr(d, "c.sCompany")
	query := `SELECT COALESCE(c.sCountry, ''), COALESCE(a.sZip, ''), COALESCE(a.sCity, '')
		FROM bCompany c
		LEFT JOIN bAddress a ON a.xidAddress = c.xidAddress
		WHERE ` + trimComp + ` = ` + d.Placeholder(1)
	if d == db.DialectSQLite {
		query += " LIMIT 1"
	}
	var out CompanyOrigin
	if err := s.h.Reader().QueryRowContext(ctx, query, comp).Scan(&out.CountryCode, &out.PostalCode, &out.City); err != nil {
		return CompanyOrigin{}
	}
	out.CountryCode = strings.ToUpper(strings.TrimSpace(out.CountryCode))
	out.PostalCode = strings.TrimSpace(out.PostalCode)
	out.City = strings.TrimSpace(out.City)
	return out
}

// ListCompanyOrigins returns a map of company code -> uppercase ISO2 origin country from bCompany.
func (s *MasterDataStore) ListCompanyOrigins(ctx context.Context) (map[string]string, error) {
	rows, err := s.h.Reader().QueryContext(ctx,
		`SELECT COALESCE(sCompany, ''), COALESCE(sCountry, '') FROM bCompany`,
	)
	if err != nil {
		return nil, fmt.Errorf("list company origins: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]string)
	for rows.Next() {
		var code, country string
		if scanErr := rows.Scan(&code, &country); scanErr != nil {
			return nil, fmt.Errorf("scan company origin: %w", scanErr)
		}
		code = strings.TrimSpace(code)
		country = strings.ToUpper(strings.TrimSpace(country))
		if code != "" && country != "" {
			out[code] = country
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate company origins: %w", err)
	}
	return out, nil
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
		if err := scanNullSafe(rows,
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
		if err := scanNullSafe(rows,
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
