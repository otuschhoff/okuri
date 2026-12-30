package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
)

func TestDialectHelpersAndRowVersion(t *testing.T) {
	t.Parallel()

	if got := db.DialectMSSQL.Placeholder(2); got != "@p2" {
		t.Fatalf("MSSQL Placeholder(2) = %q, want @p2", got)
	}
	if got := db.DialectSQLite.Placeholder(2); got != "?2" {
		t.Fatalf("SQLite Placeholder(2) = %q, want ?2", got)
	}
	if got := db.DialectMSSQL.LimitOffset(1, 2); got != "OFFSET @p2 ROWS FETCH NEXT @p1 ROWS ONLY" {
		t.Fatalf("MSSQL LimitOffset = %q", got)
	}
	if got := db.DialectSQLite.LimitOffset(1, 2); got != "LIMIT ?1 OFFSET ?2" {
		t.Fatalf("SQLite LimitOffset = %q", got)
	}
	if got := db.DialectMSSQL.QuoteIdent("a]b"); got != "[a]]b]" {
		t.Fatalf("MSSQL QuoteIdent = %q", got)
	}
	if got := db.DialectSQLite.QuoteIdent(`a"b`); got != `"a""b"` {
		t.Fatalf("SQLite QuoteIdent = %q", got)
	}

	rv1 := db.NextRowVersion(nil)
	rv2 := db.NextRowVersion(rv1)
	if len(rv1) != domain.RowVersionLen || rv1.Equal(rv2) || rv2.Hex() != "0000000000000002" {
		t.Fatalf("unexpected row versions: rv1=%s rv2=%s", rv1.Hex(), rv2.Hex())
	}
}

func openTestSQLite(ctx context.Context, t *testing.T, dbPath string) *db.Handle {
	t.Helper()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{
		Path:         dbPath,
		MaxReadConns: 4,
		BusyTimeout:  2 * time.Second,
	})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func TestOpenSQLiteWithTxAndPanicRollback(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := openTestSQLite(ctx, t, filepath.Join(t.TempDir(), "okuri.db"))

	if status := db.Ping(ctx, h, time.Second); !status.Healthy || status.Dialect != db.DialectSQLite {
		t.Fatalf("Ping unhealthy: %+v", status)
	}

	var journalMode string
	if scanErr := h.Reader().QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); scanErr != nil || !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = (%q, %v), want wal", journalMode, scanErr)
	}

	if _, execErr := h.Writer().ExecContext(ctx, "CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)"); execErr != nil {
		t.Fatalf("create table: %v", execErr)
	}

	if txErr := db.WithTx(ctx, h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(txCtx, "INSERT INTO items (id, name) VALUES (1, 'committed')")
		if err != nil {
			return fmt.Errorf("insert committed: %w", err)
		}
		return nil
	}); txErr != nil {
		t.Fatalf("WithTx commit: %v", txErr)
	}

	sentinel := errors.New("boom")
	if txErr := db.WithTx(ctx, h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(txCtx, "INSERT INTO items (id, name) VALUES (2, 'rolled-back')"); err != nil {
			return fmt.Errorf("insert rollback: %w", err)
		}
		return sentinel
	}); !errors.Is(txErr, sentinel) {
		t.Fatalf("WithTx error = %v, want %v", txErr, sentinel)
	}

	if txErr := db.WithTx(ctx, h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		_, _ = tx.ExecContext(txCtx, "INSERT INTO items (id, name) VALUES (3, 'panicked')")
		panic("simulated handler panic")
	}); !errors.Is(txErr, db.ErrTxPanic) {
		t.Fatalf("WithTx panic err = %v, want ErrTxPanic", txErr)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			var cnt int
			if qErr := h.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM items").Scan(&cnt); qErr != nil || cnt != 1 {
				t.Errorf("concurrent read = (%d, %v), want 1", cnt, qErr)
			}
		})
	}
	wg.Wait()
}

func TestOpenSQLiteHotBackupAndCheckpoint(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "okuri.db")

	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: dbPath, MaxReadConns: 2, BusyTimeout: time.Second})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = h.Close() }()

	if _, execErr := h.Writer().ExecContext(ctx, "CREATE TABLE items (id INTEGER PRIMARY KEY); INSERT INTO items VALUES (1)"); execErr != nil {
		t.Fatalf("seed table: %v", execErr)
	}

	backupPath := filepath.Join(tmpDir, "backups", "okuri-backup.db")
	if bkErr := db.HotBackup(ctx, h, backupPath); bkErr != nil {
		t.Fatalf("HotBackup: %v", bkErr)
	}
	if cpErr := db.Checkpoint(ctx, h); cpErr != nil {
		t.Fatalf("Checkpoint: %v", cpErr)
	}

	bkHandle, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: backupPath, MaxReadConns: 1, BusyTimeout: time.Second})
	if err != nil {
		t.Fatalf("OpenSQLite backup: %v", err)
	}
	defer func() { _ = bkHandle.Close() }()

	var bkCount int
	if scanErr := bkHandle.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM items").Scan(&bkCount); scanErr != nil || bkCount != 1 {
		t.Fatalf("backup count = (%d, %v), want 1", bkCount, scanErr)
	}
}

func TestBuildMSSQLDSN(t *testing.T) {
	t.Parallel()

	dsn, err := db.BuildMSSQLDSN(config.MSSQLConfig{
		Host:         "db.example.internal",
		Port:         1433,
		Database:     "dispatch",
		Encrypt:      true,
		KeytabPath:   "/etc/okuri/okuri.keytab",
		Principal:    "svc_okuri@EXAMPLE.INTERNAL",
		Realm:        "EXAMPLE.INTERNAL",
		Krb5ConfPath: "/etc/krb5.conf",
	}, false)
	if err != nil {
		t.Fatalf("BuildMSSQLDSN krb5: %v", err)
	}
	for _, want := range []string{"authenticator=krb5", "encrypt=true", "TrustServerCertificate=false", "krb5-keytabfile="} {
		if !strings.Contains(dsn, want) {
			t.Errorf("DSN %q missing %q", dsn, want)
		}
	}
	if strings.Contains(strings.ToLower(dsn), "password") {
		t.Fatalf("DSN must never contain password: %q", dsn)
	}

	if _, err := db.BuildMSSQLDSN(config.MSSQLConfig{
		Host:     "db.example.internal",
		Port:     1433,
		Database: "dispatch",
		Encrypt:  false,
		UseSSPI:  true,
	}, false); !errors.Is(err, config.ErrInsecureConfig) {
		t.Fatalf("unencrypted MSSQL err = %v, want ErrInsecureConfig", err)
	}
}
