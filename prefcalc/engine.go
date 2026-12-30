// Package prefcalc implements deterministic fixed-point Bill of Materials (BOM)
// value rollups and preference-origin threshold evaluation.
package prefcalc

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/otuschhoff/okuri/domain"
)

const (
	// UnspecifiedCommodityCode labels BOM lines that carry no commodity code.
	UnspecifiedCommodityCode = "UNSPECIFIED"

	percentScaleInt int64 = 100
)

// BOMReader is the minimal consumer-side interface for loading preference parts and BOM lines.
type BOMReader interface {
	GetPrefPart(ctx context.Context, id int) (domain.PrefPart, error)
	ListBOMLines(ctx context.Context, ownerID int, company string) ([]domain.BOMLine, error)
}

// Engine computes deterministic preference rollups backed by a [BOMReader].
type Engine struct {
	reader BOMReader
}

// NewEngine constructs a [Engine] backed by reader.
func NewEngine(reader BOMReader) *Engine {
	return &Engine{reader: reader}
}

// ComputeRollup loads partID and its BOM lines and computes the deterministic [domain.OriginRollup].
func (e *Engine) ComputeRollup(ctx context.Context, partID int, company string) (domain.OriginRollup, error) {
	part, err := e.reader.GetPrefPart(ctx, partID)
	if err != nil {
		return domain.OriginRollup{}, fmt.Errorf("load pref part %d: %w", partID, err)
	}
	lines, err := e.reader.ListBOMLines(ctx, partID, company)
	if err != nil {
		return domain.OriginRollup{}, fmt.Errorf("load bom lines for part %d: %w", partID, err)
	}
	return RollupBOM(part, lines)
}

type bomAccum struct {
	count int
	total domain.Decimal
}

// RollupBOM aggregates BOM lines by normalized commodity code using overflow-checked
// fixed-point [domain.Decimal] arithmetic (zero IEEE-754 float64).
func RollupBOM(part domain.PrefPart, lines []domain.BOMLine) (domain.OriginRollup, error) {
	byCode := make(map[string]bomAccum, len(lines))
	var grandTotal domain.Decimal

	for _, line := range lines {
		lineTotal, err := line.LineTotal()
		if err != nil {
			return domain.OriginRollup{}, fmt.Errorf("bom line %d total: %w", line.ID, err)
		}
		grandTotal, err = grandTotal.Add(lineTotal)
		if err != nil {
			return domain.OriginRollup{}, fmt.Errorf("bom grand total: %w", err)
		}

		code := strings.ToUpper(strings.TrimSpace(line.CommodityCode))
		if code == "" {
			code = UnspecifiedCommodityCode
		}
		cur := byCode[code]
		nextTotal, err := cur.total.Add(lineTotal)
		if err != nil {
			return domain.OriginRollup{}, fmt.Errorf("bom group %q total: %w", code, err)
		}
		byCode[code] = bomAccum{count: cur.count + 1, total: nextTotal}
	}

	groups, err := buildOriginGroups(byCode, grandTotal)
	if err != nil {
		return domain.OriginRollup{}, err
	}
	return domain.OriginRollup{
		PartID:     part.ID,
		PartCode:   part.PartCode,
		TotalValue: grandTotal,
		Groups:     groups,
	}, nil
}

func buildOriginGroups(byCode map[string]bomAccum, grandTotal domain.Decimal) ([]domain.OriginGroup, error) {
	hundred, err := domain.DecimalFromInt(percentScaleInt)
	if err != nil {
		return nil, fmt.Errorf("percent scale: %w", err)
	}

	groups := make([]domain.OriginGroup, 0, len(byCode))
	for code, acc := range byCode {
		var share domain.Decimal
		if !grandTotal.IsZero() {
			scaled, mulErr := acc.total.Mul(hundred)
			if mulErr != nil {
				return nil, fmt.Errorf("bom group %q share mul: %w", code, mulErr)
			}
			share, err = scaled.Div(grandTotal)
			if err != nil {
				return nil, fmt.Errorf("bom group %q share div: %w", code, err)
			}
		}
		groups = append(groups, domain.OriginGroup{
			CommodityCode: code,
			LineCount:     acc.count,
			TotalValue:    acc.total,
			SharePercent:  share,
		})
	}

	slices.SortFunc(groups, func(a, b domain.OriginGroup) int {
		if c := b.TotalValue.Cmp(a.TotalValue); c != 0 {
			return c
		}
		return strings.Compare(a.CommodityCode, b.CommodityCode)
	})
	return groups, nil
}

// EvaluateThreshold reports whether the combined SharePercent of commodity codes in
// originatingCodes meets or exceeds minSharePercent, returning the combined share.
func EvaluateThreshold(
	rollup domain.OriginRollup,
	originatingCodes []string,
	minSharePercent domain.Decimal,
) (bool, domain.Decimal, error) {
	allowed := make(map[string]struct{}, len(originatingCodes))
	for _, c := range originatingCodes {
		if norm := strings.ToUpper(strings.TrimSpace(c)); norm != "" {
			allowed[norm] = struct{}{}
		}
	}

	var combined domain.Decimal
	for _, g := range rollup.Groups {
		if _, ok := allowed[strings.ToUpper(strings.TrimSpace(g.CommodityCode))]; ok {
			var err error
			combined, err = combined.Add(g.SharePercent)
			if err != nil {
				return false, domain.Decimal{}, fmt.Errorf("sum originating share: %w", err)
			}
		}
	}
	return combined.Cmp(minSharePercent) >= 0, combined, nil
}
