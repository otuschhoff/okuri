package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	// Register pure-Go SQLite driver (modernc.org/sqlite, zero CGO).
	_ "modernc.org/sqlite"

	"github.com/otuschhoff/okuri/config"
)

const (
	sqliteDriverName    = "sqlite"
	sqliteWriterConns   = 1
	sqliteDirPerm       = 0o750
	sqliteBusyFloorMS   = 100
	sqlitePragmaForeign = "PRAGMA foreign_keys = ON"
)

// OpenSQLite opens a pure-Go SQLite database with WAL durability, foreign keys enabled,
// and separate serialized-writer and concurrent-reader pools.
func OpenSQLite(ctx context.Context, cfg config.SQLiteConfig) (*Handle, error) {
	dbPath := strings.TrimSpace(cfg.Path)
	if dbPath == "" {
		return nil, errors.New("open sqlite: path is required")
	}

	isMemory := dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:")
	if !isMemory {
		dir := filepath.Dir(dbPath)
		if err := os.MkdirAll(dir, sqliteDirPerm); err != nil {
			return nil, fmt.Errorf("create sqlite directory %q: %w", dir, err)
		}
	}

	busyMS := max(cfg.BusyTimeout.Milliseconds(), sqliteBusyFloorMS)
	writerDSN := buildSQLiteDSN(dbPath, busyMS, false)
	writer, err := sql.Open(sqliteDriverName, writerDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite writer: %w", err)
	}
	writer.SetMaxOpenConns(sqliteWriterConns)
	writer.SetMaxIdleConns(sqliteWriterConns)

	if pragmaErr := initSQLitePragmas(ctx, writer, isMemory); pragmaErr != nil {
		_ = writer.Close()
		return nil, pragmaErr
	}

	// For in-memory databases, share the single connection so readers see the same DB.
	if isMemory {
		return NewHandle(DialectSQLite, writer, writer)
	}

	readerDSN := buildSQLiteDSN(dbPath, busyMS, true)
	reader, err := sql.Open(sqliteDriverName, readerDSN)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open sqlite reader: %w", err)
	}
	maxReaders := max(cfg.MaxReadConns, 1)
	reader.SetMaxOpenConns(maxReaders)
	reader.SetMaxIdleConns(maxReaders)

	if err := reader.PingContext(ctx); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return nil, fmt.Errorf("ping sqlite reader: %w", err)
	}

	return NewHandle(DialectSQLite, writer, reader)
}

func buildSQLiteDSN(path string, busyMS int64, readOnly bool) string {
	if path == ":memory:" || strings.HasPrefix(path, "file:") {
		return path
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout("+strconv.FormatInt(busyMS, 10)+")")
	q.Add("_pragma", "foreign_keys(1)")
	if readOnly {
		q.Set("mode", "ro")
	} else {
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(NORMAL)")
	}
	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(path),
		RawQuery: q.Encode(),
	}
	return u.String()
}

func initSQLitePragmas(ctx context.Context, conn *sql.DB, isMemory bool) error {
	if _, err := conn.ExecContext(ctx, sqlitePragmaForeign); err != nil {
		return fmt.Errorf("enable sqlite foreign_keys: %w", err)
	}
	if !isMemory {
		if _, err := conn.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
			return fmt.Errorf("enable sqlite WAL mode: %w", err)
		}
		if _, err := conn.ExecContext(ctx, "PRAGMA synchronous = NORMAL"); err != nil {
			return fmt.Errorf("set sqlite synchronous mode: %w", err)
		}
	}
	return nil
}

// HotBackup creates a consistent online backup of a SQLite Handle at destPath using VACUUM INTO.
// destPath must not already exist.
func HotBackup(ctx context.Context, h *Handle, destPath string) error {
	if h == nil || h.writer == nil {
		return ErrNilDB
	}
	cleanDest := filepath.Clean(strings.TrimSpace(destPath))
	if cleanDest == "" || cleanDest == "." {
		return errors.New("sqlite hot backup: destination path is required")
	}
	if err := os.MkdirAll(filepath.Dir(cleanDest), sqliteDirPerm); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	if _, err := h.writer.ExecContext(ctx, "VACUUM INTO ?", cleanDest); err != nil {
		return fmt.Errorf("sqlite VACUUM INTO %q: %w", cleanDest, err)
	}
	return nil
}

// Checkpoint flushes and truncates the SQLite WAL file cleanly.
func Checkpoint(ctx context.Context, h *Handle) error {
	if h == nil || h.writer == nil {
		return ErrNilDB
	}
	if _, err := h.writer.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return fmt.Errorf("sqlite wal_checkpoint: %w", err)
	}
	return nil
}
