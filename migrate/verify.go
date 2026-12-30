package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/otuschhoff/okuri/db"
)

// TableVerifyResult compares row count and streaming SHA-256 checksum for one table.
type TableVerifyResult struct {
	TableName      string `json:"table_name"`
	SourceRows     int64  `json:"source_rows"`
	TargetRows     int64  `json:"target_rows"`
	SourceChecksum string `json:"source_checksum"`
	TargetChecksum string `json:"target_checksum"`
	Matched        bool   `json:"matched"`
	MismatchReason string `json:"mismatch_reason,omitempty"`
}

// VerifyReport aggregates verification across every source user table.
type VerifyReport struct {
	Tables          []TableVerifyResult `json:"tables"`
	AllMatched      bool                `json:"all_matched"`
	TotalSourceRows int64               `json:"total_source_rows"`
	TotalTargetRows int64               `json:"total_target_rows"`
	CheckedAt       time.Time           `json:"checked_at"`
}

// VerifyAll verifies row counts and streaming canonical SHA-256 checksums across all tables.
func VerifyAll(ctx context.Context, src, dst *db.Handle, tables []TableSchema) (VerifyReport, error) {
	report := VerifyReport{
		Tables:     make([]TableVerifyResult, 0, len(tables)),
		AllMatched: true,
		CheckedAt:  time.Now().UTC(),
	}
	for _, tbl := range tables {
		res, err := VerifyTable(ctx, src, dst, tbl)
		if err != nil {
			return VerifyReport{}, err
		}
		report.Tables = append(report.Tables, res)
		report.TotalSourceRows += res.SourceRows
		report.TotalTargetRows += res.TargetRows
		if !res.Matched {
			report.AllMatched = false
		}
	}
	return report, nil
}

// VerifyTable streams rows from src and dst in deterministic order and compares counts and SHA-256 hashes.
func VerifyTable(ctx context.Context, src, dst *db.Handle, tbl TableSchema) (TableVerifyResult, error) {
	srcRows, srcSum, err := streamTableChecksum(ctx, src, tbl)
	if err != nil {
		return TableVerifyResult{}, fmt.Errorf("checksum source %q: %w", tbl.Name, err)
	}
	dstRows, dstSum, err := streamTableChecksum(ctx, dst, tbl)
	if err != nil {
		return TableVerifyResult{}, fmt.Errorf("checksum target %q: %w", tbl.Name, err)
	}

	res := TableVerifyResult{
		TableName:      tbl.Name,
		SourceRows:     srcRows,
		TargetRows:     dstRows,
		SourceChecksum: srcSum,
		TargetChecksum: dstSum,
		Matched:        srcRows == dstRows && srcSum == dstSum,
	}
	if srcRows != dstRows {
		res.MismatchReason = fmt.Sprintf("row count mismatch: source=%d target=%d", srcRows, dstRows)
	} else if srcSum != dstSum {
		res.MismatchReason = "content checksum mismatch"
	}
	return res, nil
}

func streamTableChecksum(ctx context.Context, h *db.Handle, tbl TableSchema) (int64, string, error) {
	query := buildFullSelectQuery(h.Dialect(), tbl)
	rows, err := h.Reader().QueryContext(ctx, query)
	if err != nil {
		return 0, "", fmt.Errorf("query %q: %w", tbl.Name, err)
	}
	defer func() { _ = rows.Close() }()

	hasher := sha256.New()
	colCount := len(tbl.Columns)
	raw := make([]any, colCount)
	ptrs := make([]any, colCount)
	for i := range colCount {
		ptrs[i] = &raw[i]
	}

	var count int64
	for rows.Next() {
		if scanErr := rows.Scan(ptrs...); scanErr != nil {
			return 0, "", fmt.Errorf("scan %q: %w", tbl.Name, scanErr)
		}
		for i, col := range tbl.Columns {
			canonical := canonicalizeCell(normalizeValueForSQLite(raw[i], col))
			_, _ = hasher.Write([]byte(strconv.Itoa(len(canonical))))
			_, _ = hasher.Write([]byte{':'})
			_, _ = hasher.Write([]byte(canonical))
			_, _ = hasher.Write([]byte{'|'})
		}
		_, _ = hasher.Write([]byte{'\n'})
		count++
	}
	if err := rows.Err(); err != nil {
		return 0, "", fmt.Errorf("iterate %q: %w", tbl.Name, err)
	}
	return count, hex.EncodeToString(hasher.Sum(nil)), nil
}

func canonicalizeCell(val any) string {
	switch v := val.(type) {
	case nil:
		return "<NULL>"
	case int64:
		return "i:" + strconv.FormatInt(v, 10)
	case float64:
		return "f:" + strconv.FormatFloat(v, 'g', -1, 64)
	case string:
		return "s:" + v
	case []byte:
		return "b:" + hex.EncodeToString(v)
	default:
		return fmt.Sprintf("v:%v", v)
	}
}
