package v2

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

const defaultConsignmentPageLimit = 100

// EnrichConsignments populates EffectiveState, RecipientID, and canonical RecipientName
// on every consignment in items via a single batched okuri.db lookup.
func (s *Store) EnrichConsignments(ctx context.Context, items []domain.Consignment) {
	if s == nil || s.h == nil || len(items) == 0 {
		return
	}
	phs := make([]string, len(items))
	args := make([]any, len(items))
	for i, c := range items {
		phs[i] = fmt.Sprintf("?%d", i+1)
		args[i] = c.ID
	}
	q := fmt.Sprintf(`
		SELECT c.id,
		       COALESCE(es.effective_state, c.state),
		       COALESCE(cm_parent.id, cu.id, 0),
		       COALESCE(NULLIF(cm_parent.name, ''), NULLIF(cu.name, ''), c.recipient_name, '')
		FROM consignments c
		LEFT JOIN consignment_effective_states es ON es.consignment_id = c.id
		LEFT JOIN customers cu ON cu.id = c.customer_id
		LEFT JOIN customer_merges cm ON cm.alias_key = cu.canonical_key
		LEFT JOIN customers cm_parent ON cm_parent.canonical_key = cm.canonical_key
		WHERE c.id IN (%s)`, strings.Join(phs, ","))

	rows, err := s.h.Reader().QueryContext(ctx, q, args...)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()

	type enrichInfo struct {
		effState string
		recID    int64
		recName  string
	}
	byID := make(map[int]enrichInfo, len(items))
	for rows.Next() {
		var cid int
		var eff, rname string
		var rid int64
		if rows.Scan(&cid, &eff, &rid, &rname) == nil {
			byID[cid] = enrichInfo{
				effState: strings.TrimSpace(eff),
				recID:    rid,
				recName:  strings.TrimSpace(rname),
			}
		}
	}
	_ = rows.Err()

	for i := range items {
		if hit, ok := byID[items[i].ID]; ok {
			if hit.effState != "" {
				items[i].EffectiveState = domain.ConsignmentState(hit.effState)
			}
			items[i].RecipientID = hit.recID
			items[i].RecipientName = hit.recName
		}
	}
}

// GetEffectiveStateBuckets aggregates shipment counts by derived effective_state.
func (s *Store) GetEffectiveStateBuckets(ctx context.Context, excludeCompanies ...string) ([]store.CountBucket, error) {
	where, args := buildCompanyExcludeWhere(excludeCompanies)
	query := `
		SELECT es.effective_state, COUNT(*)
		FROM consignments c
		JOIN consignment_effective_states es ON es.consignment_id = c.id` + where + `
		GROUP BY es.effective_state
		ORDER BY COUNT(*) DESC, es.effective_state ASC`

	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query effective state buckets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]store.CountBucket, 0)
	for rows.Next() {
		var b store.CountBucket
		if sErr := rows.Scan(&b.Code, &b.Count); sErr != nil {
			return nil, fmt.Errorf("scan effective state bucket: %w", sErr)
		}
		out = append(out, b)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate effective state buckets: %w", rErr)
	}
	return out, nil
}

// GetConsignmentFacets returns company, normalized destination-country, and
// effective-state facet buckets directly from okuri.db, respecting company
// visibility exclusions so dropdown counts always match ListConsignmentsByFilter.
func (s *Store) GetConsignmentFacets(
	ctx context.Context,
	companyNames map[string]string,
	excludeCompanies ...string,
) (store.ConsignmentFacets, error) {
	where, args := buildCompanyExcludeWhere(excludeCompanies)

	companies, err := s.queryFacetBuckets(ctx,
		`SELECT COALESCE(c.company_code, ''), COUNT(*) FROM consignments c`+where+` GROUP BY c.company_code ORDER BY COUNT(*) DESC`,
		args...,
	)
	if err != nil {
		return store.ConsignmentFacets{}, fmt.Errorf("v2 facets companies: %w", err)
	}
	for i := range companies {
		if name, ok := companyNames[strings.TrimSpace(companies[i].Code)]; ok {
			companies[i].Name = name
		}
	}

	countries, err := s.queryFacetBuckets(ctx,
		`SELECT COALESCE(c.destination_country, ''), COUNT(*) FROM consignments c`+where+` GROUP BY c.destination_country ORDER BY COUNT(*) DESC`,
		args...,
	)
	if err != nil {
		return store.ConsignmentFacets{}, fmt.Errorf("v2 facets countries: %w", err)
	}

	states, err := s.GetEffectiveStateBuckets(ctx, excludeCompanies...)
	if err != nil {
		return store.ConsignmentFacets{}, fmt.Errorf("v2 facets states: %w", err)
	}

	return store.ConsignmentFacets{
		Companies: companies,
		Countries: countries,
		States:    states,
	}, nil
}

func (s *Store) queryFacetBuckets(ctx context.Context, query string, args ...any) ([]store.CountBucket, error) {
	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query facet buckets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]store.CountBucket, 0, 16)
	for rows.Next() {
		var code string
		var cnt int64
		if sErr := rows.Scan(&code, &cnt); sErr != nil {
			return nil, fmt.Errorf("scan facet bucket: %w", sErr)
		}
		out = append(out, store.CountBucket{Code: strings.TrimSpace(code), Count: cnt})
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate facet buckets: %w", rErr)
	}
	return out, nil
}

// GetEffectiveTimeline returns monthly stacked shipment counts grouped by derived effective_state.
func (s *Store) GetEffectiveTimeline(
	ctx context.Context,
	countries []string,
	states []string,
	excludeCompanies ...string,
) ([]store.TimelinePoint, error) {
	var conds []string
	var args []any
	conds = append(conds, "LENGTH(c.consignment_date) >= 7")

	if cleaned := cleanNonEmptyStrings(countries); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, v := range cleaned {
			args = append(args, strings.ToUpper(v))
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf("UPPER(c.destination_country) IN (%s)", strings.Join(phs, ",")))
	}
	if cleaned := cleanNonEmptyStrings(states); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, v := range cleaned {
			args = append(args, strings.ToUpper(v))
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf("UPPER(es.effective_state) IN (%s)", strings.Join(phs, ",")))
	}
	if cleaned := cleanNonEmptyStrings(excludeCompanies); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, v := range cleaned {
			args = append(args, v)
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf("c.company_code NOT IN (%s)", strings.Join(phs, ",")))
	}

	query := `
		SELECT SUBSTR(c.consignment_date, 1, 7) AS period, es.effective_state, COUNT(*)
		FROM consignments c
		JOIN consignment_effective_states es ON es.consignment_id = c.id
		WHERE ` + strings.Join(conds, " AND ") + `
		GROUP BY period, es.effective_state
		ORDER BY period ASC`

	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query effective timeline: %w", err)
	}
	defer func() { _ = rows.Close() }()

	byPeriod := make(map[string]*store.TimelinePoint)
	periods := make([]string, 0)
	for rows.Next() {
		var period, st string
		var cnt int64
		if sErr := rows.Scan(&period, &st, &cnt); sErr != nil {
			return nil, fmt.Errorf("scan effective timeline row: %w", sErr)
		}
		pt, exists := byPeriod[period]
		if !exists {
			pt = &store.TimelinePoint{Period: period, Counts: make(map[string]int64)}
			byPeriod[period] = pt
			periods = append(periods, period)
		}
		pt.Counts[st] += cnt
		pt.Total += cnt
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate effective timeline: %w", rErr)
	}
	slices.Sort(periods)
	out := make([]store.TimelinePoint, 0, len(periods))
	for _, p := range periods {
		out = append(out, *byPeriod[p])
	}
	return out, nil
}

// ListConsignmentsByFilter queries native okuri.db consignments filtered by derived
// effective_state, sender company, destination, date range, number, and free-text search,
// returning (page, totalCount, filteredCount, err).
func (s *Store) ListConsignmentsByFilter(
	ctx context.Context,
	f store.ConsignmentFilter,
) ([]domain.Consignment, int64, int64, error) {
	limit := f.Page.Limit
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultConsignmentPageLimit
	}
	offset := max(f.Page.Offset, 0)

	baseWhere, baseArgs := buildCompanyExcludeWhere(f.ExcludeCompanies)
	var total int64
	if err := s.h.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM consignments c`+baseWhere, baseArgs...).Scan(&total); err != nil {
		return nil, 0, 0, fmt.Errorf("count total consignments: %w", err)
	}

	where, args := buildConsignmentFilterSQL(f)
	fromJoin := `
		FROM consignments c
		JOIN consignment_effective_states es ON es.consignment_id = c.id
		LEFT JOIN customers cu ON cu.id = c.customer_id
		LEFT JOIN customer_merges cm ON cm.alias_key = cu.canonical_key
		LEFT JOIN customers cm_parent ON cm_parent.canonical_key = cm.canonical_key`

	var filtered int64
	if err := s.h.Reader().QueryRowContext(ctx, `SELECT COUNT(*) `+fromJoin+where, args...).Scan(&filtered); err != nil {
		return nil, total, 0, fmt.Errorf("count filtered consignments: %w", err)
	}

	orderSQL := consignmentOrderSQL(f.Page.SortBy, f.Page.SortDir)
	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT c.id, c.legacy_guid, c.company_code, c.consignment_number, c.consignment_date,
		       c.state, es.effective_state, c.main_document_id, c.destination_country,
		       c.customer_vat, c.document_count,
		       COALESCE(cm_parent.id, cu.id, 0),
		       COALESCE(NULLIF(cm_parent.name, ''), NULLIF(cu.name, ''), c.recipient_name, '')
		%s%s
		ORDER BY %s
		LIMIT ?%d OFFSET ?%d`,
		fromJoin, where, orderSQL, len(args)-1, len(args),
	)

	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, total, filtered, fmt.Errorf("list consignments by filter: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]domain.Consignment, 0, limit)
	for rows.Next() {
		var c domain.Consignment
		var dtStr, rawSt, effSt string
		if sErr := rows.Scan(
			&c.ID, &c.GUID, &c.Company, &c.ConsignmentNumber, &dtStr,
			&rawSt, &effSt, &c.MainDocumentID, &c.DestinationCountry,
			&c.CustomerVATNumber, &c.DocumentCount,
			&c.RecipientID, &c.RecipientName,
		); sErr != nil {
			return nil, total, filtered, fmt.Errorf("scan consignment: %w", sErr)
		}
		if parsed, pErr := time.Parse(time.DateOnly, dtStr); pErr == nil {
			c.ConsignmentDate = parsed
		}
		c.State = domain.ConsignmentState(rawSt)
		c.EffectiveState = domain.ConsignmentState(effSt)
		out = append(out, c)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, total, filtered, fmt.Errorf("iterate consignments: %w", rErr)
	}
	return out, total, filtered, nil
}

func buildCompanyExcludeWhere(excludeCompanies []string) (string, []any) {
	cleaned := cleanNonEmptyStrings(excludeCompanies)
	if len(cleaned) == 0 {
		return "", nil
	}
	args := make([]any, len(cleaned))
	phs := make([]string, len(cleaned))
	for i, co := range cleaned {
		args[i] = co
		phs[i] = fmt.Sprintf("?%d", i+1)
	}
	return fmt.Sprintf(" WHERE c.company_code NOT IN (%s)", strings.Join(phs, ",")), args
}

func expandCountryFilterValues(raw string) []string {
	vals := splitCSVNonEmpty(raw)
	seen := make(map[string]struct{}, len(vals)*2)
	expanded := make([]string, 0, len(vals)*2)
	add := func(code string) {
		if code == "" {
			return
		}
		if _, ok := seen[code]; !ok {
			seen[code] = struct{}{}
			expanded = append(expanded, code)
		}
	}
	for _, v := range vals {
		add(strings.ToUpper(v))
		add(NormalizeCountryISO2(v))
	}
	return expanded
}

func appendInCondition(conds *[]string, args *[]any, expr string, vals []string) {
	if len(vals) == 0 {
		return
	}
	phs := make([]string, len(vals))
	for i, v := range vals {
		*args = append(*args, v)
		phs[i] = fmt.Sprintf("?%d", len(*args))
	}
	*conds = append(*conds, fmt.Sprintf("%s IN (%s)", expr, strings.Join(phs, ",")))
}

func buildConsignmentFilterSQL(f store.ConsignmentFilter) (string, []any) {
	var conds []string
	var args []any

	if cleaned := cleanNonEmptyStrings(f.ExcludeCompanies); len(cleaned) > 0 {
		phs := make([]string, len(cleaned))
		for i, co := range cleaned {
			args = append(args, co)
			phs[i] = fmt.Sprintf("?%d", len(args))
		}
		conds = append(conds, fmt.Sprintf("c.company_code NOT IN (%s)", strings.Join(phs, ",")))
	}
	if co := strings.TrimSpace(f.Company); co != "" {
		appendInCondition(&conds, &args, "c.company_code", splitCSVNonEmpty(co))
	}
	if st := strings.TrimSpace(string(f.State)); st != "" {
		vals := splitCSVNonEmpty(st)
		for i := range vals {
			vals[i] = strings.ToUpper(vals[i])
		}
		appendInCondition(&conds, &args, "UPPER(es.effective_state)", vals)
	}
	if dest := strings.TrimSpace(f.DestinationCountry); dest != "" {
		appendInCondition(&conds, &args, "UPPER(c.destination_country)", expandCountryFilterValues(dest))
	}
	if f.ConsignmentNumber > 0 {
		args = append(args, f.ConsignmentNumber)
		conds = append(conds, fmt.Sprintf("c.consignment_number = ?%d", len(args)))
	}
	if f.DateFrom != nil {
		args = append(args, f.DateFrom.Format(time.DateOnly))
		conds = append(conds, fmt.Sprintf("c.consignment_date >= ?%d", len(args)))
	}
	if f.DateTo != nil {
		args = append(args, f.DateTo.Format(time.DateOnly))
		conds = append(conds, fmt.Sprintf("c.consignment_date <= ?%d", len(args)))
	}
	if q := strings.TrimSpace(f.Search); q != "" {
		like := "%" + q + "%"
		args = append(args, like)
		p := len(args)
		conds = append(conds, fmt.Sprintf(
			`(CAST(c.consignment_number AS TEXT) LIKE ?%d OR c.company_code LIKE ?%d OR c.destination_country LIKE ?%d
			  OR c.recipient_name LIKE ?%d OR COALESCE(cu.name, '') LIKE ?%d OR COALESCE(cm_parent.name, '') LIKE ?%d
			  OR c.customer_vat LIKE ?%d)`,
			p, p, p, p, p, p, p,
		))
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func splitCSVNonEmpty(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func consignmentOrderSQL(sortBy, sortDir string) string {
	dir := "DESC"
	if strings.EqualFold(strings.TrimSpace(sortDir), "asc") {
		dir = "ASC"
	}
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "number", "consignment_number":
		return "c.consignment_number " + dir + ", c.id " + dir
	case "company", "sender":
		return "c.company_code " + dir + ", c.consignment_date DESC, c.id DESC"
	case "recipient":
		return "COALESCE(NULLIF(cm_parent.name, ''), NULLIF(cu.name, ''), c.recipient_name, '') COLLATE NOCASE " + dir + ", c.id DESC"
	case "dest", "country", "destination_country":
		return "c.destination_country " + dir + ", c.consignment_date DESC, c.id DESC"
	case "state", "status":
		return "es.effective_state " + dir + ", c.consignment_date DESC, c.id DESC"
	case "docs", "document_count":
		return "c.document_count " + dir + ", c.id DESC"
	default:
		return "c.consignment_date " + dir + ", c.id " + dir
	}
}
