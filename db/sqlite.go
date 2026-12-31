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
	if ctx == nil {
		return nil, ErrNilContext
	}
	dbPath := strings.TrimSpace(cfg.Path)
	if dbPath == "" {
		return nil, errors.New("open sqlite: path is required")
	}

	isMemory := dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:")
	if !isMemory && !strings.HasPrefix(dbPath, "file:") {
		dir := filepath.Dir(dbPath)
		if err := os.MkdirAll(dir, sqliteDirPerm); err != nil {
			return nil, fmt.Errorf("create sqlite directory %q: %w", dir, err)
		}
	}

	busyMS := max(cfg.BusyTimeout.Milliseconds(), sqliteBusyFloorMS)
	writerDSN := buildSQLiteDSN(dbPath, busyMS, false, isMemory)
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

	readerDSN := buildSQLiteDSN(dbPath, busyMS, true, false)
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

func buildSQLiteDSN(path string, busyMS int64, readOnly, isMemory bool) string {
	if path == ":memory:" {
		return path
	}
	u, q, ok := parseSQLiteURI(path)
	if !ok {
		return path
	}
	q.Add("_pragma", "busy_timeout("+strconv.FormatInt(busyMS, 10)+")")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "cache_size(-32000)")
	q.Add("_pragma", "temp_store(MEMORY)")
	if readOnly {
		q.Set("mode", "ro")
		if !isMemory {
			q.Add("_pragma", "mmap_size(134217728)")
		}
	} else if !isMemory {
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(NORMAL)")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func parseSQLiteURI(path string) (url.URL, url.Values, bool) {
	if strings.HasPrefix(path, "file:") {
		parsed, err := url.Parse(path)
		if err != nil {
			return url.URL{}, nil, false
		}
		return *parsed, parsed.Query(), true
	}
	slashed := filepath.ToSlash(path)
	// RFC 8089 / SQLite URI syntax requires a leading slash before Windows
	// drive letters (e.g. "file:///C:/path/okuri.db"), and an opaque path
	// for relative paths (e.g. "file:data/okuri.db") so the first segment
	// is never misparsed as a URI authority.
	if len(slashed) >= 2 && slashed[1] == ':' {
		slashed = "/" + slashed
	}
	if strings.HasPrefix(slashed, "/") {
		return url.URL{Scheme: "file", Path: slashed}, url.Values{}, true
	}
	return url.URL{Scheme: "file", Opaque: slashed}, url.Values{}, true
}

func initSQLitePragmas(ctx context.Context, conn *sql.DB, isMemory bool) error {
	if _, err := conn.ExecContext(ctx, sqlitePragmaForeign); err != nil {
		return fmt.Errorf("enable sqlite foreign_keys: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA cache_size = -32000"); err != nil {
		return fmt.Errorf("set sqlite cache_size: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA temp_store = MEMORY"); err != nil {
		return fmt.Errorf("set sqlite temp_store: %w", err)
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
// destPath must not already exist; calling HotBackup on a non-SQLite handle returns [ErrWrongDialect].
func HotBackup(ctx context.Context, h *Handle, destPath string) error {
	if h == nil || h.writer == nil {
		return ErrNilDB
	}
	if h.dialect != DialectSQLite {
		return fmt.Errorf("%w: hot backup requires sqlite, got %q", ErrWrongDialect, h.dialect)
	}
	if ctx == nil {
		return ErrNilContext
	}
	trimmed := strings.TrimSpace(destPath)
	if trimmed == "" || strings.ContainsRune(trimmed, '\x00') {
		return errors.New("sqlite hot backup: valid destination path is required")
	}
	cleanDest := filepath.Clean(trimmed)
	if cleanDest == "." {
		return errors.New("sqlite hot backup: destination path is required")
	}
	if _, statErr := os.Stat(cleanDest); statErr == nil {
		return fmt.Errorf("%w: %q", ErrBackupExists, cleanDest)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("stat backup destination %q: %w", cleanDest, statErr)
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
// Calling Checkpoint on a non-SQLite handle returns [ErrWrongDialect].
func Checkpoint(ctx context.Context, h *Handle) error {
	if h == nil || h.writer == nil {
		return ErrNilDB
	}
	if h.dialect != DialectSQLite {
		return fmt.Errorf("%w: wal checkpoint requires sqlite, got %q", ErrWrongDialect, h.dialect)
	}
	if ctx == nil {
		return ErrNilContext
	}
	if _, err := h.writer.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return fmt.Errorf("sqlite wal_checkpoint: %w", err)
	}
	return nil
}
