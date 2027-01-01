package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

const (
	mergeReasonTypo          = "typo"
	mergeReasonRename        = "rename"
	mergeReasonFormerAddress = "former_address"

	dupConfidenceObvious   = "obvious"
	dupConfidenceSuggested = "suggested"

	obviousNameSimThreshold   = 0.84
	suggestedNameSimThreshold = 0.65
	streetSimThreshold        = 0.70
	minRenameStreetLen        = 6
	minClusterSize            = 2
	highVolumeOrders          = 10
	medVolumeOrders           = 3
)

// CustomerVariant represents one concrete address entry inside a consolidated customer cluster
// (either the canonical master or one of its merged legacy aliases).
type CustomerVariant struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Street      string `json:"street"`
	Zip         string `json:"zip"`
	City        string `json:"city"`
	Country     string `json:"country"`
	OrderCount  int64  `json:"order_count"`
	IsCanonical bool   `json:"is_canonical"`
	Reason      string `json:"reason,omitempty"`
	MergedBy    string `json:"merged_by,omitempty"`
	MergedAt    string `json:"merged_at,omitempty"`
}

// CustomerCluster returns the canonical master customer alongside all merged legacy aliases.
type CustomerCluster struct {
	RequestedID int64             `json:"requested_id"`
	WasAlias    bool              `json:"was_alias"`
	TotalOrders int64             `json:"total_orders"`
	Canonical   CustomerVariant   `json:"canonical"`
	Aliases     []CustomerVariant `json:"aliases"`
}

// DuplicateCluster represents a detected set of duplicate or renamed customer entries
// sharing a suggested canonical master.
type DuplicateCluster struct {
	Confidence      string            `json:"confidence"` // "obvious" or "suggested"
	Reason          string            `json:"reason"`     // "typo" or "rename"
	Similarity      float64           `json:"similarity"`
	SuggestedMaster CustomerVariant   `json:"suggested_master"`
	Candidates      []CustomerVariant `json:"candidates"`
}

// AutoMergeReport summarizes one run of [Store.AutoMergeObviousCustomers].
type AutoMergeReport struct {
	ClustersMerged int                `json:"clusters_merged"`
	AliasesMerged  int                `json:"aliases_merged"`
	MergedClusters []DuplicateCluster `json:"merged_clusters"`
	CompletedAt    string             `json:"completed_at"`
}

type rawCustomerRow struct {
	id           int64
	canonicalKey string
	name         string
	street       string
	zip          string
	city         string
	country      string
	orderCount   int64
	latestDate   string
}

func normalizeMergeReason(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case mergeReasonRename:
		return mergeReasonRename
	case mergeReasonFormerAddress:
		return mergeReasonFormerAddress
	default:
		return mergeReasonTypo
	}
}

// MergeCustomers links aliasID as a legacy alias of canonicalID inside customer_merges,
// preserving both customers rows and all historical consignment links untouched.
func (s *Store) MergeCustomers(ctx context.Context, aliasID, canonicalID int64, reason, actor string) error {
	if aliasID <= 0 || canonicalID <= 0 {
		return fmt.Errorf("%w: alias_id and canonical_id must be positive", domain.ErrValidation)
	}
	if aliasID == canonicalID {
		return fmt.Errorf("%w: cannot merge a customer into itself", domain.ErrValidation)
	}
	normReason := normalizeMergeReason(reason)
	if strings.TrimSpace(actor) == "" {
		actor = "system"
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)

	if err := db.WithTx(ctx, s.h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		aliasKey, err := lookupCustomerKeyTx(txCtx, tx, aliasID)
		if err != nil {
			return err
		}
		canonKey, err := lookupCustomerKeyTx(txCtx, tx, canonicalID)
		if err != nil {
			return err
		}
		// If the chosen canonical target is itself an alias, resolve to its root canonical key.
		var rootKey string
		if qErr := tx.QueryRowContext(txCtx, `SELECT canonical_key FROM customer_merges WHERE alias_key = ?1`, canonKey).Scan(&rootKey); qErr == nil && rootKey != "" {
			canonKey = rootKey
		}
		if aliasKey == canonKey {
			return fmt.Errorf("%w: customers are already merged in the same cluster", domain.ErrValidation)
		}
		// Flatten any aliases previously pointing to aliasKey so chains stay 1-hop.
		if _, uErr := tx.ExecContext(txCtx,
			`UPDATE customer_merges SET canonical_key = ?1 WHERE canonical_key = ?2 AND alias_key != ?1`,
			canonKey, aliasKey,
		); uErr != nil {
			return fmt.Errorf("reparent existing aliases: %w", uErr)
		}
		if _, iErr := tx.ExecContext(txCtx, `
			INSERT INTO customer_merges (alias_key, canonical_key, reason, merged_by, merged_at)
			VALUES (?1, ?2, ?3, ?4, ?5)
			ON CONFLICT(alias_key) DO UPDATE SET
				canonical_key = excluded.canonical_key,
				reason        = excluded.reason,
				merged_by     = excluded.merged_by,
				merged_at     = excluded.merged_at`,
			aliasKey, canonKey, normReason, strings.TrimSpace(actor), nowISO,
		); iErr != nil {
			return fmt.Errorf("insert customer_merge: %w", iErr)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("merge customer %d into %d: %w", aliasID, canonicalID, err)
	}
	return nil
}

// UnmergeCustomer removes the alias link for aliasID so it returns to a standalone customer.
func (s *Store) UnmergeCustomer(ctx context.Context, aliasID int64) error {
	if aliasID <= 0 {
		return fmt.Errorf("%w: invalid alias customer id", domain.ErrValidation)
	}
	var aliasKey string
	if err := s.h.Reader().QueryRowContext(ctx, `SELECT canonical_key FROM customers WHERE id = ?1`, aliasID).Scan(&aliasKey); err != nil {
		return fmt.Errorf("%w: customer %d", domain.ErrNotFound, aliasID)
	}
	if _, err := s.h.Writer().ExecContext(ctx, `DELETE FROM customer_merges WHERE alias_key = ?1`, aliasKey); err != nil {
		return fmt.Errorf("delete customer_merge: %w", err)
	}
	return nil
}

func lookupCustomerKeyTx(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
	var key string
	if err := tx.QueryRowContext(ctx, `SELECT canonical_key FROM customers WHERE id = ?1`, id).Scan(&key); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: customer %d", domain.ErrNotFound, id)
		}
		return "", fmt.Errorf("lookup customer %d: %w", id, err)
	}
	return key, nil
}

// GetCustomerCluster returns the canonical master customer and all merged legacy aliases
// for customerID (transparently resolving to the canonical master when customerID is an alias).
func (s *Store) GetCustomerCluster(ctx context.Context, customerID int64) (CustomerCluster, error) {
	if customerID <= 0 {
		return CustomerCluster{}, fmt.Errorf("%w: invalid customer id", domain.ErrValidation)
	}
	r := s.h.Reader()
	var reqKey string
	if err := r.QueryRowContext(ctx, `SELECT canonical_key FROM customers WHERE id = ?1`, customerID).Scan(&reqKey); err != nil {
		return CustomerCluster{}, fmt.Errorf("%w: customer %d", domain.ErrNotFound, customerID)
	}

	canonKey := reqKey
	wasAlias := false
	var mappedKey string
	if err := r.QueryRowContext(ctx, `SELECT canonical_key FROM customer_merges WHERE alias_key = ?1`, reqKey).Scan(&mappedKey); err == nil && mappedKey != "" {
		canonKey = mappedKey
		wasAlias = true
	}

	var master CustomerVariant
	if err := r.QueryRowContext(ctx, `
		SELECT id, name, street, postal_code, city, country_code, order_count
		FROM customers WHERE canonical_key = ?1`, canonKey,
	).Scan(&master.ID, &master.Name, &master.Street, &master.Zip, &master.City, &master.Country, &master.OrderCount); err != nil {
		return CustomerCluster{}, fmt.Errorf("%w: canonical customer for %d", domain.ErrNotFound, customerID)
	}
	master.IsCanonical = true

	rows, err := r.QueryContext(ctx, `
		SELECT cu.id, cu.name, cu.street, cu.postal_code, cu.city, cu.country_code, cu.order_count,
		       m.reason, m.merged_by, m.merged_at
		FROM customer_merges m
		JOIN customers cu ON cu.canonical_key = m.alias_key
		WHERE m.canonical_key = ?1
		ORDER BY cu.order_count DESC, cu.name COLLATE NOCASE ASC`, canonKey)
	if err != nil {
		return CustomerCluster{}, fmt.Errorf("query customer aliases: %w", err)
	}
	defer func() { _ = rows.Close() }()

	aliases := make([]CustomerVariant, 0)
	for rows.Next() {
		var a CustomerVariant
		if sErr := rows.Scan(&a.ID, &a.Name, &a.Street, &a.Zip, &a.City, &a.Country, &a.OrderCount, &a.Reason, &a.MergedBy, &a.MergedAt); sErr != nil {
			return CustomerCluster{}, fmt.Errorf("scan customer alias: %w", sErr)
		}
		aliases = append(aliases, a)
	}
	if rErr := rows.Err(); rErr != nil {
		return CustomerCluster{}, fmt.Errorf("iterate customer aliases: %w", rErr)
	}

	var totalOrders int64
	_ = r.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT l.consignment_id)
		FROM customer_consignments l
		JOIN customers cu ON cu.id = l.customer_id
		WHERE cu.canonical_key = ?1
		   OR cu.canonical_key IN (SELECT alias_key FROM customer_merges WHERE canonical_key = ?1)`,
		canonKey,
	).Scan(&totalOrders)

	return CustomerCluster{
		RequestedID: customerID,
		WasAlias:    wasAlias,
		TotalOrders: totalOrders,
		Canonical:   master,
		Aliases:     aliases,
	}, nil
}

// ListCustomerConsignments returns consignments for a customer cluster:
//   - when variantID > 0: only consignments linked to that exact legacy/canonical address ID
//   - when exactOnly is true: only consignments linked to customerID itself
//   - otherwise: all distinct consignments across the canonical customer and all merged aliases
func (s *Store) ListCustomerConsignments(
	ctx context.Context,
	customerID int64,
	exactOnly bool,
	variantID int64,
	limit int,
) ([]domain.Consignment, error) {
	if customerID <= 0 {
		return nil, fmt.Errorf("%w: invalid customer id", domain.ErrValidation)
	}
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	targetID := variantID
	if targetID <= 0 && exactOnly {
		targetID = customerID
	}
	if targetID > 0 {
		rows, err := s.h.Reader().QueryContext(ctx, `
			SELECT DISTINCT c.id, c.legacy_guid, c.company_code, c.consignment_number, c.consignment_date,
				c.state, c.main_document_id, c.destination_country, c.customer_vat, c.document_count
			FROM customer_consignments l
			JOIN consignments c ON c.id = l.consignment_id
			WHERE l.customer_id = ?1
			ORDER BY c.consignment_date DESC, c.id DESC
			LIMIT ?2`, targetID, limit)
		if err != nil {
			return nil, fmt.Errorf("list exact customer consignments: %w", err)
		}
		defer func() { _ = rows.Close() }()
		out, sErr := scanConsignmentRows(rows)
		if sErr != nil {
			return nil, sErr
		}
		s.EnrichConsignments(ctx, out)
		return out, nil
	}

	cluster, err := s.GetCustomerCluster(ctx, customerID)
	if err != nil {
		return nil, err
	}
	var canonKey string
	if kErr := s.h.Reader().QueryRowContext(ctx, `SELECT canonical_key FROM customers WHERE id = ?1`, cluster.Canonical.ID).Scan(&canonKey); kErr != nil {
		return nil, fmt.Errorf("lookup canonical key: %w", kErr)
	}
	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT DISTINCT c.id, c.legacy_guid, c.company_code, c.consignment_number, c.consignment_date,
			c.state, c.main_document_id, c.destination_country, c.customer_vat, c.document_count
		FROM customer_consignments l
		JOIN customers cu ON cu.id = l.customer_id
		JOIN consignments c ON c.id = l.consignment_id
		WHERE cu.canonical_key = ?1
		   OR cu.canonical_key IN (SELECT alias_key FROM customer_merges WHERE canonical_key = ?1)
		ORDER BY c.consignment_date DESC, c.id DESC
		LIMIT ?2`, canonKey, limit)
	if err != nil {
		return nil, fmt.Errorf("list consolidated customer consignments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out, err := scanConsignmentRows(rows)
	if err != nil {
		return nil, err
	}
	s.EnrichConsignments(ctx, out)
	return out, nil
}

// FindCustomerDuplicateClusters scans unmerged canonical customers and returns
// high-confidence obvious duplicate clusters plus human-reviewable rename/typo suggestions.
func (s *Store) FindCustomerDuplicateClusters(ctx context.Context, excludeCompanies ...string) ([]DuplicateCluster, error) {
	rows, err := s.loadCanonicalCustomersForDedup(ctx, excludeCompanies)
	if err != nil {
		return nil, err
	}
	return DetectDuplicateClusters(rows), nil
}

// AutoMergeObviousCustomers automatically consolidates every "obvious" duplicate cluster
// (exact country + postal/city + >=0.84 normalized name similarity + non-conflicting street)
// while leaving lower-confidence suggestions for operator review.
func (s *Store) AutoMergeObviousCustomers(ctx context.Context, actor string, excludeCompanies ...string) (AutoMergeReport, error) {
	rep := AutoMergeReport{
		MergedClusters: make([]DuplicateCluster, 0),
		CompletedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	clusters, err := s.FindCustomerDuplicateClusters(ctx, excludeCompanies...)
	if err != nil {
		return rep, err
	}
	for _, cl := range clusters {
		if cl.Confidence != dupConfidenceObvious {
			continue
		}
		mergedAny := false
		for _, cand := range cl.Candidates {
			if cand.ID == cl.SuggestedMaster.ID {
				continue
			}
			if mErr := s.MergeCustomers(ctx, cand.ID, cl.SuggestedMaster.ID, cl.Reason, actor); mErr != nil {
				return rep, fmt.Errorf("auto-merge %d -> %d: %w", cand.ID, cl.SuggestedMaster.ID, mErr)
			}
			rep.AliasesMerged++
			mergedAny = true
		}
		if mergedAny {
			rep.ClustersMerged++
			rep.MergedClusters = append(rep.MergedClusters, cl)
		}
	}
	return rep, nil
}

func (s *Store) loadCanonicalCustomersForDedup(ctx context.Context, excludeCompanies []string) ([]rawCustomerRow, error) {
	where, args := buildCustomerFilter("", excludeCompanies, false)
	query := `
		SELECT cu.id, cu.canonical_key, cu.name, cu.street, cu.postal_code, cu.city, cu.country_code, cu.order_count,
		       COALESCE((SELECT MAX(c.consignment_date) FROM customer_consignments l JOIN consignments c ON c.id = l.consignment_id WHERE l.customer_id = cu.id), '')
		FROM customers cu` + where + `
		ORDER BY cu.order_count DESC, cu.id ASC`

	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load canonical customers for dedup: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]rawCustomerRow, 0)
	for rows.Next() {
		var r rawCustomerRow
		if sErr := rows.Scan(&r.id, &r.canonicalKey, &r.name, &r.street, &r.zip, &r.city, &r.country, &r.orderCount, &r.latestDate); sErr != nil {
			return nil, fmt.Errorf("scan dedup customer: %w", sErr)
		}
		if r.name == anonymizedLabel || r.country == "" {
			continue
		}
		out = append(out, r)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate dedup customers: %w", rErr)
	}
	return out, nil
}

// DetectDuplicateClusters groups unmerged customer rows into deterministic obvious and suggested clusters.
func DetectDuplicateClusters(rows []rawCustomerRow) []DuplicateCluster {
	// Bucket by (country, normalized_postal) — or (country, "__nopostal__") when postal_code is empty.
	buckets := make(map[string][]rawCustomerRow)
	for _, r := range rows {
		nz := normalizePostal(r.zip)
		if nz == "" {
			nz = "__nopostal__"
		}
		key := strings.ToUpper(strings.TrimSpace(r.country)) + "|" + nz
		buckets[key] = append(buckets[key], r)
	}

	var clusters []DuplicateCluster
	bucketKeys := make([]string, 0, len(buckets))
	for k := range buckets {
		bucketKeys = append(bucketKeys, k)
	}
	slices.Sort(bucketKeys)

	for _, bk := range bucketKeys {
		group := buckets[bk]
		if len(group) < minClusterSize {
			continue
		}
		clusters = append(clusters, detectWithinBucket(group, strings.HasSuffix(bk, "|__nopostal__"))...)
	}

	slices.SortFunc(clusters, func(a, b DuplicateCluster) int {
		if a.Confidence != b.Confidence {
			if a.Confidence == dupConfidenceObvious {
				return -1
			}
			return 1
		}
		return int(clusterOrders(b) - clusterOrders(a))
	})
	return clusters
}

func clusterOrders(c DuplicateCluster) int64 {
	var sum int64
	for _, v := range c.Candidates {
		sum += v.OrderCount
	}
	return sum
}

type pairEdge struct {
	conf   string
	reason string
	sim    float64
}

type unionFind struct {
	parent []int
}

func newUnionFind(n int) *unionFind {
	p := make([]int, n)
	for i := range n {
		p[i] = i
	}
	return &unionFind{parent: p}
}

func (u *unionFind) find(x int) int {
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]]
		x = u.parent[x]
	}
	return x
}

func (u *unionFind) union(a, b int) {
	ra, rb := u.find(a), u.find(b)
	if ra != rb {
		u.parent[rb] = ra
	}
}

func detectWithinBucket(group []rawCustomerRow, noPostal bool) []DuplicateCluster {
	n := len(group)
	uf := newUnionFind(n)
	edges := make(map[[2]int]pairEdge)

	for i := range n {
		for j := i + 1; j < n; j++ {
			conf, reason, sim, ok := classifyCustomerPair(group[i], group[j], noPostal)
			if !ok {
				continue
			}
			uf.union(i, j)
			edges[[2]int{i, j}] = pairEdge{conf: conf, reason: reason, sim: sim}
		}
	}

	comp := make(map[int][]int)
	for i := range n {
		root := uf.find(i)
		comp[root] = append(comp[root], i)
	}

	var out []DuplicateCluster
	for _, members := range comp {
		if len(members) < minClusterSize {
			continue
		}
		out = append(out, buildDuplicateCluster(group, members, edges))
	}
	return out
}

func buildDuplicateCluster(group []rawCustomerRow, members []int, edges map[[2]int]pairEdge) DuplicateCluster {
	conf, reason, minSim := summarizeClusterEdges(members, edges)
	bestIdx := pickBestMaster(group, members)
	master := rowToVariant(group[bestIdx], true)
	cands := make([]CustomerVariant, 0, len(members))
	for _, idx := range members {
		cands = append(cands, rowToVariant(group[idx], idx == bestIdx))
	}
	slices.SortFunc(cands, func(x, y CustomerVariant) int {
		if x.IsCanonical != y.IsCanonical {
			if x.IsCanonical {
				return -1
			}
			return 1
		}
		return int(y.OrderCount - x.OrderCount)
	})
	return DuplicateCluster{
		Confidence:      conf,
		Reason:          reason,
		Similarity:      minSim,
		SuggestedMaster: master,
		Candidates:      cands,
	}
}

func summarizeClusterEdges(members []int, edges map[[2]int]pairEdge) (string, string, float64) {
	conf := dupConfidenceObvious
	reason := mergeReasonTypo
	minSim := 1.0
	for _, a := range members {
		for _, b := range members {
			if a >= b {
				continue
			}
			ei, ok := edges[[2]int{a, b}]
			if !ok {
				continue
			}
			if ei.conf != dupConfidenceObvious {
				conf = dupConfidenceSuggested
			}
			if ei.reason == mergeReasonRename {
				reason = mergeReasonRename
			}
			if ei.sim < minSim {
				minSim = ei.sim
			}
		}
	}
	return conf, reason, minSim
}

func classifyCustomerPair(a, b rawCustomerRow, noPostal bool) (string, string, float64, bool) {
	if noPostal && !citiesCompatible(a.city, b.city) {
		return "", "", 0, false
	}
	na := normalizeOrgName(a.name)
	nb := normalizeOrgName(b.name)
	if na == "" || nb == "" {
		return "", "", 0, false
	}
	nameSim := max(levenshteinRatio(na, nb), tokenJaccard(na, nb))
	streetCompat := streetsCompatible(a.street, b.street)

	// 1. Obvious duplicate: very high normalized name similarity + non-conflicting street
	if nameSim >= obviousNameSimThreshold && streetCompat {
		return dupConfidenceObvious, mergeReasonTypo, nameSim, true
	}

	// 2. Suggested rename: same postal + same specific non-empty street, different company name
	if !noPostal && sameSpecificStreet(a.street, b.street) {
		return dupConfidenceSuggested, mergeReasonRename, nameSim, true
	}

	// 3. Suggested review: same postal + moderate name similarity + compatible street
	if !noPostal && nameSim >= suggestedNameSimThreshold && streetCompat {
		return dupConfidenceSuggested, mergeReasonTypo, nameSim, true
	}

	return "", "", 0, false
}

func pickBestMaster(group []rawCustomerRow, members []int) int {
	best := members[0]
	bestScore := customerQualityScore(group[best])
	for _, idx := range members[1:] {
		sc := customerQualityScore(group[idx])
		if sc > bestScore || (sc == bestScore && group[idx].orderCount > group[best].orderCount) {
			best = idx
			bestScore = sc
		}
	}
	return best
}

func customerQualityScore(r rawCustomerRow) int {
	score := 0
	if strings.TrimSpace(r.street) != "" {
		score += 40
		if hasDigit(r.street) {
			score += 25 // street with house number beats bare street
		}
	}
	if strings.TrimSpace(r.zip) != "" {
		score += 20
	}
	if strings.TrimSpace(r.city) != "" {
		score += 15
	}
	if !isAllUpperASCII(r.name) {
		score += 10 // proper mixed case preferred over ALL CAPS
	}
	// Reward recent activity (e.g. post-rename legal entity) and volume.
	if r.latestDate >= "2024-01-01" {
		score += 30
	} else if r.latestDate >= "2022-01-01" {
		score += 15
	}
	if r.orderCount >= highVolumeOrders {
		score += 15
	} else if r.orderCount >= medVolumeOrders {
		score += 8
	}
	return score
}

func rowToVariant(r rawCustomerRow, isCanon bool) CustomerVariant {
	return CustomerVariant{
		ID:          r.id,
		Name:        r.name,
		Street:      r.street,
		Zip:         r.zip,
		City:        r.city,
		Country:     r.country,
		OrderCount:  r.orderCount,
		IsCanonical: isCanon,
	}
}

func normalizePostal(z string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(z)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func foldAccentsASCII(s string) string {
	decomposed := norm.NFD.String(strings.ToLower(strings.TrimSpace(s)))
	var b strings.Builder
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if r == 'ß' {
			b.WriteString("ss")
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func normalizeOrgName(name string) string {
	folded := foldAccentsASCII(name)
	// Normalize common German umlaut digraphs (ae->a, oe->o, ue->u) for matching Messgerätebau == Messegeraetebau.
	folded = strings.NewReplacer("ae", "a", "oe", "o", "ue", "u").Replace(folded)
	legalStop := map[string]struct{}{
		"gmbh": {}, "ag": {}, "se": {}, "kg": {}, "co": {}, "ohg": {},
		"inc": {}, "ltd": {}, "limited": {}, "llc": {}, "bv": {}, "nv": {},
		"sa": {}, "spa": {}, "srl": {}, "sro": {}, "pvt": {}, "eood": {},
		"corp": {}, "corporation": {}, "oy": {}, "ab": {}, "as": {}, "s": {}, "a": {}, "p": {},
	}
	var kept []string
	for tok := range strings.FieldsSeq(folded) {
		if _, drop := legalStop[tok]; drop {
			continue
		}
		kept = append(kept, tok)
	}
	if len(kept) == 0 {
		return folded
	}
	return strings.Join(kept, " ")
}

func normalizeStreetForDedup(street string) string {
	folded := foldAccentsASCII(street)
	if folded == "" {
		return ""
	}
	folded = strings.NewReplacer(
		"strasse", "str",
		"strase", "str",
		"street", "st",
		"road", "rd",
		"avenue", "ave",
	).Replace(folded)
	return strings.Join(strings.Fields(folded), " ")
}

func streetsCompatible(sa, sb string) bool {
	na := normalizeStreetForDedup(sa)
	nb := normalizeStreetForDedup(sb)
	if na == "" || nb == "" {
		return true
	}
	if na == nb || strings.Contains(na, nb) || strings.Contains(nb, na) {
		return true
	}
	// Strip house numbers for core street-name comparison (e.g. "monzastr 4" vs "monzastr 4a").
	ca := stripDigitTokens(na)
	cb := stripDigitTokens(nb)
	if ca != "" && cb != "" && (ca == cb || strings.Contains(ca, cb) || strings.Contains(cb, ca)) {
		return true
	}
	return levenshteinRatio(na, nb) >= streetSimThreshold || tokenJaccard(na, nb) >= 0.5
}

func sameSpecificStreet(sa, sb string) bool {
	na := stripDigitTokens(normalizeStreetForDedup(sa))
	nb := stripDigitTokens(normalizeStreetForDedup(sb))
	if len(na) < minRenameStreetLen || len(nb) < minRenameStreetLen {
		return false
	}
	return na == nb || strings.Contains(na, nb) || strings.Contains(nb, na)
}

func citiesCompatible(ca, cb string) bool {
	na := foldAccentsASCII(ca)
	nb := foldAccentsASCII(cb)
	if na == "" || nb == "" {
		return false
	}
	compactA := strings.ReplaceAll(na, " ", "")
	compactB := strings.ReplaceAll(nb, " ", "")
	if compactA == compactB || strings.Contains(compactA, compactB) || strings.Contains(compactB, compactA) {
		return true
	}
	return levenshteinRatio(compactA, compactB) >= streetSimThreshold || tokenJaccard(na, nb) >= 0.5
}

func stripDigitTokens(s string) string {
	var out []string
	for tok := range strings.FieldsSeq(s) {
		if hasDigit(tok) {
			continue
		}
		out = append(out, tok)
	}
	return strings.Join(out, " ")
}

func hasDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

func isAllUpperASCII(s string) bool {
	hasLetter := false
	for _, r := range s {
		if unicode.IsLetter(r) {
			hasLetter = true
			if unicode.IsLower(r) {
				return false
			}
		}
	}
	return hasLetter
}

func tokenJaccard(a, b string) float64 {
	ta := make(map[string]struct{})
	for t := range strings.FieldsSeq(a) {
		ta[t] = struct{}{}
	}
	tb := make(map[string]struct{})
	for t := range strings.FieldsSeq(b) {
		tb[t] = struct{}{}
	}
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	inter := 0
	for t := range ta {
		if _, ok := tb[t]; ok {
			inter++
		}
	}
	union := len(ta) + len(tb) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func levenshteinRatio(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 && lb == 0 {
		return 1
	}
	maxLen := max(la, lb)
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := range lb + 1 {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 0
			if ra[i-1] != rb[j-1] {
				cost = 1
			}
			curr[j] = min(prev[j]+1, min(curr[j-1]+1, prev[j-1]+cost))
		}
		prev, curr = curr, prev
	}
	return 1.0 - float64(prev[lb])/float64(maxLen)
}

// ListCustomersMerged returns customers with rolled-up order counts and alias metadata.
func (s *Store) ListCustomersMerged(
	ctx context.Context,
	search string,
	includeAliases bool,
	limit, offset int,
	excludeCompanies ...string,
) ([]store.CustomerSummary, error) {
	if limit <= 0 || limit > maxV2Limit {
		limit = defaultV2Limit
	}
	offset = max(offset, 0)

	where, args := buildCustomerFilter(search, excludeCompanies, includeAliases)
	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT
			cu.id,
			cu.name,
			cu.street,
			cu.postal_code,
			cu.city,
			cu.country_code,
			cu.order_count,
			MAX(
				cu.order_count + COALESCE((
					SELECT SUM(a2.order_count)
					FROM customer_merges m2
					JOIN customers a2 ON a2.canonical_key = m2.alias_key
					WHERE m2.canonical_key = cu.canonical_key
				), 0),
				(
					SELECT COUNT(DISTINCT l.consignment_id)
					FROM customer_consignments l
					JOIN customers c2 ON c2.id = l.customer_id
					WHERE c2.canonical_key = cu.canonical_key
					   OR c2.canonical_key IN (SELECT alias_key FROM customer_merges WHERE canonical_key = cu.canonical_key)
				)
			) AS rolled_orders,
			(
				SELECT COUNT(*)
				FROM customer_merges m2
				JOIN customers a2 ON a2.canonical_key = m2.alias_key
				WHERE m2.canonical_key = cu.canonical_key
			) AS alias_cnt,
			COALESCE(cm_parent.id, 0) AS canon_id,
			COALESCE(cm_parent.name, '') AS canon_name,
			COALESCE(cm_self.reason, '') AS alias_reason
		FROM customers cu
		LEFT JOIN customer_merges cm_self ON cm_self.alias_key = cu.canonical_key
		LEFT JOIN customers cm_parent ON cm_parent.canonical_key = cm_self.canonical_key
		%s
		ORDER BY rolled_orders DESC, cu.name COLLATE NOCASE ASC
		LIMIT ?%d OFFSET ?%d`,
		where, len(args)-1, len(args),
	)

	rows, err := s.h.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list merged customers: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]store.CustomerSummary, 0, limit)
	for rows.Next() {
		var cs store.CustomerSummary
		var rolled int64
		if sErr := rows.Scan(
			&cs.ID, &cs.Name, &cs.Street, &cs.Zip, &cs.City, &cs.Country,
			&cs.ExactOrderCount, &rolled, &cs.AliasCount, &cs.CanonicalID, &cs.CanonicalName, &cs.AliasReason,
		); sErr != nil {
			return nil, fmt.Errorf("scan merged customer: %w", sErr)
		}
		if cs.CanonicalID > 0 {
			cs.RecordCount = cs.ExactOrderCount
		} else {
			cs.RecordCount = rolled
		}
		out = append(out, cs)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate merged customers: %w", rErr)
	}
	return out, nil
}

// CountCustomersMerged returns (total, filtered) counts respecting excludeCompanies and includeAliases.
func (s *Store) CountCustomersMerged(ctx context.Context, search string, includeAliases bool, excludeCompanies ...string) (int64, int64, error) {
	baseWhere, baseArgs := buildCustomerFilter("", excludeCompanies, includeAliases)
	where, args := buildCustomerFilter(search, excludeCompanies, includeAliases)
	return s.countTotalAndFiltered(ctx, "customers", "SELECT COUNT(*) FROM customers cu", baseWhere, baseArgs, search, where, args)
}
