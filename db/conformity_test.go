package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
)

func TestHandleNilSafetyAndDialectValidation(t *testing.T) {
	t.Parallel()

	var nilHandle *db.Handle
	if nilHandle.Dialect() != "" || nilHandle.Reader() != nil || nilHandle.Writer() != nil {
		t.Fatal("nil Handle accessors must return zero values")
	}
	if err := nilHandle.Close(); err != nil {
		t.Fatalf("nil Handle.Close = %v, want nil", err)
	}
	if st := db.Ping(t.Context(), nilHandle, time.Second); st.Healthy || st.Error == "" {
		t.Fatalf("Ping(nil) = %+v, want unhealthy", st)
	}

	if !db.DialectMSSQL.Valid() || !db.DialectSQLite.Valid() || db.Dialect("postgres").Valid() {
		t.Fatal("Dialect.Valid mismatch")
	}
	if _, err := db.NewHandle(db.Dialect("postgres"), nil, nil); !errors.Is(err, db.ErrInvalidDialect) {
		t.Fatalf("NewHandle(invalid dialect) = %v, want ErrInvalidDialect", err)
	}
	if _, err := db.NewHandle(db.DialectSQLite, nil, nil); !errors.Is(err, db.ErrNilDB) {
		t.Fatalf("NewHandle(nil writer) = %v, want ErrNilDB", err)
	}
}

func TestWithTxNilGuardsAndWrappedPanicErrorRollback(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	h := openTestSQLite(ctx, t, filepath.Join(t.TempDir(), "tx.db"))

	if _, err := h.Writer().ExecContext(ctx, "CREATE TABLE ledger (id INTEGER PRIMARY KEY, note TEXT)"); err != nil {
		t.Fatalf("create table: %v", err)
	}

	if err := db.WithTx(ctx, nil, nil, func(context.Context, *sql.Tx) error { return nil }); !errors.Is(err, db.ErrNilDB) {
		t.Fatalf("WithTx(nil writer) = %v, want ErrNilDB", err)
	}
	if err := db.WithTx(ctx, h.Writer(), nil, nil); !errors.Is(err, db.ErrNilTxFunc) {
		t.Fatalf("WithTx(nil fn) = %v, want ErrNilTxFunc", err)
	}
	//nolint:staticcheck // intentionally testing proactive nil-context rejection
	if err := db.WithTx(nil, h.Writer(), nil, func(context.Context, *sql.Tx) error { return nil }); !errors.Is(err, db.ErrNilContext) {
		t.Fatalf("WithTx(nil ctx) = %v, want ErrNilContext", err)
	}
	//nolint:staticcheck // intentionally testing proactive nil-context rejection
	if st := db.Ping(nil, h, time.Second); st.Healthy || !strings.Contains(st.Error, db.ErrNilContext.Error()) {
		t.Fatalf("Ping(nil ctx) = %+v, want ErrNilContext", st)
	}

	// Regression test: returning a wrapped ErrTxPanic WITHOUT panicking must still roll back tx.
	wrapped := fmt.Errorf("downstream helper failed: %w", db.ErrTxPanic)
	err := db.WithTx(ctx, h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		if _, iErr := tx.ExecContext(txCtx, "INSERT INTO ledger (id, note) VALUES (1, 'must-rollback')"); iErr != nil {
			return fmt.Errorf("insert: %w", iErr)
		}
		return wrapped
	})
	if !errors.Is(err, db.ErrTxPanic) {
		t.Fatalf("WithTx(wrapped ErrTxPanic) = %v, want ErrTxPanic", err)
	}
	var count int
	if qErr := h.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM ledger").Scan(&count); qErr != nil || count != 0 {
		t.Fatalf("ledger count after wrapped ErrTxPanic rollback = (%d, %v), want 0", count, qErr)
	}

	// Callback that already rolled back tx explicitly must not return a spurious sql.ErrTxDone error.
	explicitErr := errors.New("manual abort")
	err = db.WithTx(ctx, h.Writer(), nil, func(_ context.Context, tx *sql.Tx) error {
		_ = tx.Rollback()
		return explicitErr
	})
	if !errors.Is(err, explicitErr) || errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("WithTx(manual rollback) = %v, want only explicitErr", err)
	}
}

func TestSQLiteDialectGuardsBackupExistsAndMemoryURI(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "okuri.db")
	h := openTestSQLite(ctx, t, dbPath)

	// Calling SQLite-only operations on an MSSQL Handle must fail with ErrWrongDialect.
	mssqlHandle, err := db.NewHandle(db.DialectMSSQL, h.Writer(), h.Reader())
	if err != nil {
		t.Fatalf("NewHandle(mssql): %v", err)
	}
	if bErr := db.HotBackup(ctx, mssqlHandle, filepath.Join(tmpDir, "bad.db")); !errors.Is(bErr, db.ErrWrongDialect) {
		t.Fatalf("HotBackup(mssql) = %v, want ErrWrongDialect", bErr)
	}
	if cErr := db.Checkpoint(ctx, mssqlHandle); !errors.Is(cErr, db.ErrWrongDialect) {
		t.Fatalf("Checkpoint(mssql) = %v, want ErrWrongDialect", cErr)
	}

	// Existing backup destination must fail fast with ErrBackupExists.
	existing := filepath.Join(tmpDir, "already-there.db")
	if wErr := os.WriteFile(existing, []byte("placeholder"), 0o600); wErr != nil {
		t.Fatalf("seed existing file: %v", wErr)
	}
	if bErr := db.HotBackup(ctx, h, existing); !errors.Is(bErr, db.ErrBackupExists) {
		t.Fatalf("HotBackup(existing) = %v, want ErrBackupExists", bErr)
	}
	if bErr := db.HotBackup(ctx, h, "bad\x00path.db"); bErr == nil {
		t.Fatal("HotBackup(NUL path) succeeded, want error")
	}

	// In-memory SQLite shares a single handle so reader and writer observe identical state.
	memHandle, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: ":memory:", BusyTimeout: time.Second})
	if err != nil {
		t.Fatalf("OpenSQLite(:memory:): %v", err)
	}
	defer func() { _ = memHandle.Close() }()
	if memHandle.Reader() != memHandle.Writer() {
		t.Fatal("expected :memory: SQLite to share writer and reader pools")
	}
	var fk int
	if qErr := memHandle.Reader().QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); qErr != nil || fk != 1 {
		t.Fatalf(":memory: foreign_keys = (%d, %v), want 1", fk, qErr)
	}

	// file: URI path preserves existing params while merging pragmas.
	uriPath := "file:" + filepath.ToSlash(filepath.Join(tmpDir, "uri.db")) + "?cache=shared"
	uriHandle, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: uriPath, MaxReadConns: 2, BusyTimeout: time.Second})
	if err != nil {
		t.Fatalf("OpenSQLite(file: URI): %v", err)
	}
	defer func() { _ = uriHandle.Close() }()
	var uriFK int
	if qErr := uriHandle.Reader().QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&uriFK); qErr != nil || uriFK != 1 {
		t.Fatalf("file: URI reader foreign_keys = (%d, %v), want 1", uriFK, qErr)
	}
}

func TestBuildMSSQLDSNConformityIPv6AndInjectionRejection(t *testing.T) {
	t.Parallel()

	// IPv6 literal host must be bracketed per RFC 3986 via net.JoinHostPort.
	dsn, err := db.BuildMSSQLDSN(config.MSSQLConfig{
		Host:     "::1",
		Port:     1433,
		Database: "dispatch",
		Encrypt:  true,
		UseSSPI:  true,
	}, false)
	if err != nil {
		t.Fatalf("BuildMSSQLDSN(IPv6): %v", err)
	}
	if !strings.Contains(dsn, "sqlserver://[::1]:1433?") || !strings.Contains(dsn, "authenticator=winsspi") {
		t.Fatalf("unexpected IPv6 SSPI DSN: %q", dsn)
	}

	// TrustServerCertificate is forbidden in prod, permitted in devMode.
	trustCfg := config.MSSQLConfig{
		Host:                   "db.example.internal",
		Port:                   1433,
		Database:               "dispatch",
		Encrypt:                true,
		TrustServerCertificate: true,
		UseSSPI:                true,
	}
	if _, err := db.BuildMSSQLDSN(trustCfg, false); !errors.Is(err, config.ErrInsecureConfig) {
		t.Fatalf("TrustServerCertificate in prod = %v, want ErrInsecureConfig", err)
	}
	if devDSN, err := db.BuildMSSQLDSN(trustCfg, true); err != nil || !strings.Contains(devDSN, "TrustServerCertificate=true") {
		t.Fatalf("TrustServerCertificate in dev = (%q, %v)", devDSN, err)
	}

	// Disallowed URL delimiter characters in Host must be rejected.
	for _, badHost := range []string{"db@evil", "db/other", "db?x=1", "db#frag", "db host", "db\r\n"} {
		_, err := db.BuildMSSQLDSN(config.MSSQLConfig{
			Host:     badHost,
			Port:     1433,
			Database: "dispatch",
			Encrypt:  true,
			UseSSPI:  true,
		}, false)
		if !errors.Is(err, config.ErrInvalidConfig) {
			t.Fatalf("BuildMSSQLDSN(host=%q) = %v, want ErrInvalidConfig", badHost, err)
		}
	}
}
