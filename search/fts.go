// Package search provides a pure-Go SQLite FTS5 full-text search index over
// okuri's active operational entities (consignments, customers, items, parts,
// carrier tracking numbers, and serial numbers) with BM25 relevance ranking.
package search

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/jobs"
)

const (
	defaultSearchLimit     = 25
	maxSearchLimit         = 100
	maxQueryTokens         = 8
	maxSourceRowsPerEntity = 50000
	initialDocsCapacity    = 2048
	ftsRebuildTimeout      = 2 * time.Minute

	metaKeyDocCount  = "doc_count"
	metaKeyIndexedAt = "last_indexed_at"
)

// Hit represents a single BM25-ranked full-text search result.
type Hit struct {
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle"`
	Snippet    string `json:"snippet"`
}

// Response bundles search hits with FTS index freshness metadata.
type Response struct {
	Query         string `json:"query"`
	Hits          []Hit  `json:"hits"`
	IndexedDocs   int64  `json:"indexed_docs"`
	LastIndexedAt string `json:"last_indexed_at,omitempty"`
}

// Index manages the local SQLite FTS5 virtual table (_okuri_fts) fed from source.
type Index struct {
	source  *db.Handle
	indexDB *db.Handle
	logger  *slog.Logger

	mu sync.Mutex // serializes Rebuild calls
}

// NewIndex constructs an [Index] reading operational records from source and storing
// the FTS5 index in indexDB (which must be a SQLite handle; in sqlite mode source == indexDB).
func NewIndex(source, indexDB *db.Handle, logger *slog.Logger) (*Index, error) {
	if source == nil || indexDB == nil {
		return nil, db.ErrNilDB
	}
	if indexDB.Dialect() != db.DialectSQLite {
		return nil, fmt.Errorf("%w: search index requires sqlite handle", db.ErrWrongDialect)
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Index{
		source:  source,
		indexDB: indexDB,
		logger:  logger,
	}, nil
}

// Init creates the FTS5 virtual table and metadata table idempotently.
func (idx *Index) Init(ctx context.Context) error {
	stmts := []string{
		`CREATE VIRTUAL TABLE IF NOT EXISTS _okuri_fts USING fts5(
			entity_type UNINDEXED,
			entity_id UNINDEXED,
			title,
			subtitle,
			body,
			tokenize='unicode61 remove_diacritics 2'
		)`,
		`CREATE TABLE IF NOT EXISTS _okuri_fts_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := idx.indexDB.Writer().ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("init fts5 schema: %w", err)
		}
	}
	return nil
}

type indexDoc struct {
	entityType string
	entityID   string
	title      string
	subtitle   string
	body       string
}

// Rebuild refreshes _okuri_fts from the 6 active operational tables in source
// and swaps the index contents atomically inside a single SQLite write transaction.
func (idx *Index) Rebuild(ctx context.Context) (int64, error) {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	if err := idx.Init(ctx); err != nil {
		return 0, err
	}

	docs := make([]indexDoc, 0, initialDocsCapacity)
	loaders := []func(context.Context) []indexDoc{
		idx.loadConsignmentDocs,
		idx.loadCustomerDocs,
		idx.loadItemDocs,
		idx.loadPartDocs,
		idx.loadTrackingDocs,
		idx.loadSerialDocs,
	}
	for _, load := range loaders {
		if ctx.Err() != nil {
			return 0, fmt.Errorf("rebuild fts canceled: %w", ctx.Err())
		}
		docs = append(docs, load(ctx)...)
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	count := int64(len(docs))

	err := db.WithTx(ctx, idx.indexDB.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(txCtx, `DELETE FROM _okuri_fts`); err != nil {
			return fmt.Errorf("clear fts: %w", err)
		}
		stmt, err := tx.PrepareContext(
			txCtx,
			`INSERT INTO _okuri_fts (entity_type, entity_id, title, subtitle, body) VALUES (?1, ?2, ?3, ?4, ?5)`,
		)
		if err != nil {
			return fmt.Errorf("prepare fts insert: %w", err)
		}
		defer func() { _ = stmt.Close() }()

		for _, d := range docs {
			if _, execErr := stmt.ExecContext(txCtx, d.entityType, d.entityID, d.title, d.subtitle, d.body); execErr != nil {
				return fmt.Errorf("insert fts doc: %w", execErr)
			}
		}
		if _, err := tx.ExecContext(
			txCtx,
			`INSERT OR REPLACE INTO _okuri_fts_meta (key, value) VALUES (?1, ?2), (?3, ?4)`,
			metaKeyDocCount, strconv.FormatInt(count, 10),
			metaKeyIndexedAt, nowStr,
		); err != nil {
			return fmt.Errorf("update fts meta: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("commit fts rebuild: %w", err)
	}
	idx.logger.InfoContext(ctx, "fts5 search index rebuilt", "docs", count)
	return count, nil
}

// Query executes a BM25-ranked prefix full-text search against _okuri_fts.
func (idx *Index) Query(ctx context.Context, rawQuery string, limit int) (Response, error) {
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}

	resp := Response{
		Query: strings.TrimSpace(rawQuery),
		Hits:  []Hit{},
	}
	resp.IndexedDocs, resp.LastIndexedAt = idx.readMeta(ctx)

	matchExpr := buildFTSMatchExpr(rawQuery)
	if matchExpr == "" {
		return resp, nil
	}

	const q = `SELECT entity_type, entity_id, title, subtitle,
		snippet(_okuri_fts, 4, '[', ']', '…', 12)
		FROM _okuri_fts
		WHERE _okuri_fts MATCH ?1
		ORDER BY bm25(_okuri_fts, 0.0, 0.0, 5.0, 2.0, 1.0) ASC
		LIMIT ?2`

	rows, err := idx.indexDB.Reader().QueryContext(ctx, q, matchExpr, limit)
	if err != nil {
		return resp, fmt.Errorf("fts query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var h Hit
		if scanErr := rows.Scan(&h.EntityType, &h.EntityID, &h.Title, &h.Subtitle, &h.Snippet); scanErr != nil {
			return resp, fmt.Errorf("scan fts hit: %w", scanErr)
		}
		resp.Hits = append(resp.Hits, h)
	}
	if rErr := rows.Err(); rErr != nil {
		return resp, fmt.Errorf("iterate fts hits: %w", rErr)
	}
	return resp, nil
}

// NewRefreshJob returns a scheduled [jobs.Job] that periodically rebuilds _okuri_fts.
func (idx *Index) NewRefreshJob(interval time.Duration) jobs.Job {
	return jobs.Job{
		Name:     "fts5-search-refresh",
		Interval: interval,
		Timeout:  ftsRebuildTimeout,
		Fn: func(ctx context.Context) error {
			_, err := idx.Rebuild(ctx)
			return err
		},
	}
}

func (idx *Index) readMeta(ctx context.Context) (int64, string) {
	rows, err := idx.indexDB.Reader().QueryContext(ctx, `SELECT key, value FROM _okuri_fts_meta`)
	if err != nil {
		return 0, ""
	}
	defer func() { _ = rows.Close() }()
	var count int64
	var indexedAt string
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) != nil {
			continue
		}
		switch k {
		case metaKeyDocCount:
			count, _ = strconv.ParseInt(v, 10, 64)
		case metaKeyIndexedAt:
			indexedAt = v
		}
	}
	_ = rows.Err()
	return count, indexedAt
}

// buildFTSMatchExpr safely converts free-text user input into an FTS5 prefix
// AND expression (`"tok1"* "tok2"*`), stripping special characters so malformed
// syntax can never fail an FTS5 MATCH query.
func buildFTSMatchExpr(raw string) string {
	cleaned := strings.NewReplacer(`"`, " ", `'`, " ", `*`, " ", `(`, " ", `)`, " ", `:`, " ").Replace(raw)
	fields := strings.Fields(cleaned)
	if len(fields) == 0 {
		return ""
	}
	if len(fields) > maxQueryTokens {
		fields = fields[:maxQueryTokens]
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		parts = append(parts, `"`+f+`"*`)
	}
	return strings.Join(parts, " ")
}

func (idx *Index) loadConsignmentDocs(ctx context.Context) []indexDoc {
	q := `SELECT idConsignment, COALESCE(nConsignmentNumber, 0), COALESCE(sCompany, ''),
		COALESCE(sDestinationCountry, ''), COALESCE(sState, ''), COALESCE(sGRCustomerVATNumber, '')
		FROM dConsignment`
	rows, err := idx.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []indexDoc
	for rows.Next() && len(out) < maxSourceRowsPerEntity {
		var id, num int
		var co, dest, st, vat string
		if rows.Scan(&id, &num, &co, &dest, &st, &vat) != nil {
			continue
		}
		out = append(out, indexDoc{
			entityType: "consignment",
			entityID:   strconv.Itoa(id),
			title:      fmt.Sprintf("Consignment #%d", num),
			subtitle:   fmt.Sprintf("Company %s · %s · %s", strings.TrimSpace(co), strings.TrimSpace(dest), strings.TrimSpace(st)),
			body:       strings.TrimSpace(fmt.Sprintf("%d %s %s %s %s", num, co, dest, st, vat)),
		})
	}
	_ = rows.Err()
	return out
}

func (idx *Index) loadCustomerDocs(ctx context.Context) []indexDoc {
	q := `SELECT sName1, COALESCE(sStreet1, ''), COALESCE(sZip, ''), COALESCE(sCity, '')
		FROM bAddress WHERE sType IN ('D', 'I') AND sName1 IS NOT NULL AND sName1 <> ''
		GROUP BY sName1, COALESCE(sStreet1, ''), COALESCE(sZip, ''), COALESCE(sCity, '')`
	rows, err := idx.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []indexDoc
	for rows.Next() && len(out) < maxSourceRowsPerEntity {
		var name, street, zip, city string
		if rows.Scan(&name, &street, &zip, &city) != nil {
			continue
		}
		name, street, zip, city = strings.TrimSpace(name), strings.TrimSpace(street), strings.TrimSpace(zip), strings.TrimSpace(city)
		out = append(out, indexDoc{
			entityType: "customer",
			entityID:   name,
			title:      name,
			subtitle:   strings.TrimSpace(fmt.Sprintf("%s %s %s", street, zip, city)),
			body:       strings.TrimSpace(fmt.Sprintf("%s %s %s %s", name, street, zip, city)),
		})
	}
	_ = rows.Err()
	return out
}

func (idx *Index) loadItemDocs(ctx context.Context) []indexDoc {
	q := `SELECT i.idDocumentItem, COALESCE(i.idDocument, 0), COALESCE(c.idConsignment, 0),
		COALESCE(c.nConsignmentNumber, 0), COALESCE(i.sPart, ''), COALESCE(i.sPartDescription1, '')
		FROM dDocumentItem i
		LEFT JOIN dConsignment c ON c.idMainDocument = i.idDocument`
	rows, err := idx.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []indexDoc
	for rows.Next() && len(out) < maxSourceRowsPerEntity {
		var id, docID, consID, consNum int
		var part, desc string
		if rows.Scan(&id, &docID, &consID, &consNum, &part, &desc) != nil {
			continue
		}
		part, desc = strings.TrimSpace(part), strings.TrimSpace(desc)
		if part == "" && desc == "" {
			continue
		}
		targetID := docID
		sub := fmt.Sprintf("Document #%d · %s", docID, desc)
		if consID > 0 {
			targetID = consID
			sub = fmt.Sprintf("Consignment #%d · %s", consNum, desc)
		}
		out = append(out, indexDoc{
			entityType: "item",
			entityID:   strconv.Itoa(targetID),
			title:      part,
			subtitle:   strings.TrimSpace(sub),
			body:       strings.TrimSpace(part + " " + desc),
		})
	}
	_ = rows.Err()
	return out
}

func (idx *Index) loadPartDocs(ctx context.Context) []indexDoc {
	q := `SELECT COALESCE(sCompany, ''), COALESCE(sPart, ''), COALESCE(sDescription1, ''), COALESCE(sCommodityCode, '')
		FROM bPart WHERE sPart IS NOT NULL AND sPart <> ''`
	rows, err := idx.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []indexDoc
	for rows.Next() && len(out) < maxSourceRowsPerEntity {
		var co, part, desc, cc string
		if rows.Scan(&co, &part, &desc, &cc) != nil {
			continue
		}
		co, part, desc, cc = strings.TrimSpace(co), strings.TrimSpace(part), strings.TrimSpace(desc), strings.TrimSpace(cc)
		out = append(out, indexDoc{
			entityType: "part",
			entityID:   co + "/" + part,
			title:      part,
			subtitle:   strings.TrimSpace(fmt.Sprintf("Company %s · %s", co, desc)),
			body:       strings.TrimSpace(fmt.Sprintf("%s %s %s %s", co, part, desc, cc)),
		})
	}
	_ = rows.Err()
	return out
}

func (idx *Index) loadTrackingDocs(ctx context.Context) []indexDoc {
	q := `SELECT COALESCE(sTrackingNumber, ''), COALESCE(sNVE, ''), COALESCE(sLabel, '')
		FROM dPackingData WHERE (sTrackingNumber IS NOT NULL AND sTrackingNumber <> '') OR (sNVE IS NOT NULL AND sNVE <> '')`
	rows, err := idx.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []indexDoc
	for rows.Next() && len(out) < maxSourceRowsPerEntity {
		var trk, nve, lbl string
		if rows.Scan(&trk, &nve, &lbl) != nil {
			continue
		}
		trk, nve, lbl = strings.TrimSpace(trk), strings.TrimSpace(nve), strings.TrimSpace(lbl)
		title := trk
		if title == "" {
			title = nve
		}
		out = append(out, indexDoc{
			entityType: "tracking",
			entityID:   title,
			title:      title,
			subtitle:   strings.TrimSpace(fmt.Sprintf("NVE %s · %s", nve, lbl)),
			body:       strings.TrimSpace(fmt.Sprintf("%s %s %s", trk, nve, lbl)),
		})
	}
	_ = rows.Err()
	return out
}

func (idx *Index) loadSerialDocs(ctx context.Context) []indexDoc {
	q := `SELECT COALESCE(sSerialNumber, ''), COALESCE(sDescription, '')
		FROM dDocumentItemSerialNumber WHERE sSerialNumber IS NOT NULL AND sSerialNumber <> ''`
	rows, err := idx.source.Reader().QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []indexDoc
	for rows.Next() && len(out) < maxSourceRowsPerEntity {
		var sn, desc string
		if rows.Scan(&sn, &desc) != nil {
			continue
		}
		sn, desc = strings.TrimSpace(sn), strings.TrimSpace(desc)
		out = append(out, indexDoc{
			entityType: "serial",
			entityID:   sn,
			title:      sn,
			subtitle:   desc,
			body:       strings.TrimSpace(sn + " " + desc),
		})
	}
	_ = rows.Err()
	return out
}
