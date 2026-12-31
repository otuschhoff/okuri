package migrate

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/db"
)

const (
	// DefaultBatchSize is the number of rows committed per SQLite transaction during bulk/delta sync.
	DefaultBatchSize = 1000

	// SyncStatusPending indicates a table has been initialized but not yet synced.
	SyncStatusPending = "pending"
	// SyncStatusSynced indicates initial bulk copy completed and incremental delta sync is active.
	SyncStatusSynced = "synced"
)

// TableSyncResult summarizes one bulk or incremental delta sync pass for a single table.
type TableSyncResult struct {
	TableName      string `json:"table_name"`
	Mode           string `json:"mode"` // "bulk" or "delta"
	RowsUpserted   int64  `json:"rows_upserted"`
	TotalTargetRow int64  `json:"total_target_rows"`
	Status         string `json:"status"`
}

type syncCheckpoint struct {
	lastRowVersion []byte
	lastChangeTime string
	rowsCopied     int64
	status         string
}

// Syncer performs full-schema initialization, resumable bulk copy, and online incremental
// delta sync of all source user tables (active and dormant) into pure-Go SQLite.
type Syncer struct {
	src       *db.Handle
	dst       *db.Handle
	batchSize int
	now       func() time.Time
}

// NewSyncer constructs a [Syncer] copying from src into dst.
func NewSyncer(src, dst *db.Handle, batchSize int) *Syncer {
	if batchSize <= 0 {
		batchSize = DefaultBatchSize
	}
	return &Syncer{
		src:       src,
		dst:       dst,
		batchSize: batchSize,
		now:       time.Now,
	}
}

// Source returns the source database handle.
func (s *Syncer) Source() *db.Handle {
	return s.src
}

// Target returns the target SQLite database handle.
func (s *Syncer) Target() *db.Handle {
	return s.dst
}

// Init introspects every user table in src, creates the target SQLite schema and indexes,
// and records lossless source type metadata in _okuri_schema_meta.
func (s *Syncer) Init(ctx context.Context) ([]TableSchema, error) {
	if err := InitTargetCatalog(ctx, s.dst); err != nil {
		return nil, err
	}
	tables, err := IntrospectSchema(ctx, s.src)
	if err != nil {
		return nil, fmt.Errorf("introspect source schema: %w", err)
	}
	for _, tbl := range tables {
		tableDDL, idxDDLs := BuildSQLiteDDL(tbl)
		if _, execErr := s.dst.Writer().ExecContext(ctx, tableDDL); execErr != nil {
			return nil, fmt.Errorf("create target table %q: %w", tbl.Name, execErr)
		}
		for _, idxDDL := range idxDDLs {
			if _, execErr := s.dst.Writer().ExecContext(ctx, idxDDL); execErr != nil {
				return nil, fmt.Errorf("create target index on %q: %w", tbl.Name, execErr)
			}
		}
		if _, stErr := s.dst.Writer().ExecContext(
			ctx,
			`INSERT OR IGNORE INTO _okuri_sync_state (table_name, status) VALUES (?1, ?2)`,
			tbl.Name,
			SyncStatusPending,
		); stErr != nil {
			return nil, fmt.Errorf("seed sync state %q: %w", tbl.Name, stErr)
		}
	}
	if err := RecordSchemaMeta(ctx, s.dst, tables); err != nil {
		return nil, err
	}
	return tables, nil
}

// SyncAll introspects and syncs every source table (active and dormant) into dst.
func (s *Syncer) SyncAll(ctx context.Context) ([]TableSyncResult, error) {
	tables, err := IntrospectSchema(ctx, s.src)
	if err != nil {
		return nil, fmt.Errorf("introspect tables for sync: %w", err)
	}
	results := make([]TableSyncResult, 0, len(tables))
	for _, tbl := range tables {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return results, fmt.Errorf("sync cancelled: %w", ctxErr)
		}
		res, syncErr := s.SyncTable(ctx, tbl)
		if syncErr != nil {
			return results, syncErr
		}
		results = append(results, res)
	}
	return results, nil
}

// SyncTable executes a resumable bulk copy (if pending) or an incremental delta pass (if synced) for tbl.
func (s *Syncer) SyncTable(ctx context.Context, tbl TableSchema) (TableSyncResult, error) {
	cp, err := s.loadCheckpoint(ctx, tbl.Name)
	if err != nil {
		return TableSyncResult{}, err
	}

	mode := "bulk"
	var query string
	var args []any

	switch {
	case cp.status == SyncStatusSynced && tbl.HasRowVersion && len(cp.lastRowVersion) > 0:
		mode = "delta"
		query, args = buildDeltaRowVersionQuery(s.src.Dialect(), tbl, cp.lastRowVersion)
	case cp.status == SyncStatusSynced && tbl.ChangeTimeCol != "" && cp.lastChangeTime != "":
		mode = "delta"
		query, args = buildDeltaChangeTimeQuery(s.src.Dialect(), tbl, cp.lastChangeTime)
	default:
		query = buildFullSelectQuery(s.src.Dialect(), tbl)
	}

	rows, err := s.src.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return TableSyncResult{}, fmt.Errorf("query source %q (%s): %w", tbl.Name, mode, err)
	}
	defer func() { _ = rows.Close() }()

	upserted, maxRV, maxCT, err := s.streamUpsertBatches(ctx, tbl, rows, cp.lastRowVersion, cp.lastChangeTime)
	if err != nil {
		return TableSyncResult{}, err
	}
	if iterErr := rows.Err(); iterErr != nil {
		return TableSyncResult{}, fmt.Errorf("iterate source %q: %w", tbl.Name, iterErr)
	}

	totalTarget, err := countRows(ctx, s.dst, tbl.Name)
	if err != nil {
		return TableSyncResult{}, err
	}
	if err := s.saveCheckpoint(ctx, tbl.Name, maxRV, maxCT, totalTarget, SyncStatusSynced); err != nil {
		return TableSyncResult{}, err
	}

	return TableSyncResult{
		TableName:      tbl.Name,
		Mode:           mode,
		RowsUpserted:   upserted,
		TotalTargetRow: totalTarget,
		Status:         SyncStatusSynced,
	}, nil
}

func (s *Syncer) streamUpsertBatches(
	ctx context.Context,
	tbl TableSchema,
	rows *sql.Rows,
	initRV []byte,
	initCT string,
) (int64, []byte, string, error) {
	colCount := len(tbl.Columns)
	rvIdx, ctIdx := findTrackingColumnIndexes(tbl)
	upsertSQL := buildSQLiteUpsertSQL(tbl)

	var totalUpserted int64
	maxRV := bytes.Clone(initRV)
	maxCT := initCT
	batch := make([][]any, 0, s.batchSize)

	for rows.Next() {
		norm, scanErr := scanNormalizedRow(rows, tbl.Columns, colCount)
		if scanErr != nil {
			return totalUpserted, maxRV, maxCT, fmt.Errorf("scan source %q: %w", tbl.Name, scanErr)
		}
		maxRV, maxCT = advanceWatermarks(norm, rvIdx, ctIdx, maxRV, maxCT)

		batch = append(batch, norm)
		if len(batch) >= s.batchSize {
			if err := s.flushUpsertBatch(ctx, tbl.Name, upsertSQL, batch); err != nil {
				return totalUpserted, maxRV, maxCT, err
			}
			totalUpserted += int64(len(batch))
			batch = batch[:0]
		}
	}

	if len(batch) > 0 {
		if err := s.flushUpsertBatch(ctx, tbl.Name, upsertSQL, batch); err != nil {
			return totalUpserted, maxRV, maxCT, err
		}
		totalUpserted += int64(len(batch))
	}
	return totalUpserted, maxRV, maxCT, nil
}

func (s *Syncer) flushUpsertBatch(ctx context.Context, tableName, upsertSQL string, batch [][]any) error {
	if err := db.WithTx(ctx, s.dst.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		stmt, prepErr := tx.PrepareContext(txCtx, upsertSQL)
		if prepErr != nil {
			return fmt.Errorf("prepare upsert %q: %w", tableName, prepErr)
		}
		defer func() { _ = stmt.Close() }()
		for _, rec := range batch {
			if _, execErr := stmt.ExecContext(txCtx, rec...); execErr != nil {
				return fmt.Errorf("upsert row in %q: %w", tableName, execErr)
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("flush batch %q: %w", tableName, err)
	}
	return nil
}

func scanNormalizedRow(rows *sql.Rows, cols []ColumnMeta, colCount int) ([]any, error) {
	raw := make([]any, colCount)
	ptrs := make([]any, colCount)
	for i := range colCount {
		ptrs[i] = &raw[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	norm := make([]any, colCount)
	for i, col := range cols {
		norm[i] = normalizeValueForSQLite(raw[i], col)
	}
	return norm, nil
}

func advanceWatermarks(norm []any, rvIdx, ctIdx int, maxRV []byte, maxCT string) ([]byte, string) {
	if rvIdx >= 0 {
		if rvBytes, ok := norm[rvIdx].([]byte); ok && bytes.Compare(rvBytes, maxRV) > 0 {
			maxRV = bytes.Clone(rvBytes)
		}
	}
	if ctIdx >= 0 {
		if ctStr, ok := norm[ctIdx].(string); ok && ctStr > maxCT {
			maxCT = ctStr
		}
	}
	return maxRV, maxCT
}

func (s *Syncer) loadCheckpoint(ctx context.Context, tableName string) (syncCheckpoint, error) {
	var cp syncCheckpoint
	var rv []byte
	err := s.dst.Reader().QueryRowContext(
		ctx,
		`SELECT last_rowversion, last_change_time, rows_copied, status FROM _okuri_sync_state WHERE table_name = ?1`,
		tableName,
	).Scan(&rv, &cp.lastChangeTime, &cp.rowsCopied, &cp.status)
	if errors.Is(err, sql.ErrNoRows) {
		return syncCheckpoint{status: SyncStatusPending}, nil
	}
	if err != nil {
		return syncCheckpoint{}, fmt.Errorf("load sync checkpoint %q: %w", tableName, err)
	}
	cp.lastRowVersion = rv
	return cp, nil
}

func (s *Syncer) saveCheckpoint(
	ctx context.Context,
	tableName string,
	rv []byte,
	changeTime string,
	rowsCopied int64,
	status string,
) error {
	_, err := s.dst.Writer().ExecContext(
		ctx,
		`INSERT OR REPLACE INTO _okuri_sync_state
			(table_name, last_rowversion, last_change_time, rows_copied, status, synced_at)
		 VALUES (?1, ?2, ?3, ?4, ?5, ?6)`,
		tableName, rv, changeTime, rowsCopied, status, s.now().UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return fmt.Errorf("save sync checkpoint %q: %w", tableName, err)
	}
	return nil
}

func quoteSourceTable(d db.Dialect, tbl TableSchema) string {
	if d == db.DialectMSSQL && strings.TrimSpace(tbl.Schema) != "" {
		return d.QuoteIdent(tbl.Schema) + "." + d.QuoteIdent(tbl.Name)
	}
	return d.QuoteIdent(tbl.Name)
}

func buildFullSelectQuery(d db.Dialect, tbl TableSchema) string {
	cols := quotedColumns(d, tbl.Columns)
	return "SELECT " + strings.Join(cols, ", ") + " FROM " + quoteSourceTable(d, tbl) + orderByClause(d, tbl)
}

func buildDeltaRowVersionQuery(d db.Dialect, tbl TableSchema, lastRV []byte) (string, []any) {
	cols := quotedColumns(d, tbl.Columns)
	rvCol := d.QuoteIdent(rowVersionName)
	q := "SELECT " + strings.Join(cols, ", ") + " FROM " + quoteSourceTable(d, tbl) +
		" WHERE " + rvCol + " > " + d.Placeholder(1) + " ORDER BY " + rvCol + " ASC"
	return q, []any{lastRV}
}

func buildDeltaChangeTimeQuery(d db.Dialect, tbl TableSchema, lastCT string) (string, []any) {
	cols := quotedColumns(d, tbl.Columns)
	ctCol := d.QuoteIdent(tbl.ChangeTimeCol)
	q := "SELECT " + strings.Join(cols, ", ") + " FROM " + quoteSourceTable(d, tbl) +
		" WHERE " + ctCol + " >= " + d.Placeholder(1) + " ORDER BY " + ctCol + " ASC"
	return q, []any{lastCT}
}

func buildSQLiteUpsertSQL(tbl TableSchema) string {
	cols := quotedColumns(db.DialectSQLite, tbl.Columns)
	placeholders := make([]string, len(tbl.Columns))
	for i := range tbl.Columns {
		placeholders[i] = db.DialectSQLite.Placeholder(i + 1)
	}
	return "INSERT OR REPLACE INTO " + db.DialectSQLite.QuoteIdent(tbl.Name) +
		" (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(placeholders, ", ") + ")"
}

func quotedColumns(d db.Dialect, cols []ColumnMeta) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, d.QuoteIdent(c.Name))
	}
	return out
}

func orderByClause(d db.Dialect, tbl TableSchema) string {
	keys := tbl.PrimaryKey
	if len(keys) == 0 {
		keys = make([]string, 0, len(tbl.Columns))
		for _, c := range tbl.Columns {
			keys = append(keys, c.Name)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(keys))
	for _, k := range keys {
		quoted = append(quoted, d.QuoteIdent(k)+" ASC")
	}
	return " ORDER BY " + strings.Join(quoted, ", ")
}

func findTrackingColumnIndexes(tbl TableSchema) (int, int) {
	rvIdx, ctIdx := -1, -1
	for i, c := range tbl.Columns {
		if strings.EqualFold(c.Name, rowVersionName) {
			rvIdx = i
		}
		if tbl.ChangeTimeCol != "" && strings.EqualFold(c.Name, tbl.ChangeTimeCol) {
			ctIdx = i
		}
	}
	return rvIdx, ctIdx
}

func normalizeValueForSQLite(val any, col ColumnMeta) any {
	switch v := val.(type) {
	case nil:
		return nil
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano)
	case []byte:
		if MapSourceTypeToSQLite(col.SourceType) == "TEXT" {
			return string(v)
		}
		return bytes.Clone(v)
	case bool:
		if v {
			return int64(1)
		}
		return int64(0)
	default:
		return v
	}
}

func countRows(ctx context.Context, h *db.Handle, tableName string) (int64, error) {
	var cnt int64
	q := "SELECT COUNT(*) FROM " + h.Dialect().QuoteIdent(tableName)
	if err := h.Reader().QueryRowContext(ctx, q).Scan(&cnt); err != nil {
		return 0, fmt.Errorf("count rows %q: %w", tableName, err)
	}
	return cnt, nil
}
