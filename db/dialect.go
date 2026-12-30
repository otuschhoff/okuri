// Package db provides dual-dialect database connectivity (SQL Server via
// Kerberos/GSSAPI + mandatory TLS and pure-Go SQLite via modernc.org/sqlite),
// panic-safe transaction management, hot backups, and readiness probes.
package db

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/otuschhoff/okuri/domain"
)

// Dialect identifies the active SQL backend dialect.
type Dialect string

const (
	// DialectMSSQL targets Microsoft SQL Server via go-mssqldb.
	DialectMSSQL Dialect = "mssql"
	// DialectSQLite targets local pure-Go SQLite via modernc.org/sqlite.
	DialectSQLite Dialect = "sqlite"
)

// Placeholder returns the 1-based positional parameter placeholder for d
// ("@p1" for SQL Server, "?1" for SQLite).
func (d Dialect) Placeholder(index int) string {
	switch d {
	case DialectMSSQL:
		return fmt.Sprintf("@p%d", index)
	case DialectSQLite:
		return fmt.Sprintf("?%d", index)
	default:
		return fmt.Sprintf("?%d", index)
	}
}

// LimitOffset returns the pagination clause referencing the 1-based limit and offset parameters.
func (d Dialect) LimitOffset(limitIdx, offsetIdx int) string {
	switch d {
	case DialectMSSQL:
		return fmt.Sprintf("OFFSET @p%d ROWS FETCH NEXT @p%d ROWS ONLY", offsetIdx, limitIdx)
	case DialectSQLite:
		return fmt.Sprintf("LIMIT ?%d OFFSET ?%d", limitIdx, offsetIdx)
	default:
		return fmt.Sprintf("LIMIT ?%d OFFSET ?%d", limitIdx, offsetIdx)
	}
}

// QuoteIdent safely quotes a single SQL identifier according to d.
func (d Dialect) QuoteIdent(ident string) string {
	switch d {
	case DialectMSSQL:
		return "[" + strings.ReplaceAll(ident, "]", "]]") + "]"
	case DialectSQLite:
		return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
	default:
		return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
	}
}

// NextRowVersion returns a new 8-byte big-endian optimistic-concurrency token
// strictly greater than current, matching SQL Server's monotonic rowversion semantics
// when running on SQLite.
func NextRowVersion(current domain.RowVersion) domain.RowVersion {
	var v uint64
	if len(current) == domain.RowVersionLen {
		v = binary.BigEndian.Uint64(current)
	}
	v++
	next := make(domain.RowVersion, domain.RowVersionLen)
	binary.BigEndian.PutUint64(next, v)
	return next
}
