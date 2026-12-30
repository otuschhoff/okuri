// Package db provides dual-dialect database connectivity (SQL Server via
// Kerberos/GSSAPI + mandatory TLS and pure-Go SQLite via modernc.org/sqlite),
// panic-safe transaction management, hot backups, and readiness probes.
package db

import (
	"encoding/binary"
	"strconv"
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

// Valid reports whether d is a supported SQL [Dialect].
func (d Dialect) Valid() bool {
	return d == DialectMSSQL || d == DialectSQLite
}

// Placeholder returns the 1-based positional parameter placeholder for d
// ("@p1" for SQL Server, "?1" for SQLite).
func (d Dialect) Placeholder(index int) string {
	idx := strconv.Itoa(index)
	switch d {
	case DialectMSSQL:
		return "@p" + idx
	case DialectSQLite:
		return "?" + idx
	default:
		return "?" + idx
	}
}

// LimitOffset returns the pagination clause referencing the 1-based limit and offset parameters.
func (d Dialect) LimitOffset(limitIdx, offsetIdx int) string {
	lim := strconv.Itoa(limitIdx)
	off := strconv.Itoa(offsetIdx)
	switch d {
	case DialectMSSQL:
		return "OFFSET @p" + off + " ROWS FETCH NEXT @p" + lim + " ROWS ONLY"
	case DialectSQLite:
		return "LIMIT ?" + lim + " OFFSET ?" + off
	default:
		return "LIMIT ?" + lim + " OFFSET ?" + off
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
