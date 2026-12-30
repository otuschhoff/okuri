// Package store implements dual-dialect (SQL Server and pure-Go SQLite)
// parameterized, explicit-column repositories for the 13 active legacy dispatch,
// packing, master-data, forwarder-routing, and preference-calculation tables.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/internal/textutil"
)

const (
	// DefaultPageLimit is used when a caller omits or supplies a non-positive page size.
	DefaultPageLimit = 50
	// MaxPageLimit bounds list queries to protect database and heap memory.
	MaxPageLimit = 500

	sqlDateLayout      = "2006-01-02"
	sqlTimestampLayout = time.RFC3339Nano
	auditInsertCols    = ", xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime"
	rowVersionCol      = ", xRowVersion"
)

// PageRequest specifies bounded offset pagination and optional sorting.
type PageRequest struct {
	Limit   int
	Offset  int
	SortBy  string
	SortDir string
}

func (p PageRequest) normalize() (int, int) {
	limit := p.Limit
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	if limit > MaxPageLimit {
		limit = MaxPageLimit
	}
	offset := max(p.Offset, 0)
	return limit, offset
}

func buildOrderBy(sortBy, sortDir, defaultCol string, allowed map[string]string) string {
	col, ok := allowed[strings.ToLower(strings.TrimSpace(sortBy))]
	if !ok {
		col = defaultCol
	}
	dir := "ASC"
	if strings.EqualFold(strings.TrimSpace(sortDir), "desc") {
		dir = "DESC"
	}
	return col + " " + dir
}

// querier abstracts [*sql.DB] and [*sql.Tx] so store methods work both standalone and inside [db.WithTx].
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

//nolint:ireturn // internal helper selecting *sql.Tx or *sql.DB as querier.
func execTarget(h *db.Handle, tx *sql.Tx) querier {
	if tx != nil {
		return tx
	}
	return h.Writer()
}

func truncateAuditUser(actor string) string {
	clean := textutil.SingleLineUTF8(actor, domain.MaxAuditUserLen)
	if clean == "" {
		return "system"
	}
	return clean
}

func formatTimeParam(d db.Dialect, t time.Time) any {
	if d == db.DialectSQLite {
		return t.UTC().Format(sqlTimestampLayout)
	}
	return t.UTC()
}

func formatDateParam(d db.Dialect, t time.Time) any {
	if d == db.DialectSQLite {
		return t.UTC().Format(sqlDateLayout)
	}
	return t.UTC()
}

func formatNullableDateParam(d db.Dialect, t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return formatDateParam(d, *t)
}

// sqlTime scans either a native [time.Time] (MSSQL) or ISO-8601 string/[]byte (SQLite).
type sqlTime struct {
	t     time.Time
	valid bool
}

func (st *sqlTime) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		st.t = time.Time{}
		st.valid = false
		return nil
	case time.Time:
		st.t = v.UTC()
		st.valid = true
		return nil
	case string:
		return st.parseString(v)
	case []byte:
		return st.parseString(string(v))
	default:
		return fmt.Errorf("unsupported sql time type %T", src)
	}
}

func (st *sqlTime) parseString(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		st.t = time.Time{}
		st.valid = false
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", sqlDateLayout} {
		if parsed, err := time.Parse(layout, s); err == nil {
			st.t = parsed.UTC()
			st.valid = true
			return nil
		}
	}
	return fmt.Errorf("parse sql time %q", raw)
}

func (st sqlTime) ptr() *time.Time {
	if !st.valid {
		return nil
	}
	cp := st.t
	return &cp
}

func checkOptimisticUpdate(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n == 0 {
		return domain.ErrConflict
	}
	return nil
}

func mapNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrNotFound
	}
	return err
}

type paramBuilder struct {
	dialect db.Dialect
	args    []any
}

func (pb *paramBuilder) add(v any) string {
	pb.args = append(pb.args, v)
	return pb.dialect.Placeholder(len(pb.args))
}

func (pb *paramBuilder) addAll(vals ...any) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, pb.add(v))
	}
	return out
}

// execAuditedInsert appends universal audit columns (and SQLite xRowVersion),
// executes the INSERT statement, and returns the generated int64 ID (if any) and [domain.AuditMeta].
func execAuditedInsert(
	ctx context.Context,
	h *db.Handle,
	tx *sql.Tx,
	table string,
	cols string,
	values []any,
	now time.Time,
	actor string,
) (int64, domain.AuditMeta, error) {
	d := h.Dialect()
	user := truncateAuditUser(actor)
	rv := db.NextRowVersion(nil)

	pb := paramBuilder{dialect: d}
	placeholders := pb.addAll(values...)
	placeholders = append(placeholders,
		pb.add(user),
		pb.add(formatTimeParam(d, now)),
		pb.add(false),
		pb.add(""),
		pb.add(nil),
	)
	fullCols := cols + auditInsertCols
	if d == db.DialectSQLite {
		fullCols += rowVersionCol
		placeholders = append(placeholders, pb.add([]byte(rv)))
	}

	query := "INSERT INTO " + table + " (" + fullCols + ") VALUES (" + strings.Join(placeholders, ", ") + ")"
	res, err := execTarget(h, tx).ExecContext(ctx, query, pb.args...)
	if err != nil {
		return 0, domain.AuditMeta{}, fmt.Errorf("insert %s: %w", table, err)
	}
	var lastID int64
	if d == db.DialectSQLite {
		if id, idErr := res.LastInsertId(); idErr == nil {
			lastID = id
		}
	}
	return lastID, domain.AuditMeta{InsertUser: user, InsertTime: now, RowVersion: rv}, nil
}

// queryList executes a SELECT query, scans each row with scanFn, closes rows, and checks rows.Err.
func queryList[T any](
	ctx context.Context,
	reader *sql.DB,
	label string,
	capHint int,
	query string,
	args []any,
	scanFn func(rows *sql.Rows) (T, error),
) ([]T, error) {
	rows, err := reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", label, err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]T, 0, max(capHint, 0))
	for rows.Next() {
		item, scanErr := scanFn(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan %s: %w", label, scanErr)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s: %w", label, err)
	}
	return out, nil
}

type auditScan struct {
	insT sqlTime
	chgT sqlTime
	rv   []byte
}

func (a *auditScan) apply(meta *domain.AuditMeta) {
	meta.InsertTime = a.insT.t
	meta.ChangeTime = a.chgT.ptr()
	meta.RowVersion = a.rv
}

func scanWithAudit(rs rowScanner, meta *domain.AuditMeta, fields ...any) error {
	var au auditScan
	dest := make([]any, 0, len(fields)+6)
	dest = append(dest, fields...)
	dest = append(dest, &meta.InsertUser, &au.insT, &meta.Changed, &meta.ChangeUser, &au.chgT, &au.rv)
	if err := rs.Scan(dest...); err != nil {
		return fmt.Errorf("scan row: %w", err)
	}
	au.apply(meta)
	return nil
}
