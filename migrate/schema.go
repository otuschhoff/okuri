// Package migrate implements full-schema introspection, resumable bulk copy,
// online incremental delta sync, streaming SHA-256 verification, controlled
// read-only cutover, and archive CSV export for MSSQL-to-SQLite migration.
package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/otuschhoff/okuri/db"
)

// Error is a constant sentinel error type compatible with gochecknoglobals.
type Error string

// Error implements the error interface.
func (e Error) Error() string {
	return string(e)
}

const (
	// ErrVerificationFailed indicates cutover was aborted due to row-count or checksum mismatch.
	ErrVerificationFailed Error = "migration verification failed"
	// ErrUnknownTable indicates a requested archive table is not registered in _okuri_schema_meta.
	ErrUnknownTable Error = "table not found in schema catalog"

	metaSchemaTable = "_okuri_schema_meta"
	syncStateTable  = "_okuri_sync_state"
	rowVersionName  = "xRowVersion"
)

// ColumnMeta describes a single column introspected from the source database.
type ColumnMeta struct {
	Name         string
	SourceType   string
	MaxLength    int
	Precision    int
	Scale        int
	Nullable     bool
	IsIdentity   bool
	IsPrimaryKey bool
	Ordinal      int
}

// IndexMeta describes a secondary index introspected from the source database.
type IndexMeta struct {
	Name    string
	Unique  bool
	Columns []string
}

// TableSchema describes an introspected user table (active or dormant).
type TableSchema struct {
	Schema        string
	Name          string
	Columns       []ColumnMeta
	PrimaryKey    []string
	Indexes       []IndexMeta
	HasRowVersion bool
	ChangeTimeCol string
}

// MapSourceTypeToSQLite maps a SQL Server (or SQLite) column type name to a lossless SQLite affinity.
// Decimal/numeric/money types map to TEXT to preserve exact fixed-point precision without float64 drift.
func MapSourceTypeToSQLite(sourceType string) string {
	base := strings.ToLower(strings.TrimSpace(sourceType))
	if idx := strings.IndexByte(base, '('); idx >= 0 {
		base = strings.TrimSpace(base[:idx])
	}
	switch base {
	case "int", "integer", "bigint", "smallint", "tinyint", "bit":
		return "INTEGER"
	case "float", "real":
		return "REAL"
	case "binary", "varbinary", "image", "timestamp", "rowversion", "blob":
		return "BLOB"
	default:
		// decimal, numeric, money, uniqueidentifier, char/varchar/nchar/nvarchar/text/ntext/xml, date/datetime*
		return "TEXT"
	}
}

// BuildSQLiteDDL produces deterministic CREATE TABLE and CREATE INDEX DDL statements for tbl.
func BuildSQLiteDDL(tbl TableSchema) (string, []string) {
	q := db.DialectSQLite.QuoteIdent
	colDefs := make([]string, 0, len(tbl.Columns)+1)
	for _, col := range tbl.Columns {
		def := q(col.Name) + " " + MapSourceTypeToSQLite(col.SourceType)
		if !col.Nullable {
			def += " NOT NULL"
		}
		colDefs = append(colDefs, def)
	}
	if len(tbl.PrimaryKey) > 0 {
		pkCols := make([]string, 0, len(tbl.PrimaryKey))
		for _, pk := range tbl.PrimaryKey {
			pkCols = append(pkCols, q(pk))
		}
		colDefs = append(colDefs, "PRIMARY KEY ("+strings.Join(pkCols, ", ")+")")
	}

	createTable := "CREATE TABLE IF NOT EXISTS " + q(tbl.Name) + " (\n  " +
		strings.Join(colDefs, ",\n  ") + "\n)"

	indexDDLs := make([]string, 0, len(tbl.Indexes))
	for _, idx := range tbl.Indexes {
		if len(idx.Columns) == 0 {
			continue
		}
		idxCols := make([]string, 0, len(idx.Columns))
		for _, c := range idx.Columns {
			idxCols = append(idxCols, q(c))
		}
		prefix := "CREATE INDEX IF NOT EXISTS "
		if idx.Unique {
			prefix = "CREATE UNIQUE INDEX IF NOT EXISTS "
		}
		idxName := tbl.Name + "_" + idx.Name
		indexDDLs = append(indexDDLs, prefix+q(idxName)+" ON "+q(tbl.Name)+" ("+strings.Join(idxCols, ", ")+")")
	}
	return createTable, indexDDLs
}

// InitTargetCatalog creates the internal _okuri_schema_meta and _okuri_sync_state tables on dst.
func InitTargetCatalog(ctx context.Context, dst *db.Handle) error {
	if dst == nil || dst.Writer() == nil {
		return db.ErrNilDB
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS _okuri_schema_meta (
			table_name TEXT NOT NULL,
			column_name TEXT NOT NULL,
			ordinal INTEGER NOT NULL,
			source_type TEXT NOT NULL,
			max_length INTEGER NOT NULL,
			precision_val INTEGER NOT NULL,
			scale_val INTEGER NOT NULL,
			nullable INTEGER NOT NULL,
			is_pk INTEGER NOT NULL,
			PRIMARY KEY (table_name, column_name)
		)`,
		`CREATE TABLE IF NOT EXISTS _okuri_sync_state (
			table_name TEXT PRIMARY KEY,
			last_rowversion BLOB,
			last_change_time TEXT NOT NULL DEFAULT '',
			rows_copied INTEGER NOT NULL DEFAULT 0,
			checksum TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			synced_at TEXT NOT NULL DEFAULT ''
		)`,
	}
	for _, stmt := range stmts {
		if _, err := dst.Writer().ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("init target catalog: %w", err)
		}
	}
	return nil
}

// RecordSchemaMeta persists lossless column metadata for tables into _okuri_schema_meta.
func RecordSchemaMeta(ctx context.Context, dst *db.Handle, tables []TableSchema) error {
	if dst == nil || dst.Writer() == nil {
		return db.ErrNilDB
	}
	if err := db.WithTx(ctx, dst.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		const ins = `INSERT OR REPLACE INTO _okuri_schema_meta
			(table_name, column_name, ordinal, source_type, max_length, precision_val, scale_val, nullable, is_pk)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`
		for _, tbl := range tables {
			for _, col := range tbl.Columns {
				if _, execErr := tx.ExecContext(
					txCtx, ins,
					tbl.Name, col.Name, col.Ordinal, col.SourceType,
					col.MaxLength, col.Precision, col.Scale, col.Nullable, col.IsPrimaryKey,
				); execErr != nil {
					return fmt.Errorf("record meta %s.%s: %w", tbl.Name, col.Name, execErr)
				}
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("record schema meta: %w", err)
	}
	return nil
}

// IntrospectSchema discovers all user tables (active and dormant) from src.
func IntrospectSchema(ctx context.Context, src *db.Handle) ([]TableSchema, error) {
	if src == nil || src.Reader() == nil {
		return nil, db.ErrNilDB
	}
	switch src.Dialect() {
	case db.DialectMSSQL:
		return introspectMSSQL(ctx, src.Reader())
	case db.DialectSQLite:
		return introspectSQLite(ctx, src.Reader())
	default:
		return nil, fmt.Errorf("unsupported source dialect %q", src.Dialect())
	}
}

func introspectMSSQL(ctx context.Context, reader *sql.DB) ([]TableSchema, error) {
	const colQuery = `
SELECT s.name, t.name, c.name, ty.name, c.max_length, c.precision, c.scale,
       c.is_nullable, c.is_identity, c.column_id,
       CASE WHEN pk.column_id IS NOT NULL THEN 1 ELSE 0 END AS is_pk
FROM sys.tables t
JOIN sys.schemas s ON t.schema_id = s.schema_id
JOIN sys.columns c ON t.object_id = c.object_id
JOIN sys.types ty ON c.user_type_id = ty.user_type_id
LEFT JOIN (
    SELECT ic.object_id, ic.column_id
    FROM sys.indexes i
    JOIN sys.index_columns ic ON i.object_id = ic.object_id AND i.index_id = ic.index_id
    WHERE i.is_primary_key = 1
) pk ON pk.object_id = t.object_id AND pk.column_id = c.column_id
WHERE t.is_ms_shipped = 0
ORDER BY s.name, t.name, c.column_id`

	rows, err := reader.QueryContext(ctx, colQuery)
	if err != nil {
		return nil, fmt.Errorf("introspect mssql columns: %w", err)
	}
	defer func() { _ = rows.Close() }()

	byName := make(map[string]*TableSchema)
	var order []string
	for rows.Next() {
		var schemaName, tblName string
		var col ColumnMeta
		var isPK int
		if scanErr := rows.Scan(
			&schemaName, &tblName, &col.Name, &col.SourceType,
			&col.MaxLength, &col.Precision, &col.Scale,
			&col.Nullable, &col.IsIdentity, &col.Ordinal, &isPK,
		); scanErr != nil {
			return nil, fmt.Errorf("scan mssql column: %w", scanErr)
		}
		col.IsPrimaryKey = isPK == 1
		tbl, ok := byName[tblName]
		if !ok {
			tbl = &TableSchema{Schema: schemaName, Name: tblName}
			byName[tblName] = tbl
			order = append(order, tblName)
		}
		tbl.Columns = append(tbl.Columns, col)
		if col.IsPrimaryKey {
			tbl.PrimaryKey = append(tbl.PrimaryKey, col.Name)
		}
		detectDeltaColumns(tbl, col)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate mssql columns: %w", err)
	}

	out := make([]TableSchema, 0, len(order))
	for _, name := range order {
		out = append(out, *byName[name])
	}
	return out, nil
}

func introspectSQLite(ctx context.Context, reader *sql.DB) ([]TableSchema, error) {
	rows, err := reader.QueryContext(
		ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE '_okuri_%' ORDER BY name ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("introspect sqlite tables: %w", err)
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
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate sqlite tables: %w", err)
	}

	out := make([]TableSchema, 0, len(names))
	for _, name := range names {
		tbl, tErr := introspectSQLiteTable(ctx, reader, name)
		if tErr != nil {
			return nil, tErr
		}
		out = append(out, tbl)
	}
	return out, nil
}

func introspectSQLiteTable(ctx context.Context, reader *sql.DB, name string) (TableSchema, error) {
	//nolint:gosec // G202: table name originates from sqlite_master and is quoted via QuoteIdent.
	pragmaQuery := "PRAGMA table_info(" + db.DialectSQLite.QuoteIdent(name) + ")"
	rows, err := reader.QueryContext(ctx, pragmaQuery)
	if err != nil {
		return TableSchema{}, fmt.Errorf("pragma table_info %q: %w", name, err)
	}
	defer func() { _ = rows.Close() }()

	tbl := TableSchema{Schema: "main", Name: name}
	type pkCol struct {
		pos  int
		name string
	}
	var pks []pkCol

	for rows.Next() {
		var cid, notNull, pkPos int
		var colName, colType string
		var dflt sql.NullString
		if scanErr := rows.Scan(&cid, &colName, &colType, &notNull, &dflt, &pkPos); scanErr != nil {
			return TableSchema{}, fmt.Errorf("scan table_info %q: %w", name, scanErr)
		}
		col := ColumnMeta{
			Name:         colName,
			SourceType:   colType,
			Nullable:     notNull == 0,
			IsPrimaryKey: pkPos > 0,
			Ordinal:      cid + 1,
		}
		tbl.Columns = append(tbl.Columns, col)
		if pkPos > 0 {
			pks = append(pks, pkCol{pos: pkPos, name: colName})
		}
		detectDeltaColumns(&tbl, col)
	}
	if err := rows.Err(); err != nil {
		return TableSchema{}, fmt.Errorf("iterate table_info %q: %w", name, err)
	}

	slices.SortFunc(pks, func(a, b pkCol) int { return a.pos - b.pos })
	for _, p := range pks {
		tbl.PrimaryKey = append(tbl.PrimaryKey, p.name)
	}
	return tbl, nil
}

func detectDeltaColumns(tbl *TableSchema, col ColumnMeta) {
	if strings.EqualFold(col.Name, rowVersionName) {
		tbl.HasRowVersion = true
	}
	if tbl.ChangeTimeCol == "" &&
		(strings.EqualFold(col.Name, "xdChangeTime") || strings.EqualFold(col.Name, "xdInsertTime")) {
		tbl.ChangeTimeCol = col.Name
	}
}
