package migrate_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/migrate"
)

type spyDrain struct {
	readOnly atomic.Bool
	toggles  atomic.Int32
}

func (s *spyDrain) SetReadOnly(enabled bool) {
	s.readOnly.Store(enabled)
	s.toggles.Add(1)
}

func openTempSQLite(ctx context.Context, t *testing.T, name string) *db.Handle {
	t.Helper()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{
		Path:         filepath.Join(t.TempDir(), name),
		MaxReadConns: 2,
		BusyTimeout:  2 * time.Second,
	})
	if err != nil {
		t.Fatalf("OpenSQLite(%s): %v", name, err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func TestTypeMappingAndDDLGeneration(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"int":              "INTEGER",
		"bigint":           "INTEGER",
		"bit":              "INTEGER",
		"decimal(18,4)":    "TEXT",
		"money":            "TEXT",
		"uniqueidentifier": "TEXT",
		"nvarchar(255)":    "TEXT",
		"datetime2":        "TEXT",
		"rowversion":       "BLOB",
		"varbinary(max)":   "BLOB",
		"float":            "REAL",
	}
	for src, want := range cases {
		if got := migrate.MapSourceTypeToSQLite(src); got != want {
			t.Errorf("MapSourceTypeToSQLite(%q) = %q, want %q", src, got, want)
		}
	}

	ddl, idxDDLs := migrate.BuildSQLiteDDL(migrate.TableSchema{
		Name: "legacy_dormant",
		Columns: []migrate.ColumnMeta{
			{Name: "id", SourceType: "int", Nullable: false, IsPrimaryKey: true, Ordinal: 1},
			{Name: "amount", SourceType: "decimal", Nullable: false, Ordinal: 2},
			{Name: "payload", SourceType: "varbinary", Nullable: true, Ordinal: 3},
		},
		PrimaryKey: []string{"id"},
		Indexes: []migrate.IndexMeta{
			{Name: "idx_amount", Unique: false, Columns: []string{"amount"}},
		},
	})
	if !strings.Contains(ddl, `"amount" TEXT NOT NULL`) || !strings.Contains(ddl, `PRIMARY KEY ("id")`) {
		t.Fatalf("unexpected DDL:\n%s", ddl)
	}
	if len(idxDDLs) != 1 || !strings.Contains(idxDDLs[0], "CREATE INDEX IF NOT EXISTS") {
		t.Fatalf("unexpected index DDLs: %v", idxDDLs)
	}
}

func TestFullSchemaBulkDeltaVerifyCutoverAndArchiveExport(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	src := openTempSQLite(ctx, t, "source.db")
	dst := openTempSQLite(ctx, t, "target.db")

	// Seed source with BOTH an active table (with xRowVersion) and a dormant legacy table (no xRowVersion).
	seedStmts := []string{
		`CREATE TABLE dConsignment (
			idConsignment INTEGER PRIMARY KEY,
			sCompany TEXT NOT NULL,
			sState TEXT NOT NULL,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE TABLE zDormantLegacy (
			id INTEGER PRIMARY KEY,
			code TEXT NOT NULL,
			raw_blob BLOB
		)`,
	}
	for _, stmt := range seedStmts {
		if _, err := src.Writer().ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed source schema: %v", err)
		}
	}

	rv1 := db.NextRowVersion(nil)
	rv2 := db.NextRowVersion(rv1)
	if _, err := src.Writer().ExecContext(ctx,
		`INSERT INTO dConsignment VALUES (1, '001', 'O', ?1), (2, '001', 'R', ?2)`,
		[]byte(rv1), []byte(rv2),
	); err != nil {
		t.Fatalf("seed dConsignment: %v", err)
	}
	if _, err := src.Writer().ExecContext(ctx,
		`INSERT INTO zDormantLegacy VALUES (10, 'OLD-CODE', ?1)`,
		[]byte{0xDE, 0xAD, 0xBE, 0xEF},
	); err != nil {
		t.Fatalf("seed zDormantLegacy: %v", err)
	}

	// 1. Init + initial bulk sync of ALL tables (active + dormant).
	syncer := migrate.NewSyncer(src, dst, 1) // batchSize=1 exercises multi-batch chunking
	tables, err := syncer.Init(ctx)
	if err != nil || len(tables) != 2 {
		t.Fatalf("Init = (%d tables, %v), want 2", len(tables), err)
	}
	res1, err := syncer.SyncAll(ctx)
	if err != nil || len(res1) != 2 || res1[0].Mode != "bulk" {
		t.Fatalf("initial SyncAll = (%+v, %v)", res1, err)
	}

	// 2. Mutate source row 1 with higher xRowVersion -> incremental delta sync must pick it up.
	rv3 := db.NextRowVersion(rv2)
	if _, uErr := src.Writer().ExecContext(ctx,
		`UPDATE dConsignment SET sState = 'S', xRowVersion = ?1 WHERE idConsignment = 1`,
		[]byte(rv3),
	); uErr != nil {
		t.Fatalf("mutate source: %v", uErr)
	}
	res2, err := syncer.SyncAll(ctx)
	if err != nil || res2[0].Mode != "delta" || res2[0].RowsUpserted != 1 {
		t.Fatalf("delta SyncAll = (%+v, %v), want 1 delta row", res2, err)
	}

	// 3. Verify passes across both active and dormant tables.
	report, err := migrate.VerifyAll(ctx, src, dst, tables)
	if err != nil || !report.AllMatched || report.TotalTargetRows != 3 {
		t.Fatalf("VerifyAll = (%+v, %v)", report, err)
	}

	// 4. Controlled cutover: drains, verifies, creates VACUUM INTO backup, switches mode.
	drain := &spyDrain{}
	switched := false
	backupPath := filepath.Join(t.TempDir(), "pre-cutover.db")
	cutRes, err := migrate.Cutover(ctx, syncer, migrate.CutoverOptions{
		BackupPath: backupPath,
		Drain:      drain,
		SwitchMode: func(_ context.Context) error {
			switched = true
			return nil
		},
	})
	if err != nil || !switched || !cutRes.Verify.AllMatched || drain.readOnly.Load() {
		t.Fatalf("Cutover = (%+v, %v, switched=%v)", cutRes, err, switched)
	}

	// 5. Dormant table remains exportable as CSV via _okuri_schema_meta allow-list; unknown table rejected.
	var csvBuf bytes.Buffer
	if expErr := migrate.ExportTableCSV(ctx, dst, "zDormantLegacy", &csvBuf); expErr != nil {
		t.Fatalf("ExportTableCSV: %v", expErr)
	}
	if !strings.Contains(csvBuf.String(), "OLD-CODE") || !strings.Contains(csvBuf.String(), "deadbeef") {
		t.Fatalf("unexpected CSV output:\n%s", csvBuf.String())
	}
	if badErr := migrate.ExportTableCSV(ctx, dst, "nonexistent; DROP TABLE dConsignment", &csvBuf); !errors.Is(badErr, migrate.ErrUnknownTable) {
		t.Fatalf("unknown table export err = %v, want ErrUnknownTable", badErr)
	}
}

func TestVerifyDetectsChecksumMismatch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	src := openTempSQLite(ctx, t, "src_mis.db")
	dst := openTempSQLite(ctx, t, "dst_mis.db")

	ddl := `CREATE TABLE t (id INTEGER PRIMARY KEY, val TEXT NOT NULL)`
	for _, h := range []*db.Handle{src, dst} {
		if _, err := h.Writer().ExecContext(ctx, ddl); err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	_, _ = src.Writer().ExecContext(ctx, `INSERT INTO t VALUES (1, 'alpha')`)
	_, _ = dst.Writer().ExecContext(ctx, `INSERT INTO t VALUES (1, 'beta')`)

	tables, err := migrate.IntrospectSchema(ctx, src)
	if err != nil {
		t.Fatalf("IntrospectSchema: %v", err)
	}
	report, err := migrate.VerifyAll(ctx, src, dst, tables)
	if err != nil {
		t.Fatalf("VerifyAll: %v", err)
	}
	if report.AllMatched || report.Tables[0].MismatchReason == "" {
		t.Fatalf("expected checksum mismatch, got %+v", report)
	}

	// Cutover must release read-only drain if SwitchMode fails.
	syncer := migrate.NewSyncer(src, dst, 10)
	if _, initErr := syncer.Init(ctx); initErr != nil {
		t.Fatalf("Init: %v", initErr)
	}
	drain := &spyDrain{}
	sentinel := errors.New("switch failed")
	if _, cutErr := migrate.Cutover(ctx, syncer, migrate.CutoverOptions{
		Drain:      drain,
		SwitchMode: func(_ context.Context) error { return sentinel },
	}); !errors.Is(cutErr, sentinel) {
		t.Fatalf("Cutover switch fail err = %v, want %v", cutErr, sentinel)
	}
	if drain.readOnly.Load() {
		t.Fatal("expected drain read-only flag to be cleared after failed cutover")
	}
}
