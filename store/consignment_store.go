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

// ConsignmentFilter constrains consignment list queries.
type ConsignmentFilter struct {
	Company            string
	ExcludeCompanies   []string
	Search             string
	State              domain.ConsignmentState
	DestinationCountry string
	ConsignmentNumber  int
	DateFrom           *time.Time
	DateTo             *time.Time
	Page               PageRequest
}

// ConsignmentStore manages dConsignment, dConsignmentLog, dDocumentItem, and dDocumentItemSerialNumber.
type ConsignmentStore struct {
	h   *db.Handle
	now func() time.Time
}

// NewConsignmentStore constructs a [ConsignmentStore] backed by h.
func NewConsignmentStore(h *db.Handle) *ConsignmentStore {
	return &ConsignmentStore{h: h, now: time.Now}
}

const consignmentColumns = `idConsignment, xidConsignment, sTableId, sCompany, nConsignmentNumber,
	dConsignmentDate, sState, idMainDocument, sGRCustomerVATNumber, xidGRCustomerAddress,
	sDestinationCountry, sTradeType, sTradeCountry, sGRSupplierNumber, sDRSupplierNumber,
	nDocuments, xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion`

func buildCSVInClause(pb *paramBuilder, col, csv string) string {
	parts := strings.Split(csv, ",")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			cleaned = append(cleaned, s)
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	if len(cleaned) == 1 {
		return col + " = " + pb.add(cleaned[0])
	}
	placeholders := make([]string, len(cleaned))
	for i, v := range cleaned {
		placeholders[i] = pb.add(v)
	}
	return fmt.Sprintf("%s IN (%s)", col, strings.Join(placeholders, ","))
}

// ListConsignments returns a bounded, filtered page of consignments.
func buildConsignmentWhere(d db.Dialect, f ConsignmentFilter) (string, paramBuilder) {
	pb := paramBuilder{dialect: d}
	where := make([]string, 0, 6)

	if clause := buildCSVInClause(&pb, "sCompany", f.Company); clause != "" {
		where = append(where, clause)
	}
	if clause := buildNotInClause(&pb, "sCompany", f.ExcludeCompanies); clause != "" {
		where = append(where, clause)
	}
	if q := strings.TrimSpace(f.Search); q != "" {
		like := "%" + q + "%"
		numCast := "CAST(nConsignmentNumber AS TEXT)"
		dateCast := "COALESCE(dConsignmentDate, '')"
		if d == db.DialectMSSQL {
			numCast = "CAST(nConsignmentNumber AS NVARCHAR(32))"
			dateCast = "CONVERT(NVARCHAR(32), dConsignmentDate, 120)"
		}
		pNum := pb.add(like)
		pCo := pb.add(like)
		pDest := pb.add(like)
		pState := pb.add(like)
		pVAT := pb.add(like)
		pDate := pb.add(like)
		where = append(where, fmt.Sprintf(
			"(%s LIKE %s OR COALESCE(sCompany,'') LIKE %s OR COALESCE(sDestinationCountry,'') LIKE %s OR COALESCE(sState,'') LIKE %s OR COALESCE(sGRCustomerVATNumber,'') LIKE %s OR %s LIKE %s)",
			numCast, pNum, pCo, pDest, pState, pVAT, dateCast, pDate,
		))
	}
	if clause := buildCSVInClause(&pb, "sState", string(f.State)); clause != "" {
		where = append(where, clause)
	}
	if clause := buildCSVInClause(&pb, "sDestinationCountry", f.DestinationCountry); clause != "" {
		where = append(where, clause)
	}
	if f.ConsignmentNumber > 0 {
		where = append(where, "nConsignmentNumber = "+pb.add(f.ConsignmentNumber))
	}
	if f.DateFrom != nil && !f.DateFrom.IsZero() {
		where = append(where, "dConsignmentDate >= "+pb.add(formatDateParam(d, *f.DateFrom)))
	}
	if f.DateTo != nil && !f.DateTo.IsZero() {
		where = append(where, "dConsignmentDate <= "+pb.add(formatDateParam(d, *f.DateTo)))
	}
	if len(where) == 0 {
		return "", pb
	}
	return " WHERE " + strings.Join(where, " AND "), pb
}

// ListConsignments returns filtered, sorted consignments for the requested page.
func (s *ConsignmentStore) ListConsignments(ctx context.Context, f ConsignmentFilter) ([]domain.Consignment, error) {
	d := s.h.Dialect()
	whereSQL, pb := buildConsignmentWhere(d, f)

	limit, offset := f.Page.normalize()
	orderBy := buildOrderBy(f.Page.SortBy, f.Page.SortDir, "idConsignment", map[string]string{
		"id":      "idConsignment",
		"number":  "nConsignmentNumber",
		"date":    "dConsignmentDate",
		"company": "sCompany",
		"state":   "sState",
		"dest":    "sDestinationCountry",
		"country": "sDestinationCountry",
		"docs":    "nDocuments",
	})

	pb.args = append(pb.args, limit)
	limitIdx := len(pb.args)
	pb.args = append(pb.args, offset)
	offsetIdx := len(pb.args)

	var q strings.Builder
	q.WriteString("SELECT ")
	q.WriteString(consignmentColumns)
	q.WriteString(" FROM dConsignment")
	q.WriteString(whereSQL)
	q.WriteString(" ORDER BY ")
	q.WriteString(orderBy)
	q.WriteByte(' ')
	q.WriteString(d.LimitOffset(limitIdx, offsetIdx))

	return queryList(ctx, s.h.Reader(), "consignments", limit, q.String(), pb.args, func(rows *sql.Rows) (domain.Consignment, error) {
		return scanConsignment(rows)
	})
}

// CountConsignments returns the unfiltered total consignment count (respecting ExcludeCompanies)
// and the count matching all active filter criteria in f.
func (s *ConsignmentStore) CountConsignments(ctx context.Context, f ConsignmentFilter) (int64, int64, error) {
	baseFilter := ConsignmentFilter{ExcludeCompanies: f.ExcludeCompanies}
	baseWhere, basePB := buildConsignmentWhere(s.h.Dialect(), baseFilter)
	var total int64
	if err := s.h.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM dConsignment"+baseWhere, basePB.args...).Scan(&total); err != nil {
		return 0, 0, fmt.Errorf("count consignments: %w", err)
	}
	whereSQL, pb := buildConsignmentWhere(s.h.Dialect(), f)
	if whereSQL == baseWhere {
		return total, total, nil
	}
	var matched int64
	if err := s.h.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM dConsignment"+whereSQL, pb.args...).Scan(&matched); err != nil {
		return total, 0, fmt.Errorf("count filtered consignments: %w", err)
	}
	return total, matched, nil
}

// GetConsignment returns a single consignment by primary key ID.
func (s *ConsignmentStore) GetConsignment(ctx context.Context, id int) (domain.Consignment, error) {
	d := s.h.Dialect()
	query := "SELECT " + consignmentColumns + " FROM dConsignment WHERE idConsignment = " + d.Placeholder(1)
	c, err := scanConsignment(s.h.Reader().QueryRowContext(ctx, query, id))
	if err != nil {
		return domain.Consignment{}, fmt.Errorf("get consignment %d: %w", id, mapNotFound(err))
	}
	return c, nil
}

// CreateConsignment inserts a new consignment row and returns the persisted record with ID and RowVersion.
func (s *ConsignmentStore) CreateConsignment(
	ctx context.Context,
	tx *sql.Tx,
	c domain.Consignment,
	actor string,
) (domain.Consignment, error) {
	if err := c.Validate(); err != nil {
		return domain.Consignment{}, fmt.Errorf("validate consignment: %w", err)
	}
	if strings.TrimSpace(c.GUID) == "" {
		c.GUID = uuid.NewString()
	}
	d := s.h.Dialect()
	cols := "xidConsignment, sTableId, sCompany, nConsignmentNumber, dConsignmentDate, sState, " +
		"idMainDocument, sGRCustomerVATNumber, xidGRCustomerAddress, sDestinationCountry, " +
		"sTradeType, sTradeCountry, sGRSupplierNumber, sDRSupplierNumber, nDocuments"
	vals := []any{
		c.GUID, c.TableID, c.Company, c.ConsignmentNumber, formatDateParam(d, c.ConsignmentDate),
		string(c.State), c.MainDocumentID, c.CustomerVATNumber, c.CustomerAddressGUID,
		c.DestinationCountry, c.TradeType, c.TradeCountry, c.SupplierNumberGR, c.SupplierNumberDR,
		c.DocumentCount,
	}
	lastID, meta, err := execAuditedInsert(ctx, s.h, tx, "dConsignment", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.Consignment{}, err
	}
	c.ID = int(lastID)
	c.Audit = meta
	return c, nil
}

// UpdateConsignment updates a consignment enforcing optimistic concurrency via xRowVersion.
// Returns [domain.ErrConflict] if the row was modified concurrently.
func (s *ConsignmentStore) UpdateConsignment(
	ctx context.Context,
	tx *sql.Tx,
	c domain.Consignment,
	actor string,
) (domain.Consignment, error) {
	if err := c.Validate(); err != nil {
		return domain.Consignment{}, fmt.Errorf("validate consignment: %w", err)
	}
	if c.ID <= 0 {
		return domain.Consignment{}, domain.ValidationError{Field: "id", Reason: "must be positive"}
	}
	d := s.h.Dialect()
	now := s.now().UTC()
	user := truncateAuditUser(actor)
	nextRV := db.NextRowVersion(c.Audit.RowVersion)

	pb := paramBuilder{dialect: d}
	sets := []string{
		"sState = " + pb.add(string(c.State)),
		"sGRCustomerVATNumber = " + pb.add(c.CustomerVATNumber),
		"xidGRCustomerAddress = " + pb.add(c.CustomerAddressGUID),
		"sDestinationCountry = " + pb.add(c.DestinationCountry),
		"sTradeType = " + pb.add(c.TradeType),
		"sTradeCountry = " + pb.add(c.TradeCountry),
		"nDocuments = " + pb.add(c.DocumentCount),
		"xbChanged = " + pb.add(true),
		"xsChangeUser = " + pb.add(user),
		"xdChangeTime = " + pb.add(formatTimeParam(d, now)),
	}
	if d == db.DialectSQLite {
		sets = append(sets, "xRowVersion = "+pb.add([]byte(nextRV)))
	}
	idParam := pb.add(c.ID)
	rvParam := pb.add([]byte(c.Audit.RowVersion))

	query := "UPDATE dConsignment SET " + strings.Join(sets, ", ") +
		" WHERE idConsignment = " + idParam + " AND xRowVersion = " + rvParam
	res, err := execTarget(s.h, tx).ExecContext(ctx, query, pb.args...)
	if err != nil {
		return domain.Consignment{}, fmt.Errorf("update consignment %d: %w", c.ID, err)
	}
	if err := checkOptimisticUpdate(res); err != nil {
		return domain.Consignment{}, err
	}
	c.Audit.Changed = true
	c.Audit.ChangeUser = user
	c.Audit.ChangeTime = &now
	if d == db.DialectSQLite {
		c.Audit.RowVersion = nextRV
	}
	return c, nil
}

// AppendConsignmentLog inserts an audit log row into dConsignmentLog.
func (s *ConsignmentStore) AppendConsignmentLog(
	ctx context.Context,
	tx *sql.Tx,
	entry domain.ConsignmentLog,
	actor string,
) (domain.ConsignmentLog, error) {
	if entry.ConsignmentID <= 0 {
		return domain.ConsignmentLog{}, domain.ValidationError{Field: "consignment_id", Reason: "must be positive"}
	}
	d := s.h.Dialect()
	now := s.now().UTC()
	if entry.Date.IsZero() {
		entry.Date = now
	}
	user := truncateAuditUser(actor)
	if strings.TrimSpace(entry.User) == "" {
		entry.User = user
	}
	rv := db.NextRowVersion(nil)

	pb := paramBuilder{dialect: d}
	cols := "idConsignment, dDate, nActionType, sInfo, sAdditionalInfo, sUser, xsInsertUser"
	vals := pb.addAll(
		entry.ConsignmentID,
		formatTimeParam(d, entry.Date),
		int(entry.ActionType),
		entry.Info,
		entry.AdditionalInfo,
		entry.User,
		user,
	)
	if d == db.DialectSQLite {
		cols += rowVersionCol
		vals = append(vals, pb.add([]byte(rv)))
	}

	query := "INSERT INTO dConsignmentLog (" + cols + ") VALUES (" + strings.Join(vals, ", ") + ")"
	res, err := execTarget(s.h, tx).ExecContext(ctx, query, pb.args...)
	if err != nil {
		return domain.ConsignmentLog{}, fmt.Errorf("insert consignment log: %w", err)
	}
	if d == db.DialectSQLite {
		if lastID, idErr := res.LastInsertId(); idErr == nil {
			entry.ID = int(lastID)
		}
		entry.RowVersion = rv
	}
	entry.InsertUser = user
	return entry, nil
}

// ListConsignmentLogs returns audit log entries for consignmentID ordered newest first.
func (s *ConsignmentStore) ListConsignmentLogs(ctx context.Context, consignmentID int) ([]domain.ConsignmentLog, error) {
	d := s.h.Dialect()
	query := `SELECT idConsignmentLog, idConsignment, dDate, nActionType, sInfo, sAdditionalInfo, sUser, xsInsertUser, xRowVersion
		FROM dConsignmentLog WHERE idConsignment = ` + d.Placeholder(1) + ` ORDER BY dDate DESC, idConsignmentLog DESC`
	return queryList(ctx, s.h.Reader(), "consignment logs", 0, query, []any{consignmentID}, func(rows *sql.Rows) (domain.ConsignmentLog, error) {
		var entry domain.ConsignmentLog
		var dt sqlTime
		var actionInt int
		var rv []byte
		if err := scanNullSafe(rows,
			&entry.ID, &entry.ConsignmentID, &dt, &actionInt,
			&entry.Info, &entry.AdditionalInfo, &entry.User, &entry.InsertUser, &rv,
		); err != nil {
			return domain.ConsignmentLog{}, fmt.Errorf("scan: %w", err)
		}
		entry.Date = dt.t
		entry.ActionType = domain.ActionType(actionInt)
		entry.RowVersion = rv
		return entry, nil
	})
}

// CreateDocumentItem inserts a line item into dDocumentItem.
func (s *ConsignmentStore) CreateDocumentItem(
	ctx context.Context,
	tx *sql.Tx,
	it domain.DocumentItem,
	actor string,
) (domain.DocumentItem, error) {
	if err := it.Validate(); err != nil {
		return domain.DocumentItem{}, fmt.Errorf("validate document item: %w", err)
	}
	if strings.TrimSpace(it.GUID) == "" {
		it.GUID = uuid.NewString()
	}
	cols := "xidDocumentItem, sCompany, idDocument, fItemNumber, bDocumentItemOk, sPart, sIndex, " +
		"sPartDescription1, sPartDescription2, sPartDescription3, sPartDescription4, nPartType, " +
		"fQuantity, sQuantityUnit, fSplitQuantity"
	vals := []any{
		it.GUID, it.Company, it.DocumentID, it.ItemNumber, it.ItemOK, it.Part, it.Index,
		it.Description1, it.Description2, it.Description3, it.Description4, it.PartType,
		it.Quantity, it.QuantityUnit, it.SplitQuantity,
	}
	lastID, meta, err := execAuditedInsert(ctx, s.h, tx, "dDocumentItem", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.DocumentItem{}, err
	}
	it.ID = int(lastID)
	it.Audit = meta
	return it, nil
}

// ListDocumentItems returns all line items for documentID ordered by item ID.
func (s *ConsignmentStore) ListDocumentItems(ctx context.Context, documentID int) ([]domain.DocumentItem, error) {
	d := s.h.Dialect()
	query := `SELECT idDocumentItem, xidDocumentItem, sCompany, idDocument, fItemNumber, bDocumentItemOk,
		sPart, sIndex, sPartDescription1, sPartDescription2, sPartDescription3, sPartDescription4,
		nPartType, fQuantity, sQuantityUnit, fSplitQuantity,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM dDocumentItem WHERE idDocument = ` + d.Placeholder(1) + ` ORDER BY idDocumentItem ASC`
	//nolint:dupl // distinct SQL table (dDocumentItem) with identical 16-field scan arity to bAddress.
	return queryList(ctx, s.h.Reader(), "document items", 0, query, []any{documentID}, func(rows *sql.Rows) (domain.DocumentItem, error) {
		var it domain.DocumentItem
		err := scanWithAudit(rows, &it.Audit,
			&it.ID, &it.GUID, &it.Company, &it.DocumentID, &it.ItemNumber, &it.ItemOK,
			&it.Part, &it.Index, &it.Description1, &it.Description2, &it.Description3, &it.Description4,
			&it.PartType, &it.Quantity, &it.QuantityUnit, &it.SplitQuantity,
		)
		return it, err
	})
}

// CreateSerialNumber inserts a serial number into dDocumentItemSerialNumber.
func (s *ConsignmentStore) CreateSerialNumber(
	ctx context.Context,
	tx *sql.Tx,
	sn domain.DocumentItemSerialNumber,
	actor string,
) (domain.DocumentItemSerialNumber, error) {
	if err := sn.Validate(); err != nil {
		return domain.DocumentItemSerialNumber{}, fmt.Errorf("validate serial number: %w", err)
	}
	if strings.TrimSpace(sn.GUID) == "" {
		sn.GUID = uuid.NewString()
	}
	cols := "xidDocumentItemSerialNumber, xidDocumentItem, sSerialNumber, sSerialNumberII, sDescription, bCIP"
	vals := []any{sn.GUID, sn.DocumentItemGUID, sn.SerialNumber, sn.SerialNumberII, sn.Description, sn.CIP}
	_, meta, err := execAuditedInsert(ctx, s.h, tx, "dDocumentItemSerialNumber", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.DocumentItemSerialNumber{}, err
	}
	sn.Audit = meta
	return sn, nil
}

// ListSerialNumbers returns all serial numbers attached to documentItemGUID.
func (s *ConsignmentStore) ListSerialNumbers(
	ctx context.Context,
	documentItemGUID string,
) ([]domain.DocumentItemSerialNumber, error) {
	d := s.h.Dialect()
	query := `SELECT xidDocumentItemSerialNumber, xidDocumentItem, sSerialNumber, sSerialNumberII,
		sDescription, bCIP, xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM dDocumentItemSerialNumber WHERE xidDocumentItem = ` + d.Placeholder(1) + ` ORDER BY sSerialNumber ASC`
	return queryList(ctx, s.h.Reader(), "serial numbers", 0, query, []any{documentItemGUID}, func(rows *sql.Rows) (domain.DocumentItemSerialNumber, error) {
		var sn domain.DocumentItemSerialNumber
		var insT, chgT sqlTime
		var rv []byte
		if err := scanNullSafe(rows,
			&sn.GUID, &sn.DocumentItemGUID, &sn.SerialNumber, &sn.SerialNumberII,
			&sn.Description, &sn.CIP,
			&sn.Audit.InsertUser, &insT, &sn.Audit.Changed, &sn.Audit.ChangeUser, &chgT, &rv,
		); err != nil {
			return domain.DocumentItemSerialNumber{}, fmt.Errorf("scan: %w", err)
		}
		sn.Audit.InsertTime = insT.t
		sn.Audit.ChangeTime = chgT.ptr()
		sn.Audit.RowVersion = rv
		return sn, nil
	})
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanConsignment(rs rowScanner) (domain.Consignment, error) {
	var c domain.Consignment
	var consDate, insT, chgT sqlTime
	var stateStr string
	var rv []byte
	if err := scanNullSafe(rs,
		&c.ID, &c.GUID, &c.TableID, &c.Company, &c.ConsignmentNumber,
		&consDate, &stateStr, &c.MainDocumentID, &c.CustomerVATNumber, &c.CustomerAddressGUID,
		&c.DestinationCountry, &c.TradeType, &c.TradeCountry, &c.SupplierNumberGR, &c.SupplierNumberDR,
		&c.DocumentCount, &c.Audit.InsertUser, &insT, &c.Audit.Changed, &c.Audit.ChangeUser, &chgT, &rv,
	); err != nil {
		return domain.Consignment{}, err
	}
	c.ConsignmentDate = consDate.t
	c.State = domain.ConsignmentState(strings.TrimSpace(stateStr))
	c.Audit.InsertTime = insT.t
	c.Audit.ChangeTime = chgT.ptr()
	c.Audit.RowVersion = rv
	return c, nil
}
