package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Error is a constant sentinel error type compatible with gochecknoglobals.
type Error string

// Error implements the error interface.
func (e Error) Error() string {
	return string(e)
}

const (
	// ErrNilDB indicates a nil database handle was supplied.
	ErrNilDB Error = "database handle is nil"
	// ErrNilContext indicates a nil [context.Context] was supplied.
	ErrNilContext Error = "context is nil"
	// ErrNilTxFunc indicates a nil transaction callback was supplied to [WithTx].
	ErrNilTxFunc Error = "transaction callback is nil"
	// ErrTxPanic indicates a transaction callback panicked and was rolled back cleanly.
	ErrTxPanic Error = "transaction aborted after panic"
	// ErrInvalidDialect indicates an unrecognized SQL [Dialect] was supplied.
	ErrInvalidDialect Error = "unsupported database dialect"
	// ErrWrongDialect indicates a dialect-specific operation was invoked on the wrong [Handle].
	ErrWrongDialect Error = "operation not supported for database dialect"
	// ErrBackupExists indicates the requested hot-backup destination file already exists.
	ErrBackupExists Error = "backup destination already exists"
)

// Handle unifies read and write [*sql.DB] pools under a single dialect-aware wrapper.
// On SQLite, Reader and Writer are separate pools (serialized writer + concurrent readers);
// on SQL Server, both point to the same pooled [*sql.DB].
type Handle struct {
	dialect Dialect
	reader  *sql.DB
	writer  *sql.DB
}

// NewHandle constructs a [Handle] for dialect. If reader is nil, writer is used for both.
func NewHandle(dialect Dialect, writer, reader *sql.DB) (*Handle, error) {
	if !dialect.Valid() {
		return nil, fmt.Errorf("%w: %q", ErrInvalidDialect, dialect)
	}
	if writer == nil {
		return nil, ErrNilDB
	}
	if reader == nil {
		reader = writer
	}
	return &Handle{
		dialect: dialect,
		reader:  reader,
		writer:  writer,
	}, nil
}

// Dialect returns the SQL dialect of h (or empty string if h is nil).
func (h *Handle) Dialect() Dialect {
	if h == nil {
		return ""
	}
	return h.dialect
}

// Reader returns the read-optimized [*sql.DB] pool (or nil if h is nil).
func (h *Handle) Reader() *sql.DB {
	if h == nil {
		return nil
	}
	return h.reader
}

// Writer returns the write [*sql.DB] pool (or nil if h is nil).
func (h *Handle) Writer() *sql.DB {
	if h == nil {
		return nil
	}
	return h.writer
}

// Close closes both underlying pools (closing only once if they share the same [*sql.DB]).
func (h *Handle) Close() error {
	if h == nil {
		return nil
	}
	var errs []error
	if h.reader != nil && h.reader != h.writer {
		if err := h.reader.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close reader pool: %w", err))
		}
	}
	if h.writer != nil {
		if err := h.writer.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close writer pool: %w", err))
		}
	}
	return errors.Join(errs...)
}

// WithTx executes fn inside a context-bound SQL transaction on writer.
// If fn returns an error or panics, the transaction is rolled back cleanly before returning an error.
// Rollback is executed unconditionally on any non-nil failure — including when fn returns a wrapped
// [ErrTxPanic] without panicking — while ignoring [sql.ErrTxDone] if fn already finalized tx.
func WithTx(
	ctx context.Context,
	writer *sql.DB,
	opts *sql.TxOptions,
	fn func(ctx context.Context, tx *sql.Tx) error,
) error {
	if writer == nil {
		return ErrNilDB
	}
	if fn == nil {
		return ErrNilTxFunc
	}
	if ctx == nil {
		return ErrNilContext
	}
	tx, err := writer.BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	var runErr error
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				runErr = fmt.Errorf("%w: %v", ErrTxPanic, rec)
			}
		}()
		runErr = fn(ctx, tx)
	}()

	if runErr != nil {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return errors.Join(runErr, fmt.Errorf("rollback transaction: %w", rbErr))
		}
		return runErr
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}
