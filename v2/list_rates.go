package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/otuschhoff/okuri/carrierbridge"
)

const (
	moneyRoundScale       = 100.0
	fedexFreightMinKgBand = 68.0
)

// CarrierListZone maps an (origin_country, dest_country, service_group) lane
// to an official carrier tariff zone (e.g. FedEx "R" for DE->FR, UPS "3" for DE->FR).
type CarrierListZone struct {
	Carrier       string `json:"carrier"`
	OriginCountry string `json:"origin_country"`
	DestCountry   string `json:"dest_country"`
	ServiceGroup  string `json:"service_group"`
	Zone          string `json:"zone"`
	SourceLabel   string `json:"source_label,omitempty"`
	EffectiveDate string `json:"effective_date,omitempty"`
}

// CarrierListRate represents one published weight-band or per-kg over-limit
// tariff row from an official public carrier service & rate guide.
type CarrierListRate struct {
	Carrier         string  `json:"carrier"`
	OriginCountry   string  `json:"origin_country"`
	ServiceCode     string  `json:"service_code"`
	ServiceName     string  `json:"service_name"`
	ServiceGroup    string  `json:"service_group"`
	Zone            string  `json:"zone"`
	MinWeightKg     float64 `json:"min_weight_kg,omitempty"`
	MaxWeightKg     float64 `json:"max_weight_kg"`
	MinParcels      int     `json:"min_parcels,omitempty"`
	MaxParcels      int     `json:"max_parcels,omitempty"`
	Price           float64 `json:"price"`
	PerKg           bool    `json:"per_kg,omitempty"`
	MinPrice        float64 `json:"min_price,omitempty"`
	Currency        string  `json:"currency,omitempty"`
	TransitDays     int     `json:"transit_days,omitempty"`
	TimeDefinite    string  `json:"time_definite,omitempty"`
	CustomsIncluded bool    `json:"customs_included"`
	TrackingLevel   string  `json:"tracking_level,omitempty"`
	SourceLabel     string  `json:"source_label,omitempty"`
	EffectiveDate   string  `json:"effective_date,omitempty"`
}

// CarrierListRateBundle is the JSON import format accepted by `okuri rates import-list`.
type CarrierListRateBundle struct {
	Zones []CarrierListZone `json:"zones"`
	Rates []CarrierListRate `json:"rates"`
}

// CarrierListRateSummary reports imported list-rate counts per carrier.
type CarrierListRateSummary struct {
	Carrier       string `json:"carrier"`
	OriginCountry string `json:"origin_country"`
	ZoneCount     int    `json:"zone_count"`
	RateCount     int    `json:"rate_count"`
	EffectiveDate string `json:"effective_date,omitempty"`
	SourceLabel   string `json:"source_label,omitempty"`
}

// ImportCarrierListRates atomically replaces static list zones and rates for
// each (carrier, origin_country) pair present in bundle so imports are idempotent.
func (s *Store) ImportCarrierListRates(ctx context.Context, bundle CarrierListRateBundle) (int, int, error) {
	if s == nil || s.h == nil {
		return 0, 0, errors.New("v2 store not initialized")
	}
	tx, err := s.h.Writer().BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("begin list rate import tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if cErr := clearListRatePairsTx(ctx, tx, bundle); cErr != nil {
		return 0, 0, cErr
	}
	zonesInserted, err := insertListZonesTx(ctx, tx, bundle.Zones)
	if err != nil {
		return 0, 0, err
	}
	ratesInserted, err := insertListRatesTx(ctx, tx, bundle.Rates)
	if err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("commit list rate import: %w", err)
	}
	return zonesInserted, ratesInserted, nil
}

func clearListRatePairsTx(ctx context.Context, tx *sql.Tx, bundle CarrierListRateBundle) error {
	type pair struct{ carrier, origin string }
	pairs := make(map[pair]struct{})
	for _, z := range bundle.Zones {
		pairs[pair{strings.TrimSpace(z.Carrier), strings.ToUpper(strings.TrimSpace(z.OriginCountry))}] = struct{}{}
	}
	for _, r := range bundle.Rates {
		pairs[pair{strings.TrimSpace(r.Carrier), strings.ToUpper(strings.TrimSpace(r.OriginCountry))}] = struct{}{}
	}
	for p := range pairs {
		if p.carrier == "" || p.origin == "" {
			continue
		}
		if _, dErr := tx.ExecContext(ctx, `DELETE FROM carrier_list_zones WHERE carrier = ? AND origin_country = ?`, p.carrier, p.origin); dErr != nil {
			return fmt.Errorf("clear carrier_list_zones (%s/%s): %w", p.carrier, p.origin, dErr)
		}
		if _, dErr := tx.ExecContext(ctx, `DELETE FROM carrier_list_rates WHERE carrier = ? AND origin_country = ?`, p.carrier, p.origin); dErr != nil {
			return fmt.Errorf("clear carrier_list_rates (%s/%s): %w", p.carrier, p.origin, dErr)
		}
	}
	return nil
}

func insertListZonesTx(ctx context.Context, tx *sql.Tx, zones []CarrierListZone) (int, error) {
	zStmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO carrier_list_zones (
			carrier, origin_country, dest_country, service_group, zone, source_label, effective_date
		) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, fmt.Errorf("prepare carrier_list_zones insert: %w", err)
	}
	defer func() { _ = zStmt.Close() }()

	inserted := 0
	for _, z := range zones {
		carrier := strings.TrimSpace(z.Carrier)
		orig := strings.ToUpper(strings.TrimSpace(z.OriginCountry))
		dest := strings.ToUpper(strings.TrimSpace(z.DestCountry))
		grp := strings.ToLower(strings.TrimSpace(z.ServiceGroup))
		zone := strings.ToUpper(strings.TrimSpace(z.Zone))
		if carrier == "" || orig == "" || dest == "" || grp == "" || zone == "" {
			continue
		}
		if _, iErr := zStmt.ExecContext(ctx, carrier, orig, dest, grp, zone, strings.TrimSpace(z.SourceLabel), strings.TrimSpace(z.EffectiveDate)); iErr != nil {
			return 0, fmt.Errorf("insert carrier_list_zone %s %s->%s: %w", carrier, orig, dest, iErr)
		}
		inserted++
	}
	return inserted, nil
}

func insertListRatesTx(ctx context.Context, tx *sql.Tx, rates []CarrierListRate) (int, error) {
	rStmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO carrier_list_rates (
			carrier, origin_country, service_code, service_name, service_group, zone,
			min_weight_kg, max_weight_kg, min_parcels, max_parcels,
			price, per_kg, min_price, currency,
			transit_days, time_definite, customs_included, tracking_level,
			source_label, effective_date
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, fmt.Errorf("prepare carrier_list_rates insert: %w", err)
	}
	defer func() { _ = rStmt.Close() }()

	inserted := 0
	for _, r := range rates {
		carrier := strings.TrimSpace(r.Carrier)
		orig := strings.ToUpper(strings.TrimSpace(r.OriginCountry))
		code := strings.TrimSpace(r.ServiceCode)
		name := strings.TrimSpace(r.ServiceName)
		grp := strings.ToLower(strings.TrimSpace(r.ServiceGroup))
		zone := strings.ToUpper(strings.TrimSpace(r.Zone))
		if carrier == "" || orig == "" || code == "" || name == "" || grp == "" || zone == "" || r.Price <= 0 {
			continue
		}
		curr := strings.ToUpper(strings.TrimSpace(r.Currency))
		if curr == "" {
			curr = "EUR"
		}
		trk := strings.ToLower(strings.TrimSpace(r.TrackingLevel))
		if trk == "" {
			trk = carrierbridge.TrackingLevelFull
		}
		perKgInt, custInt := 0, 0
		if r.PerKg {
			perKgInt = 1
		}
		if r.CustomsIncluded {
			custInt = 1
		}
		if _, iErr := rStmt.ExecContext(ctx,
			carrier, orig, code, name, grp, zone,
			r.MinWeightKg, r.MaxWeightKg, r.MinParcels, r.MaxParcels,
			r.Price, perKgInt, r.MinPrice, curr,
			r.TransitDays, strings.TrimSpace(r.TimeDefinite), custInt, trk,
			strings.TrimSpace(r.SourceLabel), strings.TrimSpace(r.EffectiveDate),
		); iErr != nil {
			return 0, fmt.Errorf("insert carrier_list_rate %s %s zone %s: %w", carrier, code, zone, iErr)
		}
		inserted++
	}
	return inserted, nil
}

// GetCarrierListRateSummary returns imported static list-rate inventory per carrier/origin.
func (s *Store) GetCarrierListRateSummary(ctx context.Context) ([]CarrierListRateSummary, error) {
	if s == nil || s.h == nil {
		return []CarrierListRateSummary{}, nil
	}
	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT r.carrier, r.origin_country,
		       (SELECT COUNT(*) FROM carrier_list_zones z WHERE z.carrier = r.carrier AND z.origin_country = r.origin_country) AS zone_cnt,
		       COUNT(*) AS rate_cnt,
		       MAX(r.effective_date),
		       MAX(r.source_label)
		FROM carrier_list_rates r
		GROUP BY r.carrier, r.origin_country
		ORDER BY r.carrier ASC, r.origin_country ASC`)
	if err != nil {
		return nil, fmt.Errorf("query carrier_list_rates summary: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]CarrierListRateSummary, 0)
	for rows.Next() {
		var row CarrierListRateSummary
		if sErr := rows.Scan(&row.Carrier, &row.OriginCountry, &row.ZoneCount, &row.RateCount, &row.EffectiveDate, &row.SourceLabel); sErr != nil {
			return nil, fmt.Errorf("scan list rate summary: %w", sErr)
		}
		out = append(out, row)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate list rate summary: %w", rErr)
	}
	return out, nil
}

type listRateRow struct {
	carrier         string
	serviceCode     string
	serviceName     string
	zone            string
	minWeightKg     float64
	maxWeightKg     float64
	price           float64
	perKg           bool
	minPrice        float64
	currency        string
	transitDays     int
	timeDefinite    string
	customsIncluded bool
	trackingLevel   string
	sourceLabel     string
	effectiveDate   string
}

// LookupCarrierListRates resolves published static list-rate quotes from okuri.db
// for (originCountry, destCountry, billableKg, parcelCount). For each matching
// (carrier, service_code), it prefers the tightest flat weight band (max_weight_kg >= weight),
// falling back to per-kg over-limit bands (ceil(weight) * price, floored by min_price).
func (s *Store) LookupCarrierListRates(
	ctx context.Context,
	originCountry string,
	destCountry string,
	billableKg float64,
	parcelCount int,
) ([]carrierbridge.RateQuote, error) {
	if s == nil || s.h == nil {
		return nil, nil
	}
	orig := strings.ToUpper(strings.TrimSpace(originCountry))
	dest := strings.ToUpper(strings.TrimSpace(destCountry))
	if orig == "" || dest == "" || billableKg <= 0 {
		return nil, nil
	}
	if parcelCount <= 0 {
		parcelCount = 1
	}

	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT r.carrier, r.service_code, r.service_name, r.zone,
		       r.min_weight_kg, r.max_weight_kg, r.price, r.per_kg, r.min_price, r.currency,
		       r.transit_days, r.time_definite, r.customs_included, r.tracking_level,
		       r.source_label, r.effective_date
		FROM carrier_list_zones z
		JOIN carrier_list_rates r
		  ON r.carrier = z.carrier
		 AND r.origin_country = z.origin_country
		 AND r.service_group = z.service_group
		 AND r.zone = z.zone
		WHERE z.origin_country = ?
		  AND z.dest_country = ?
		  AND (r.min_parcels = 0 OR r.min_parcels <= ?)
		  AND (r.max_parcels = 0 OR r.max_parcels >= ?)
		ORDER BY r.carrier ASC, r.service_code ASC, r.per_kg ASC, r.max_weight_kg ASC`,
		orig, dest, parcelCount, parcelCount,
	)
	if err != nil {
		return nil, fmt.Errorf("query carrier list rates (%s->%s): %w", orig, dest, err)
	}
	defer func() { _ = rows.Close() }()

	type svcKey struct{ carrier, code string }
	grouped := make(map[svcKey][]listRateRow)
	order := make([]svcKey, 0)
	for rows.Next() {
		var r listRateRow
		var perKgInt, custInt int
		if sErr := rows.Scan(
			&r.carrier, &r.serviceCode, &r.serviceName, &r.zone,
			&r.minWeightKg, &r.maxWeightKg, &r.price, &perKgInt, &r.minPrice, &r.currency,
			&r.transitDays, &r.timeDefinite, &custInt, &r.trackingLevel,
			&r.sourceLabel, &r.effectiveDate,
		); sErr != nil {
			return nil, fmt.Errorf("scan carrier list rate: %w", sErr)
		}
		r.perKg = perKgInt != 0
		r.customsIncluded = custInt != 0
		k := svcKey{r.carrier, r.serviceCode}
		if _, exists := grouped[k]; !exists {
			order = append(order, k)
		}
		grouped[k] = append(grouped[k], r)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate carrier list rates: %w", rErr)
	}

	quotes := make([]carrierbridge.RateQuote, 0, len(order))
	for _, k := range order {
		if q, ok := priceServiceFromBands(grouped[k], dest, billableKg); ok {
			quotes = append(quotes, q)
		}
	}
	return quotes, nil
}

func priceServiceFromBands(bands []listRateRow, destCountry string, billableKg float64) (carrierbridge.RateQuote, bool) {
	// 1. Prefer smallest flat weight band covering billableKg.
	for _, b := range bands {
		if !b.perKg && b.maxWeightKg >= billableKg && (b.minWeightKg == 0 || billableKg >= b.minWeightKg) {
			return buildPublishedListQuote(b, destCountry, b.price), true
		}
	}
	// 2. Otherwise match a per-kg over-limit band (e.g. >70 kg or >200 kg).
	roundedKg := math.Ceil(billableKg)
	for _, b := range bands {
		if !b.perKg {
			continue
		}
		if billableKg >= b.minWeightKg && (b.maxWeightKg == 0 || billableKg <= b.maxWeightKg) {
			total := roundedKg * b.price
			if b.minPrice > 0 && total < b.minPrice {
				total = b.minPrice
			}
			total = math.Round(total*moneyRoundScale) / moneyRoundScale
			return buildPublishedListQuote(b, destCountry, total), true
		}
	}
	return carrierbridge.RateQuote{}, false
}

func buildPublishedListQuote(b listRateRow, destCountry string, price float64) carrierbridge.RateQuote {
	cost := math.Round(price*moneyRoundScale) / moneyRoundScale
	days := b.transitDays
	if days <= 0 {
		days = carrierbridge.EstimateTransitDays(b.serviceName, destCountry)
	}
	eta := carrierbridge.EstimateTransitWindow(b.carrier, b.serviceName, destCountry)
	if days == 1 {
		eta = "1 business day"
	} else if days > 1 {
		eta = fmt.Sprintf("Est. %d business days", days)
	}
	sourceNote := b.sourceLabel
	if sourceNote == "" {
		sourceNote = b.carrier + " published list tariff"
	}
	reason := fmt.Sprintf("Published list rate (%s · Zone %s · door-to-door pickup incl., excl. contract discount & fuel)", sourceNote, b.zone)
	// FedEx per-kg bands starting at >=68 kg represent FedEx IPF/IEF/Domestic Freight services
	// capable of carrying individual pieces above the 68 kg parcel limit.
	isFreight := strings.Contains(strings.ToUpper(b.serviceName), "FREIGHT") ||
		(b.perKg && strings.EqualFold(b.carrier, "FedEx") && b.minWeightKg >= fedexFreightMinKgBand)
	return carrierbridge.RateQuote{
		Carrier:         b.carrier,
		ServiceCode:     b.serviceCode,
		ServiceName:     b.serviceName,
		Source:          carrierbridge.QuoteSourcePublishedList,
		EstimatedCost:   &cost,
		Currency:        b.currency,
		EstimatedDays:   eta,
		TransitDays:     days,
		TimeDefinite:    b.timeDefinite,
		CustomsIncluded: b.customsIncluded,
		PickupIncluded:  true,
		IsFreight:       isFreight,
		TrackingLevel:   b.trackingLevel,
		Reason:          reason,
	}
}
