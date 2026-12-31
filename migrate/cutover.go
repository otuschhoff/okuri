package migrate

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"

	tblxexport "github.com/otuschhoff/tblx/export"

	"github.com/otuschhoff/okuri/db"
)

// DrainController pauses and resumes live HTTP mutations during a controlled cutover.
type DrainController interface {
	SetReadOnly(enabled bool)
}

// CutoverOptions configures [Cutover].
type CutoverOptions struct {
	BackupPath string
	Drain      DrainController
	SwitchMode func(ctx context.Context) error
}

// CutoverResult reports the verified outcome of an online MSSQL-to-SQLite cutover.
type CutoverResult struct {
	SyncResults []TableSyncResult `json:"sync_results"`
	Verify      VerifyReport      `json:"verify"`
	BackupPath  string            `json:"backup_path,omitempty"`
	CompletedAt time.Time         `json:"completed_at"`
}

// Cutover executes a zero-data-loss switchover:
//  1. Activates read-only drain (released automatically if any step fails).
//  2. Runs a final incremental sync across every source table.
//  3. Verifies row counts and streaming SHA-256 checksums across all tables (refuses cutover on any mismatch).
//  4. Creates a pre-cutover VACUUM INTO hot backup when BackupPath is set.
//  5. Invokes SwitchMode to flip active traffic to pure local SQLite.
func Cutover(ctx context.Context, syncer *Syncer, opts CutoverOptions) (CutoverResult, error) {
	if syncer == nil {
		return CutoverResult{}, db.ErrNilDB
	}
	if ctx == nil {
		return CutoverResult{}, db.ErrNilContext
	}
	if opts.Drain != nil {
		opts.Drain.SetReadOnly(true)
	}
	switched := false
	defer func() {
		if !switched && opts.Drain != nil {
			opts.Drain.SetReadOnly(false)
		}
	}()

	tables, err := IntrospectSchema(ctx, syncer.Source())
	if err != nil {
		return CutoverResult{}, fmt.Errorf("cutover introspect: %w", err)
	}
	syncResults, err := syncer.SyncAll(ctx)
	if err != nil {
		return CutoverResult{}, fmt.Errorf("cutover final sync: %w", err)
	}
	report, err := VerifyAll(ctx, syncer.Source(), syncer.Target(), tables)
	if err != nil {
		return CutoverResult{}, fmt.Errorf("cutover verify: %w", err)
	}
	if !report.AllMatched {
		return CutoverResult{SyncResults: syncResults, Verify: report}, fmt.Errorf(
			"%w: one or more tables failed row-count or checksum verification",
			ErrVerificationFailed,
		)
	}

	if strings.TrimSpace(opts.BackupPath) != "" {
		if bkErr := db.HotBackup(ctx, syncer.Target(), opts.BackupPath); bkErr != nil {
			return CutoverResult{}, fmt.Errorf("cutover pre-switch backup: %w", bkErr)
		}
	}
	if opts.SwitchMode != nil {
		if swErr := opts.SwitchMode(ctx); swErr != nil {
			return CutoverResult{}, fmt.Errorf("cutover switch mode: %w", swErr)
		}
	}
	switched = true
	if opts.Drain != nil {
		opts.Drain.SetReadOnly(false)
	}

	return CutoverResult{
		SyncResults: syncResults,
		Verify:      report,
		BackupPath:  opts.BackupPath,
		CompletedAt: time.Now().UTC(),
	}, nil
}

// ExportTableCSV streams any migrated table (including dormant/archived tables) from h as CSV.
// tableName is strictly validated against _okuri_schema_meta to prevent SQL injection.
func ExportTableCSV(ctx context.Context, h *db.Handle, tableName string, w io.Writer) error {
	if h == nil || h.Reader() == nil {
		return db.ErrNilDB
	}
	cols, err := loadCatalogColumns(ctx, h, tableName)
	if err != nil {
		return err
	}
	if len(cols) == 0 {
		return fmt.Errorf("%w: %q", ErrUnknownTable, tableName)
	}

	quotedCols := make([]string, 0, len(cols))
	for _, c := range cols {
		quotedCols = append(quotedCols, h.Dialect().QuoteIdent(c))
	}
	query := "SELECT " + strings.Join(quotedCols, ", ") + " FROM " + h.Dialect().QuoteIdent(tableName)
	rows, err := h.Reader().QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("export table %q: %w", tableName, err)
	}
	defer func() { _ = rows.Close() }()

	var scanErr error
	sheet := tblxexport.Sheet{
		Name:    tableName,
		Headers: cols,
		Rows:    tableRowSeq(rows, len(cols), tableName, &scanErr),
	}

	if encErr := tblxexport.EncodeCSV(ctx, w, sheet, tblxexport.EncodeOptions{}); encErr != nil {
		return fmt.Errorf("encode table %q csv: %w", tableName, encErr)
	}
	if scanErr != nil {
		return scanErr
	}
	if rErr := rows.Err(); rErr != nil {
		return fmt.Errorf("iterate export %q: %w", tableName, rErr)
	}
	return nil
}

func tableRowSeq(
	rows *sql.Rows,
	colCount int,
	tableName string,
	outErr *error,
) func(yield func([]tblxexport.Value) bool) {
	return func(yield func([]tblxexport.Value) bool) {
		raw := make([]any, colCount)
		ptrs := make([]any, colCount)
		values := make([]tblxexport.Value, colCount)
		for i := range colCount {
			ptrs[i] = &raw[i]
		}
		for rows.Next() {
			if err := rows.Scan(ptrs...); err != nil {
				*outErr = fmt.Errorf("scan export row %q: %w", tableName, err)
				return
			}
			for i, val := range raw {
				values[i] = tblxexport.TextValue(formatCSVCell(val))
			}
			if !yield(values) {
				return
			}
		}
	}
}

func loadCatalogColumns(ctx context.Context, h *db.Handle, tableName string) ([]string, error) {
	rows, err := h.Reader().QueryContext(
		ctx,
		`SELECT column_name FROM _okuri_schema_meta WHERE table_name = ?1 ORDER BY ordinal ASC`,
		strings.TrimSpace(tableName),
	)
	if err != nil {
		return nil, fmt.Errorf("lookup catalog columns %q: %w", tableName, err)
	}
	defer func() { _ = rows.Close() }()

	var cols []string
	for rows.Next() {
		var c string
		if scanErr := rows.Scan(&c); scanErr != nil {
			return nil, fmt.Errorf("scan catalog column: %w", scanErr)
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate catalog columns: %w", err)
	}
	return cols, nil
}

func formatCSVCell(val any) string {
	switch v := val.(type) {
	case nil:
		return ""
	case []byte:
		return hex.EncodeToString(v)
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano)
	default:
		return fmt.Sprintf("%v", v)
	}
}
