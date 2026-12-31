package v2

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
)

const (
	minPOGroupLen = 2
	minOrderIDLen = 3
)

var (
	// Matches common purchase order / customer order patterns in free-text notes & references:
	// "PO NO.: 4500036899", "PO#: 12345", "P.O. No. HRDA-361", "Purchase Order No.: ABC-1",
	// "Bestellnummer: 0531F", "Bestell-Nr.: 12345", "Auftrags-Nr.: 9988".
	poExtractRe = regexp.MustCompile(
		`(?i)(?:\bP\.?\s*O\.?\s*(?:NO\.?|NR\.?|NUMBER|#)?|\bPURCHASE\s+ORDER\s*(?:NO\.?|NR\.?|NUMBER|#)?|\bCUSTOMER\s+ORDER\s*(?:NO\.?|NR\.?|#)?|\bBESTELL(?:NUMMER|-?NR\.?)|\bAUFTRAGS(?:-?NR\.?|NUMMER))\s*[:#.]?\s*([A-Z0-9][A-Z0-9'/` + "`" + `._-]{2,39})`,
	)
	poPrefixStripRe = regexp.MustCompile(
		`(?i)^(?:P\.?\s*O\.?\s*(?:NO\.?|NR\.?|NUMBER|#)?|PURCHASE\s+ORDER\s*(?:NO\.?|NR\.?|NUMBER|#)?|ORDER\s*(?:NO\.?|NR\.?|#)?|BESTELL(?:NUMMER|-?NR\.?)?)\s*[:#.]?\s*`,
	)
)

func isJunkOrderPlaceholder(upper string) bool {
	switch upper {
	case "XXX", "XXXX", "TEST", "NONE", "N/A", "NA", "TBD", "NIL", "NULL", "DUMMY", "SAMPLE", "0", "1":
		return true
	default:
		return false
	}
}

type customerOrderRow struct {
	orderNumber   string
	source        string
	consignmentID int
	customerID    int64
	companyCode   string
	orderDate     string
}

// ExtractPOFromText extracts one or more clean purchase/customer order IDs from free text.
func ExtractPOFromText(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	matches := poExtractRe.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < minPOGroupLen {
			continue
		}
		cleaned := CleanCustomerOrderID(m[1])
		if cleaned == "" {
			continue
		}
		key := strings.ToLower(cleaned)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

// CleanCustomerOrderID normalizes a structured or extracted PO/customer order string
// and filters out obvious placeholders (e.g. "xxx", "test", "1", "n/a").
func CleanCustomerOrderID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = poPrefixStripRe.ReplaceAllString(s, "")
	s = strings.Trim(s, " \t\r\n.,;:#")
	if len(s) < minOrderIDLen {
		return ""
	}
	upper := strings.ToUpper(s)
	if isJunkOrderPlaceholder(upper) {
		return ""
	}
	// Reject all-same-character placeholders like "----" or "xxxxx".
	if allSameRune(upper) {
		return ""
	}
	// Must contain at least one digit (avoids matching English words like "DATED" or "FOR").
	hasDigit := false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			hasDigit = true
			break
		}
	}
	if !hasDigit {
		return ""
	}
	return s
}

func allSameRune(s string) bool {
	var first rune
	for i, r := range s {
		if i == 0 {
			first = r
			continue
		}
		if r != first {
			return false
		}
	}
	return true
}

type consignmentLookup struct {
	byID          map[int]rawConsignment
	byMainDoc     map[int]rawConsignment
	byOwnerGUID   map[string]rawConsignment
	primaryCustID map[int]int64
}

func buildConsignmentLookup(
	consignments []rawConsignment,
	docGUIDByID map[int]string,
	ownerToKeys map[string][]string,
	keyToID map[string]int64,
) consignmentLookup {
	lk := consignmentLookup{
		byID:          make(map[int]rawConsignment, len(consignments)),
		byMainDoc:     make(map[int]rawConsignment, len(consignments)),
		byOwnerGUID:   make(map[string]rawConsignment, len(consignments)*2),
		primaryCustID: make(map[int]int64, len(consignments)),
	}
	for _, c := range consignments {
		lk.byID[c.id] = c
		if c.mainDocID > 0 {
			lk.byMainDoc[c.mainDocID] = c
			if dg := docGUIDByID[c.mainDocID]; dg != "" {
				lk.byOwnerGUID[dg] = c
			}
		}
		if c.guid != "" {
			lk.byOwnerGUID[c.guid] = c
		}
		if cids := resolveConsignmentCustomerIDs(c, docGUIDByID, ownerToKeys, keyToID); len(cids) > 0 {
			lk.primaryCustID[c.id] = cids[0]
		}
	}
	return lk
}

func (p *Projector) projectCustomerOrders(
	ctx context.Context,
	tx *sql.Tx,
	consignments []rawConsignment,
	notes []rawNote,
	docGUIDByID map[int]string,
	ownerToKeys map[string][]string,
	keyToID map[string]int64,
) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM customer_orders`); err != nil {
		return fmt.Errorf("clear customer_orders: %w", err)
	}

	lk := buildConsignmentLookup(consignments, docGUIDByID, ownerToKeys, keyToID)
	seen := make(map[string]struct{})
	var collected []customerOrderRow
	addOrder := func(orderNum, source string, c rawConsignment) {
		cleaned := CleanCustomerOrderID(orderNum)
		if cleaned == "" {
			return
		}
		dedupKey := fmt.Sprintf("%s|%d", strings.ToLower(cleaned), c.id)
		if _, dup := seen[dedupKey]; dup {
			return
		}
		seen[dedupKey] = struct{}{}
		collected = append(collected, customerOrderRow{
			orderNumber:   cleaned,
			source:        source,
			consignmentID: c.id,
			customerID:    lk.primaryCustID[c.id],
			companyCode:   c.company,
			orderDate:     c.date,
		})
	}

	p.collectDocumentOrders(ctx, lk.byID, lk.byMainDoc, addOrder)
	for _, n := range notes {
		c, ok := lk.byOwnerGUID[n.ownerGUID]
		if !ok {
			continue
		}
		for _, po := range ExtractPOFromText(n.body) {
			addOrder(po, "note", c)
		}
	}

	return insertCustomerOrderRows(ctx, tx, collected)
}

func insertCustomerOrderRows(ctx context.Context, tx *sql.Tx, rows []customerOrderRow) error {
	stmt, err := tx.PrepareContext(
		ctx,
		`INSERT INTO customer_orders (order_number, source, consignment_id, customer_id, company_code, order_date)
		 VALUES (?1, ?2, ?3, ?4, ?5, ?6)`,
	)
	if err != nil {
		return fmt.Errorf("prepare customer_orders: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, row := range rows {
		var custID any
		if row.customerID > 0 {
			custID = row.customerID
		}
		if _, eErr := stmt.ExecContext(ctx, row.orderNumber, row.source, row.consignmentID, custID, row.companyCode, row.orderDate); eErr != nil {
			return fmt.Errorf("insert customer_order %q: %w", row.orderNumber, eErr)
		}
	}
	return nil
}

func (p *Projector) collectDocumentOrders(
	ctx context.Context,
	consByID map[int]rawConsignment,
	consByMainDoc map[int]rawConsignment,
	addOrder func(orderNum, source string, c rawConsignment),
) {
	rows, err := p.source.Reader().QueryContext(
		ctx,
		`SELECT idDocument, COALESCE(idConsignment, 0), COALESCE(sCustomerOrderNr, ''), COALESCE(sOrderNumber, ''), COALESCE(sReferenceNumber, '') FROM dDocument`,
	)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var docID, consID int
		var custOrder, orderNr, refNr string
		if rows.Scan(&docID, &consID, &custOrder, &orderNr, &refNr) != nil {
			continue
		}
		c, ok := consByID[consID]
		if !ok {
			c, ok = consByMainDoc[docID]
		}
		if !ok {
			continue
		}
		if strings.TrimSpace(custOrder) != "" {
			addOrder(custOrder, "customer_order", c)
		}
		if strings.TrimSpace(orderNr) != "" {
			addOrder(orderNr, "order_number", c)
		}
		for _, po := range ExtractPOFromText(refNr) {
			addOrder(po, "reference", c)
		}
	}
	_ = rows.Err()
}
