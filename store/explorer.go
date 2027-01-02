package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
)

const (
	defaultBrowseLimit  = 100
	maxBrowseLimit      = 500
	maxSearchableCols   = 8
	topCountryLimit     = 10
	maxBrowseCellLength = 256
)

// TableBrowseRequest configures a paginated, read-only table browse query.
type TableBrowseRequest struct {
	TableName string
	Limit     int
	Offset    int
	Search    string
	SortBy    string
	SortDir   string
}

// TableBrowsePage holds one dynamically hydrated chunk of rows from any catalog table.
type TableBrowsePage struct {
	TableName  string     `json:"table_name"`
	Columns    []string   `json:"columns"`
	Rows       [][]string `json:"rows"`
	TotalRows  int64      `json:"total_rows"`
	Offset     int        `json:"offset"`
	Limit      int        `json:"limit"`
	NextOffset int        `json:"next_offset"`
	HasMore    bool       `json:"has_more"`
}

type tableColMeta struct {
	name   string
	isText bool
}

// BrowseTable streams a bounded, catalog-validated page of rows from any table in the database.
// Table and column names are strictly validated against the live database catalog before quoting.
func (s *MasterDataStore) BrowseTable(ctx context.Context, req TableBrowseRequest) (TableBrowsePage, error) {
	tableName := strings.TrimSpace(req.TableName)
	if tableName == "" {
		return TableBrowsePage{}, domain.ErrNotFound
	}
	colsMeta, err := s.loadLiveTableColumns(ctx, tableName)
	if err != nil {
		return TableBrowsePage{}, err
	}
	if len(colsMeta) == 0 {
		return TableBrowsePage{}, fmt.Errorf("%w: table %q", domain.ErrNotFound, tableName)
	}

	limit := req.Limit
	if limit <= 0 {
		limit = defaultBrowseLimit
	}
	if limit > maxBrowseLimit {
		limit = maxBrowseLimit
	}
	offset := max(req.Offset, 0)

	d := s.h.Dialect()
	colNames := make([]string, len(colsMeta))
	quotedCols := make([]string, len(colsMeta))
	allowedSort := make(map[string]string, len(colsMeta))
	textCols := make([]string, 0, maxSearchableCols)
	for i, cm := range colsMeta {
		colNames[i] = cm.name
		q := d.QuoteIdent(cm.name)
		quotedCols[i] = q
		allowedSort[strings.ToLower(cm.name)] = q
		if cm.isText && len(textCols) < maxSearchableCols {
			textCols = append(textCols, q)
		}
	}

	pb := paramBuilder{dialect: d}
	whereSQL := ""
	search := strings.TrimSpace(req.Search)
	if search != "" && len(textCols) > 0 {
		like := "%" + search + "%"
		preds := make([]string, 0, len(textCols))
		for _, tc := range textCols {
			preds = append(preds, tc+" LIKE "+pb.add(like))
		}
		whereSQL = " WHERE (" + strings.Join(preds, " OR ") + ")"
	}

	quotedTable := d.QuoteIdent(tableName)
	totalRows, err := s.countBrowseRows(ctx, tableName, quotedTable, whereSQL, pb.args)
	if err != nil {
		return TableBrowsePage{}, err
	}

	orderSQL := buildOrderBy(req.SortBy, req.SortDir, quotedCols[0], allowedSort)
	// Fetch limit+1 rows so HasMore is exact without needing an extra query.
	fetchCount := limit + 1
	pb.args = append(pb.args, fetchCount)
	limitIdx := len(pb.args)
	pb.args = append(pb.args, offset)
	offsetIdx := len(pb.args)

	query := "SELECT " + strings.Join(quotedCols, ", ") + " FROM " + quotedTable + whereSQL +
		" ORDER BY " + orderSQL + " " + d.LimitOffset(limitIdx, offsetIdx)

	rows, err := s.h.Reader().QueryContext(ctx, query, pb.args...)
	if err != nil {
		return TableBrowsePage{}, fmt.Errorf("browse table %q: %w", tableName, err)
	}
	defer func() { _ = rows.Close() }()

	resultRows, hasMore, err := scanBrowseRows(rows, len(colNames), limit, tableName)
	if err != nil {
		return TableBrowsePage{}, err
	}

	return TableBrowsePage{
		TableName:  tableName,
		Columns:    colNames,
		Rows:       resultRows,
		TotalRows:  totalRows,
		Offset:     offset,
		Limit:      limit,
		NextOffset: offset + len(resultRows),
		HasMore:    hasMore,
	}, nil
}

func scanBrowseRows(rows *sql.Rows, colCount, limit int, tableName string) ([][]string, bool, error) {
	rawVals := make([]any, colCount)
	ptrs := make([]any, colCount)
	for i := range colCount {
		ptrs[i] = &rawVals[i]
	}

	resultRows := make([][]string, 0, limit)
	hasMore := false
	for rows.Next() {
		if scanErr := rows.Scan(ptrs...); scanErr != nil {
			return nil, false, fmt.Errorf("scan browse row %q: %w", tableName, scanErr)
		}
		if len(resultRows) == limit {
			hasMore = true
			break
		}
		rowStr := make([]string, colCount)
		for i, v := range rawVals {
			rowStr[i] = formatBrowseCell(v)
		}
		resultRows = append(resultRows, rowStr)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, false, fmt.Errorf("iterate browse %q: %w", tableName, rErr)
	}
	return resultRows, hasMore, nil
}

func (s *MasterDataStore) loadLiveTableColumns(ctx context.Context, tableName string) ([]tableColMeta, error) {
	if s.h.Dialect() == db.DialectMSSQL {
		query := `SELECT c.COLUMN_NAME, c.DATA_TYPE
			FROM INFORMATION_SCHEMA.COLUMNS c
			JOIN sys.tables t ON t.name = c.TABLE_NAME
			WHERE c.TABLE_NAME = @p1
			ORDER BY c.ORDINAL_POSITION ASC`
		rows, err := s.h.Reader().QueryContext(ctx, query, tableName)
		if err != nil {
			return nil, fmt.Errorf("inspect mssql columns %q: %w", tableName, err)
		}
		defer func() { _ = rows.Close() }()
		var out []tableColMeta
		for rows.Next() {
			var name, dataType string
			if scanErr := rows.Scan(&name, &dataType); scanErr != nil {
				return nil, fmt.Errorf("scan mssql column %q: %w", tableName, scanErr)
			}
			dt := strings.ToLower(dataType)
			isText := strings.Contains(dt, "char") || strings.Contains(dt, "text")
			out = append(out, tableColMeta{name: name, isText: isText})
		}
		if rErr := rows.Err(); rErr != nil {
			return nil, fmt.Errorf("iterate mssql columns %q: %w", tableName, rErr)
		}
		return out, nil
	}

	var exists string
	err := s.h.Reader().QueryRowContext(
		ctx,
		`SELECT name FROM sqlite_master WHERE type='table' AND name = ?1`,
		tableName,
	).Scan(&exists)
	if err != nil {
		return nil, mapNotFound(err)
	}

	rows, err := s.h.Reader().QueryContext(ctx, "PRAGMA table_info("+db.DialectSQLite.QuoteIdent(exists)+")")
	if err != nil {
		return nil, fmt.Errorf("inspect sqlite columns %q: %w", tableName, err)
	}
	defer func() { _ = rows.Close() }()
	var out []tableColMeta
	for rows.Next() {
		var cid, notNull, pk int
		var name, colType string
		var dflt sql.NullString
		if scanErr := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); scanErr != nil {
			return nil, fmt.Errorf("scan sqlite column %q: %w", tableName, scanErr)
		}
		ct := strings.ToLower(colType)
		isText := ct == "" || strings.Contains(ct, "text") || strings.Contains(ct, "char")
		out = append(out, tableColMeta{name: name, isText: isText})
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate sqlite columns %q: %w", tableName, rErr)
	}
	return out, nil
}

func (s *MasterDataStore) countBrowseRows(
	ctx context.Context,
	tableName string,
	quotedTable string,
	whereSQL string,
	args []any,
) (int64, error) {
	// For unfiltered MSSQL tables (e.g. 457k-row bForwarderRouting), sys.partitions
	// returns the exact row count in O(1) without scanning the clustered index.
	if s.h.Dialect() == db.DialectMSSQL && whereSQL == "" {
		var cnt int64
		q := `SELECT COALESCE(SUM(p.rows), 0)
			FROM sys.tables t
			JOIN sys.partitions p ON t.object_id = p.object_id AND p.index_id IN (0, 1)
			WHERE t.name = @p1`
		if err := s.h.Reader().QueryRowContext(ctx, q, tableName).Scan(&cnt); err == nil {
			return cnt, nil
		}
	}
	var cnt int64
	if err := s.h.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM "+quotedTable+whereSQL, args...).Scan(&cnt); err != nil {
		return 0, fmt.Errorf("count rows %q: %w", tableName, err)
	}
	return cnt, nil
}

func formatBrowseCell(val any) string {
	switch v := val.(type) {
	case nil:
		return ""
	case string:
		if len(v) > maxBrowseCellLength {
			return v[:maxBrowseCellLength] + "…"
		}
		return v
	case []byte:
		if len(v) == mssqlGUIDLen {
			var b [mssqlGUIDLen]byte
			b[0], b[1], b[2], b[3] = v[3], v[2], v[1], v[0]
			b[4], b[5] = v[5], v[4]
			b[6], b[7] = v[7], v[6]
			copy(b[8:], v[8:])
			if u, err := uuid.FromBytes(b[:]); err == nil {
				return u.String()
			}
		}
		return "0x" + hex.EncodeToString(v)
	case time.Time:
		return v.UTC().Format(time.DateOnly)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return fmt.Sprint(v)
	}
}

// CountBucket represents one label/count slice in dashboard aggregate breakdowns.
type CountBucket struct {
	Code  string `json:"code"`
	Name  string `json:"name,omitempty"`
	Count int64  `json:"count"`
}

// DashboardStats holds server-aggregated consignment KPIs for instant dashboard rendering.
type DashboardStats struct {
	TotalConsignments int64         `json:"total_consignments"`
	ByState           []CountBucket `json:"by_state"`
	ByCompany         []CountBucket `json:"by_company"`
	ByCountry         []CountBucket `json:"by_country"`
}

// GetDashboardStats computes consignment volume breakdowns via fast GROUP BY queries.
func (s *MasterDataStore) GetDashboardStats(ctx context.Context, excludeCompanies ...string) (DashboardStats, error) {
	d := s.h.Dialect()
	pb := paramBuilder{dialect: d}
	whereSQL := ""
	if clause := buildNotInClause(&pb, "sCompany", excludeCompanies); clause != "" {
		whereSQL = " WHERE " + clause
	}

	var stats DashboardStats
	if err := s.h.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM dConsignment"+whereSQL, pb.args...).Scan(&stats.TotalConsignments); err != nil {
		return DashboardStats{}, fmt.Errorf("count consignments: %w", err)
	}

	byState, err := s.queryCountBuckets(ctx, "SELECT COALESCE(sState, ''), COUNT(*) FROM dConsignment"+whereSQL+" GROUP BY sState ORDER BY COUNT(*) DESC", pb.args...)
	if err != nil {
		return DashboardStats{}, fmt.Errorf("consignments by state: %w", err)
	}
	stats.ByState = byState

	companyNames, _ := s.ListCompanyNames(ctx)
	byCompany, err := s.queryCountBuckets(ctx, "SELECT COALESCE(sCompany, ''), COUNT(*) FROM dConsignment"+whereSQL+" GROUP BY sCompany ORDER BY COUNT(*) DESC", pb.args...)
	if err != nil {
		return DashboardStats{}, fmt.Errorf("consignments by company: %w", err)
	}
	for i := range byCompany {
		if name, ok := companyNames[strings.TrimSpace(byCompany[i].Code)]; ok {
			byCompany[i].Name = name
		}
	}
	stats.ByCompany = byCompany

	countryQuery := fmt.Sprintf("SELECT COALESCE(sDestinationCountry, ''), COUNT(*) FROM dConsignment%s GROUP BY sDestinationCountry ORDER BY COUNT(*) DESC LIMIT %d", whereSQL, topCountryLimit)
	if d == db.DialectMSSQL {
		countryQuery = fmt.Sprintf("SELECT TOP %d COALESCE(sDestinationCountry, ''), COUNT(*) FROM dConsignment%s GROUP BY sDestinationCountry ORDER BY COUNT(*) DESC", topCountryLimit, whereSQL)
	}
	byCountry, err := s.queryCountBuckets(ctx, countryQuery, pb.args...)
	if err != nil {
		return DashboardStats{}, fmt.Errorf("consignments by country: %w", err)
	}
	stats.ByCountry = byCountry
	return stats, nil
}

func (s *MasterDataStore) queryCountBuckets(ctx context.Context, query string, args ...any) ([]CountBucket, error) {
	return queryList(ctx, s.h.Reader(), "count buckets", topCountryLimit, query, args, func(rows *sql.Rows) (CountBucket, error) {
		var b CountBucket
		if err := scanNullSafe(rows, &b.Code, &b.Count); err != nil {
			return CountBucket{}, fmt.Errorf("scan: %w", err)
		}
		b.Code = strings.TrimSpace(b.Code)
		return b, nil
	})
}

func buildNotInClause(pb *paramBuilder, col string, vals []string) string {
	var cleaned []string
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			cleaned = append(cleaned, s)
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	placeholders := make([]string, len(cleaned))
	for i, v := range cleaned {
		placeholders[i] = pb.add(v)
	}
	return fmt.Sprintf("COALESCE(%s, '') NOT IN (%s)", col, strings.Join(placeholders, ","))
}

// TimelinePoint represents one calendar month ("YYYY-MM") of consignments stacked by state.
type TimelinePoint struct {
	Period string           `json:"period"`
	Counts map[string]int64 `json:"counts"`
	Total  int64            `json:"total"`
}

// GetConsignmentTimeline returns chronologically ordered monthly consignment counts
// stacked by state, optionally filtered by destination countries and/or states.
func (s *MasterDataStore) GetConsignmentTimeline(
	ctx context.Context,
	countries []string,
	states []string,
	excludeCompanies ...string,
) ([]TimelinePoint, error) {
	d := s.h.Dialect()
	periodExpr := "substr(dConsignmentDate, 1, 7)"
	if d == db.DialectMSSQL {
		periodExpr = "CONVERT(varchar(7), dConsignmentDate, 120)"
	}

	pb := paramBuilder{dialect: d}
	where := []string{"dConsignmentDate IS NOT NULL"}
	if clause := buildInClause(&pb, "sDestinationCountry", countries); clause != "" {
		where = append(where, clause)
	}
	if clause := buildInClause(&pb, "sState", states); clause != "" {
		where = append(where, clause)
	}
	if clause := buildNotInClause(&pb, "sCompany", excludeCompanies); clause != "" {
		where = append(where, clause)
	}

	query := "SELECT " + periodExpr + " AS period, COALESCE(sState, '') AS st, COUNT(*) " +
		"FROM dConsignment WHERE " + strings.Join(where, " AND ") +
		" GROUP BY " + periodExpr + ", COALESCE(sState, '') ORDER BY period ASC"

	rows, err := s.h.Reader().QueryContext(ctx, query, pb.args...)
	if err != nil {
		return nil, fmt.Errorf("query consignment timeline: %w", err)
	}
	defer func() { _ = rows.Close() }()

	byPeriod := make(map[string]*TimelinePoint)
	var order []string
	for rows.Next() {
		var period, st string
		var cnt int64
		if scanErr := scanNullSafe(rows, &period, &st, &cnt); scanErr != nil {
			return nil, fmt.Errorf("scan timeline row: %w", scanErr)
		}
		period = strings.TrimSpace(period)
		if period == "" {
			continue
		}
		st = strings.TrimSpace(st)
		if st == "" {
			st = "UNSET"
		}
		pt, ok := byPeriod[period]
		if !ok {
			pt = &TimelinePoint{Period: period, Counts: make(map[string]int64)}
			byPeriod[period] = pt
			order = append(order, period)
		}
		pt.Counts[st] += cnt
		pt.Total += cnt
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate timeline: %w", rErr)
	}

	out := make([]TimelinePoint, 0, len(order))
	for _, p := range order {
		out = append(out, *byPeriod[p])
	}
	return out, nil
}

func buildInClause(pb *paramBuilder, col string, vals []string) string {
	clean := make([]string, 0, len(vals))
	for _, v := range vals {
		t := strings.TrimSpace(v)
		if t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		return ""
	}
	placeholders := make([]string, 0, len(clean))
	for _, v := range clean {
		placeholders = append(placeholders, pb.add(v))
	}
	return col + " IN (" + strings.Join(placeholders, ", ") + ")"
}

// ConsignmentFacets holds complete DB-wide distinct values & counts for column filter dropdowns.
type ConsignmentFacets struct {
	Companies []CountBucket `json:"companies"`
	Countries []CountBucket `json:"countries"`
	States    []CountBucket `json:"states"`
}

// GetConsignmentFacets returns all distinct companies, destination countries, and states
// across the entire dConsignment table (unbounded by pagination).
func (s *MasterDataStore) GetConsignmentFacets(ctx context.Context, excludeCompanies ...string) (ConsignmentFacets, error) {
	var f ConsignmentFacets
	companyNames, _ := s.ListCompanyNames(ctx)

	pb := paramBuilder{dialect: s.h.Dialect()}
	where := ""
	if clause := buildNotInClause(&pb, "sCompany", excludeCompanies); clause != "" {
		where = " WHERE " + clause
	}

	companies, err := s.queryCountBuckets(ctx, `SELECT COALESCE(sCompany, ''), COUNT(*) FROM dConsignment`+where+` GROUP BY sCompany ORDER BY COUNT(*) DESC`, pb.args...)
	if err != nil {
		return ConsignmentFacets{}, fmt.Errorf("facets companies: %w", err)
	}
	for i := range companies {
		if name, ok := companyNames[strings.TrimSpace(companies[i].Code)]; ok {
			companies[i].Name = name
		}
	}
	f.Companies = companies

	countries, err := s.queryCountBuckets(ctx, `SELECT COALESCE(sDestinationCountry, ''), COUNT(*) FROM dConsignment`+where+` GROUP BY sDestinationCountry ORDER BY COUNT(*) DESC`, pb.args...)
	if err != nil {
		return ConsignmentFacets{}, fmt.Errorf("facets countries: %w", err)
	}
	f.Countries = countries

	states, err := s.queryCountBuckets(ctx, `SELECT COALESCE(sState, ''), COUNT(*) FROM dConsignment`+where+` GROUP BY sState ORDER BY COUNT(*) DESC`, pb.args...)
	if err != nil {
		return ConsignmentFacets{}, fmt.Errorf("facets states: %w", err)
	}
	f.States = states
	return f, nil
}

// CustomerSummary aggregates a distinct customer company and address from bAddress.
type CustomerSummary struct {
	ID              int64  `json:"id,omitempty"`
	Name            string `json:"name"`
	Street          string `json:"street"`
	Zip             string `json:"zip"`
	City            string `json:"city"`
	Country         string `json:"country"`
	RecordCount     int64  `json:"record_count"`
	ExactOrderCount int64  `json:"exact_order_count,omitempty"`
	AliasCount      int    `json:"alias_count,omitempty"`
	CanonicalID     int64  `json:"canonical_id,omitempty"`
	CanonicalName   string `json:"canonical_name,omitempty"`
	AliasReason     string `json:"alias_reason,omitempty"`
}

// ListCustomers returns distinct customer companies and addresses (sType IN ('D','I'))
// ordered by distinct document/order count descending, with optional substring search.
func (s *MasterDataStore) ListCustomers(
	ctx context.Context,
	search string,
	limit int,
	offset int,
) ([]CustomerSummary, error) {
	if limit <= 0 || limit > maxBrowseLimit {
		limit = defaultBrowseLimit
	}
	offset = max(offset, 0)
	d := s.h.Dialect()
	pb := paramBuilder{dialect: d}

	countryExpr := "''"
	if d == db.DialectMSSQL {
		countryExpr = "COALESCE(sCountry, '')"
	}

	where := []string{
		"sType IN ('D', 'I')",
		"sName1 IS NOT NULL",
		"sName1 <> ''",
	}
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		p1 := pb.add(like)
		p2 := pb.add(like)
		p3 := pb.add(like)
		p4 := pb.add(like)
		cond := "(sName1 LIKE " + p1 + " OR sCity LIKE " + p2 + " OR sZip LIKE " + p3 + " OR sStreet1 LIKE " + p4
		if d == db.DialectMSSQL {
			p5 := pb.add(like)
			cond += " OR sCountry LIKE " + p5
		}
		cond += ")"
		where = append(where, cond)
	}

	pb.args = append(pb.args, limit)
	limitIdx := len(pb.args)
	pb.args = append(pb.args, offset)
	offsetIdx := len(pb.args)

	query := `SELECT sName1, COALESCE(sStreet1, ''), COALESCE(sZip, ''), COALESCE(sCity, ''), ` + countryExpr + `, COUNT(DISTINCT xidOwner) AS cnt
		FROM bAddress WHERE ` + strings.Join(where, " AND ") +
		` GROUP BY sName1, COALESCE(sStreet1, ''), COALESCE(sZip, ''), COALESCE(sCity, ''), ` + countryExpr +
		` ORDER BY sName1 ASC, cnt DESC ` + d.LimitOffset(limitIdx, offsetIdx)

	return queryList(ctx, s.h.Reader(), "customers", limit, query, pb.args, func(rows *sql.Rows) (CustomerSummary, error) {
		var cs CustomerSummary
		if err := scanNullSafe(rows, &cs.Name, &cs.Street, &cs.Zip, &cs.City, &cs.Country, &cs.RecordCount); err != nil {
			return CustomerSummary{}, fmt.Errorf("scan: %w", err)
		}
		cs.Name = strings.TrimSpace(cs.Name)
		cs.Street = strings.TrimSpace(cs.Street)
		cs.Zip = strings.TrimSpace(cs.Zip)
		cs.City = strings.TrimSpace(cs.City)
		cs.Country = strings.TrimSpace(cs.Country)
		return cs, nil
	})
}

// ListCustomerOrders returns recent consignments associated with a customer's name/city/zip.
func (s *MasterDataStore) ListCustomerOrders(
	ctx context.Context,
	name string,
	city string,
	zip string,
	limit int,
) ([]domain.Consignment, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return []domain.Consignment{}, nil
	}
	if limit <= 0 || limit > maxBrowseLimit {
		limit = defaultBrowseLimit
	}
	d := s.h.Dialect()
	pb := paramBuilder{dialect: d}

	addrConds := []string{
		"a.sType IN ('D', 'I')",
		"a.sName1 = " + pb.add(name),
	}
	if c := strings.TrimSpace(city); c != "" {
		addrConds = append(addrConds, "COALESCE(a.sCity, '') = "+pb.add(c))
	}
	if z := strings.TrimSpace(zip); z != "" {
		addrConds = append(addrConds, "COALESCE(a.sZip, '') = "+pb.add(z))
	}

	pb.args = append(pb.args, limit)
	limitIdx := len(pb.args)
	pb.args = append(pb.args, 0)
	offsetIdx := len(pb.args)

	// Match consignments via dDocument.xidDocument = bAddress.xidOwner (MSSQL legacy link)
	// or direct bAddress.xidOwner = dConsignment.xidConsignment / xidGRCustomerAddress.
	matchSubquery := `SELECT a.xidOwner FROM bAddress a WHERE ` + strings.Join(addrConds, " AND ")
	if d == db.DialectMSSQL {
		query := `SELECT DISTINCT c.idConsignment, c.xidConsignment, c.sTableId, c.sCompany, c.nConsignmentNumber,
			c.dConsignmentDate, c.sState, c.idMainDocument, c.sGRCustomerVATNumber, c.xidGRCustomerAddress,
			c.sDestinationCountry, c.sTradeType, c.sTradeCountry, c.sGRSupplierNumber, c.sDRSupplierNumber,
			c.nDocuments, c.xsInsertUser, c.xdInsertTime, c.xbChanged, c.xsChangeUser, c.xdChangeTime, c.xRowVersion
			FROM dConsignment c
			LEFT JOIN dDocument doc ON doc.idDocument = c.idMainDocument
			WHERE doc.xidDocument IN (` + matchSubquery + `)
			   OR c.xidConsignment IN (` + matchSubquery + `)
			ORDER BY c.dConsignmentDate DESC, c.idConsignment DESC ` + d.LimitOffset(limitIdx, offsetIdx)
		return queryList(ctx, s.h.Reader(), "customer orders", limit, query, pb.args, func(rows *sql.Rows) (domain.Consignment, error) {
			return scanConsignment(rows)
		})
	}

	query := `SELECT DISTINCT c.idConsignment, c.xidConsignment, c.sTableId, c.sCompany, c.nConsignmentNumber,
		c.dConsignmentDate, c.sState, c.idMainDocument, c.sGRCustomerVATNumber, c.xidGRCustomerAddress,
		c.sDestinationCountry, c.sTradeType, c.sTradeCountry, c.sGRSupplierNumber, c.sDRSupplierNumber,
		c.nDocuments, c.xsInsertUser, c.xdInsertTime, c.xbChanged, c.xsChangeUser, c.xdChangeTime, c.xRowVersion
		FROM dConsignment c
		WHERE c.xidConsignment IN (` + matchSubquery + `)
		ORDER BY c.dConsignmentDate DESC, c.idConsignment DESC ` + d.LimitOffset(limitIdx, offsetIdx)
	return queryList(ctx, s.h.Reader(), "customer orders", limit, query, pb.args, func(rows *sql.Rows) (domain.Consignment, error) {
		return scanConsignment(rows)
	})
}

// ConsignmentShippingMetrics holds weight, service tariff, and freight cost from dConsignment.
type ConsignmentShippingMetrics struct {
	GrossWeightKG   float64
	Service         string
	FreightCost     string
	FreightCurrency string
}

// GetConsignmentShippingMetrics reads gross weight, cargo tariff, and freight cost
// from dConsignment for consignmentID.
func (s *MasterDataStore) GetConsignmentShippingMetrics(ctx context.Context, consignmentID int) (ConsignmentShippingMetrics, error) {
	if consignmentID <= 0 {
		return ConsignmentShippingMetrics{}, nil
	}
	pb := paramBuilder{dialect: s.h.Dialect()}
	idParam := pb.add(consignmentID)
	castType := "VARCHAR(32)"
	if s.h.Dialect() == db.DialectSQLite {
		castType = "TEXT"
	}
	query := fmt.Sprintf(`
		SELECT
			COALESCE(CAST(fGrossWeight AS %s), ''),
			COALESCE(sCargoTariff, ''),
			COALESCE(CAST(fFreightCostManual AS %s), ''),
			COALESCE(CAST(fFreightCost AS %s), ''),
			COALESCE(CAST(fFreightCostCustomer AS %s), ''),
			COALESCE(sCurrencyISOFC, '')
		FROM dConsignment
		WHERE idConsignment = %s`, castType, castType, castType, castType, idParam)

	var grossStr, tariff, costManual, costBase, costCust, curr string
	if err := s.h.Reader().QueryRowContext(ctx, query, pb.args...).Scan(
		&grossStr, &tariff, &costManual, &costBase, &costCust, &curr,
	); err != nil {
		return ConsignmentShippingMetrics{}, fmt.Errorf("query consignment shipping metrics %d: %w", consignmentID, err)
	}

	var out ConsignmentShippingMetrics
	if w, err := strconv.ParseFloat(strings.TrimSpace(grossStr), 64); err == nil && w > 0 {
		out.GrossWeightKG = w
	}
	out.Service = strings.TrimSpace(tariff)
	out.FreightCurrency = strings.TrimSpace(curr)
	for _, cand := range []string{costManual, costBase, costCust} {
		trimmed := strings.TrimSpace(cand)
		if v, err := strconv.ParseFloat(trimmed, 64); err == nil && v > 0 {
			out.FreightCost = trimmed
			break
		}
	}
	return out, nil
}
