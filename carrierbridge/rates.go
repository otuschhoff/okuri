package carrierbridge

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	// DefaultVolumetricDivisor is the standard express-parcel volumetric divisor (cm³ per kg).
	// Used by DHL Express, FedEx International, and UPS Express: (L_cm * W_cm * H_cm) / 5000.
	DefaultVolumetricDivisor = 5000.0
	mm3PerCm3                = 1000.0
	weightRoundScale         = 1000.0

	// QuoteSourceLiveAPI indicates a live contracted rate fetched from a carrier REST API.
	QuoteSourceLiveAPI = "live_api"
	// QuoteSourceStaticZone indicates a price resolved from a static forwarder zone/weight tariff.
	QuoteSourceStaticZone = "static_zone"
	// QuoteSourcePublishedList indicates an official published carrier list rate stored statically
	// in okuri.db as a fallback until live carrier API rates are active for that carrier.
	QuoteSourcePublishedList = "published_list"
	// QuoteSourceHistorical indicates a data-driven carrier/service recommendation from past shipments.
	QuoteSourceHistorical = "historical_benchmark"
)

// ParcelDimensions captures the physical dimensions (in millimetres) and actual scale weight (in kg)
// of one physical handling unit / parcel.
type ParcelDimensions struct {
	LengthMM      float64 `json:"length_mm"`
	WidthMM       float64 `json:"width_mm"`
	HeightMM      float64 `json:"height_mm"`
	GrossWeightKg float64 `json:"gross_weight_kg"`
}

// WeightSummary summarizes actual, volumetric, and carrier-billable weights across all parcels
// in a shipment. Carriers bill max(actual, volumetric) per parcel and sum across pieces.
type WeightSummary struct {
	ParcelCount        int     `json:"parcel_count"`
	ActualWeightKg     float64 `json:"actual_weight_kg"`
	VolumetricWeightKg float64 `json:"volumetric_weight_kg"`
	BillableWeightKg   float64 `json:"billable_weight_kg"`
	DimensionalApplied bool    `json:"dimensional_applied"`
}

// RateQuote represents one ranked carrier & service option returned for a shipment.
type RateQuote struct {
	Carrier         string   `json:"carrier"`
	ForwarderCode   string   `json:"forwarder_code,omitempty"`
	ServiceCode     string   `json:"service_code"`
	ServiceName     string   `json:"service_name"`
	Source          string   `json:"source"`
	EstimatedCost   *float64 `json:"estimated_cost,omitempty"`
	Currency        string   `json:"currency,omitempty"`
	EstimatedDays   string   `json:"estimated_days,omitempty"`
	TransitDays     int      `json:"transit_days,omitempty"`
	TimeDefinite    string   `json:"time_definite,omitempty"`
	CustomsIncluded bool     `json:"customs_included"`
	PickupIncluded  bool     `json:"pickup_included"`
	IsFreight       bool     `json:"is_freight,omitempty"`
	TrackingLevel   string   `json:"tracking_level,omitempty"`
	InsuredValue    *float64 `json:"insured_value,omitempty"`
	InsuranceCost   *float64 `json:"insurance_cost,omitempty"`
	HistoricalCount int      `json:"historical_count,omitempty"`
	Recommended     bool     `json:"recommended"`
	Reason          string   `json:"reason,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
	PrunedReason    string   `json:"pruned_reason,omitempty"`
}

// RateFilterCriteria captures operator-selected shipping constraints used to
// filter, price (e.g. shipment insurance), and rank carrier options.
type RateFilterCriteria struct {
	MaxDeliveryDays   int     `json:"max_delivery_days,omitempty"`
	InsuranceValue    float64 `json:"insurance_value,omitempty"`
	InsuranceCurrency string  `json:"insurance_currency,omitempty"`
	CustomsMode       string  `json:"customs_mode,omitempty"` // "auto" | "required" | "none"
	RequireTracking   bool    `json:"require_tracking"`
	RequirePickup     bool    `json:"require_pickup"`
}

// ShipmentRatesResponse is returned by GET /api/consignments/{id}/rates.
type ShipmentRatesResponse struct {
	ConsignmentID       int                `json:"consignment_id"`
	ConsignmentNumber   int                `json:"consignment_number"`
	DestinationCountry  string             `json:"destination_country"`
	DestinationZip      string             `json:"destination_zip,omitempty"`
	Incoterm            string             `json:"incoterm,omitempty"`
	CustomsRequired     bool               `json:"customs_required"`
	DefaultInvoiceValue float64            `json:"default_invoice_value,omitempty"`
	DefaultCurrency     string             `json:"default_currency,omitempty"`
	Criteria            RateFilterCriteria `json:"criteria"`
	Weight              WeightSummary      `json:"weight"`
	Quotes              []RateQuote        `json:"quotes"`
	HiddenQuotes        []RateQuote        `json:"hidden_quotes,omitempty"`
	Notes               []string           `json:"notes,omitempty"`
}

func roundKg(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	return math.Round(v*weightRoundScale) / weightRoundScale
}

// ComputeWeightSummary calculates per-parcel volumetric weight (L×W×H cm / divisor) and
// carrier-billable weight = sum(max(actual_i, volumetric_i)) across all parcels.
func ComputeWeightSummary(parcels []ParcelDimensions, divisor float64) WeightSummary {
	if divisor <= 0 {
		divisor = DefaultVolumetricDivisor
	}
	var actualSum, volSum, billableSum float64
	for _, p := range parcels {
		act := max(p.GrossWeightKg, 0)
		var vol float64
		if p.LengthMM > 0 && p.WidthMM > 0 && p.HeightMM > 0 {
			cm3 := (p.LengthMM * p.WidthMM * p.HeightMM) / mm3PerCm3
			vol = cm3 / divisor
		}
		actualSum += act
		volSum += vol
		billableSum += max(act, vol)
	}
	actR := roundKg(actualSum)
	volR := roundKg(volSum)
	billR := roundKg(billableSum)
	return WeightSummary{
		ParcelCount:        len(parcels),
		ActualWeightKg:     actR,
		VolumetricWeightKg: volR,
		BillableWeightKg:   billR,
		DimensionalApplied: billR > actR && volR > 0,
	}
}

// IsEUCountry reports whether an ISO 3166-1 alpha-2 country code is one of the 27 EU member states.
func IsEUCountry(iso2 string) bool {
	switch strings.ToUpper(strings.TrimSpace(iso2)) {
	case "AT", "BE", "BG", "CY", "CZ", "DE", "DK", "EE", "ES", "FI",
		"FR", "GR", "HR", "HU", "IE", "IT", "LT", "LU", "LV", "MT",
		"NL", "PL", "PT", "RO", "SE", "SI", "SK":
		return true
	default:
		return false
	}
}

// IsEUCustomsTerritory reports whether an address (ISO 3166-1 alpha-2 code plus
// optional postal code) lies inside the Customs Territory of the European Union
// under Union Customs Code (Regulation (EU) No 952/2013, Article 4) and the
// Windsor Framework for Northern Ireland goods movements.
//
// EU political membership and the EU customs territory are not identical:
//   - Non-EU territories INSIDE the EU customs territory: Monaco (MC),
//     French outermost regions (GP, MQ, GF, RE, YT, MF), and Northern Ireland (XI).
//   - EU member-state territories EXCLUDED from the EU customs territory:
//     Heligoland (DE 27498), Büsingen am Hochrhein (DE 78266), Livigno (IT 23041),
//     Campione d'Italia (IT 22060), Ceuta (ES 51xxx), Melilla (ES 52xxx),
//     Faroe Islands (FO), Greenland (GL), Dutch Caribbean (AW, CW, SX, BQ),
//     and French overseas collectivities (BL, PM, PF, NC, WF, TF).
func IsEUCustomsTerritory(iso2, postalCode string) bool {
	cc := strings.ToUpper(strings.TrimSpace(iso2))
	zip := strings.ToUpper(strings.TrimSpace(postalCode))
	// Strip optional country prefix on postal codes like "DE-27498" or "D-78266".
	if idx := strings.IndexByte(zip, '-'); idx > 0 && idx <= 2 {
		zip = strings.TrimSpace(zip[idx+1:])
	}

	switch cc {
	case "DE":
		return zip != "27498" && zip != "78266"
	case "IT":
		return zip != "23041" && zip != "22060"
	case "ES":
		return !strings.HasPrefix(zip, "51") && !strings.HasPrefix(zip, "52")
	case "MC", "GP", "MQ", "GF", "RE", "YT", "MF", "XI":
		return true
	case "GB":
		// Northern Ireland (BT postcodes) aligns with EU customs rules for goods under the Windsor Framework.
		return strings.HasPrefix(zip, "BT")
	default:
		return IsEUCountry(cc)
	}
}

const (
	rankLiveAPI       = 0
	rankStaticZone    = 1
	rankPublishedList = 2
	rankHistorical    = 3
	rankFallback      = 4
)

func sourceRank(src string) int {
	switch src {
	case QuoteSourceLiveAPI:
		return rankLiveAPI
	case QuoteSourceStaticZone:
		return rankStaticZone
	case QuoteSourcePublishedList:
		return rankPublishedList
	case QuoteSourceHistorical:
		return rankHistorical
	default:
		return rankFallback
	}
}

// RankQuotes sorts quotes deterministically (live API -> static zone -> historical benchmark,
// breaking ties by lowest cost or highest historical shipment volume) and marks the top option
// as Recommended.
func RankQuotes(quotes []RateQuote) []RateQuote {
	if len(quotes) == 0 {
		return []RateQuote{}
	}
	out := make([]RateQuote, len(quotes))
	copy(out, quotes)
	for i := range out {
		out[i].Recommended = false
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := sourceRank(out[i].Source), sourceRank(out[j].Source)
		if ri != rj {
			return ri < rj
		}
		if out[i].EstimatedCost != nil && out[j].EstimatedCost != nil && *out[i].EstimatedCost != *out[j].EstimatedCost {
			return *out[i].EstimatedCost < *out[j].EstimatedCost
		}
		if out[i].HistoricalCount != out[j].HistoricalCount {
			return out[i].HistoricalCount > out[j].HistoricalCount
		}
		return out[i].ServiceName < out[j].ServiceName
	})
	out[0].Recommended = true
	return out
}

// EstimateTransitWindow returns a practical transit-time hint from carrier/service/destination.
func EstimateTransitWindow(carrier, service, destCountry string) string {
	u := strings.ToUpper(service)
	dest := strings.ToUpper(strings.TrimSpace(destCountry))
	isExpress := strings.Contains(u, "EXPRESS") || strings.Contains(u, "PRIORITY") || strings.Contains(u, "09:00") || strings.Contains(u, "10:00") || strings.Contains(u, "12:00") || strings.Contains(u, "SAVER")
	if dest == "DE" {
		if isExpress {
			return "1 business day"
		}
		return "1–2 business days"
	}
	if IsEUCountry(dest) {
		if isExpress {
			return "1–2 business days"
		}
		return "2–4 business days"
	}
	_ = carrier
	if isExpress {
		return "2–4 business days"
	}
	return "4–7 business days"
}

// EstimateTransitDays returns a conservative numeric business-day estimate for
// historical/static services so max-delivery-duration filtering works uniformly.
func EstimateTransitDays(service, destCountry string) int {
	u := strings.ToUpper(service)
	dest := strings.ToUpper(strings.TrimSpace(destCountry))
	isExpress := strings.Contains(u, "EXPRESS") || strings.Contains(u, "PRIORITY") ||
		strings.Contains(u, "09:00") || strings.Contains(u, "10:00") || strings.Contains(u, "10:30") ||
		strings.Contains(u, "12:00") || strings.Contains(u, "SAVER")
	if dest == "DE" {
		if isExpress {
			return 1
		}
		return 2 //nolint:mnd // standard domestic parcel transit window
	}
	if IsEUCountry(dest) {
		if isExpress {
			return 2 //nolint:mnd // express intra-EU upper bound
		}
		return 4 //nolint:mnd // economy intra-EU upper bound
	}
	if isExpress {
		return 4 //nolint:mnd // express intercontinental upper bound
	}
	return 7 //nolint:mnd // economy intercontinental upper bound
}

// DetectTimeDefinite extracts a guaranteed morning/midday delivery time window
// (such as "09:00", "10:00", "10:30", or "12:00") from a carrier service name.
func DetectTimeDefinite(service string) string {
	u := strings.ToUpper(service)
	for _, slot := range []string{"09:00", "10:00", "10:30", "12:00"} {
		if strings.Contains(u, slot) {
			return slot
		}
	}
	if strings.Contains(u, "9:00") {
		return "09:00"
	}
	return ""
}

// TrackingLevelFull / Basic / None describe parcel tracking visibility for a service.
const (
	TrackingLevelFull  = "full"
	TrackingLevelBasic = "basic"
	TrackingLevelNone  = "none"
)

func trackingRank(lvl string) int {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case TrackingLevelFull:
		return 2 //nolint:mnd // highest tracking tier
	case TrackingLevelBasic:
		return 1
	default:
		return 0
	}
}

func isSpecialtyPrunedService(q RateQuote) (string, bool) {
	uName := strings.ToUpper(strings.TrimSpace(q.ServiceName))
	uCode := strings.ToUpper(strings.TrimSpace(q.ServiceCode))
	if strings.Contains(uName, "MEDICAL") || (strings.EqualFold(q.Carrier, carrierNameDHL) && (uCode == "Q" || uCode == "C")) {
		return "Specialty clinical/medical service", true
	}
	if strings.Contains(uName, "EXPRESS EASY") || (strings.EqualFold(q.Carrier, carrierNameDHL) && (uCode == "7" || uCode == "8")) {
		return "Retail counter rate (superseded by contracted account rate)", true
	}
	if strings.Contains(uName, "BREAKBULK") || strings.Contains(uName, "JETLINE") || strings.Contains(uName, "SPRINTLINE") {
		return "Specialized charter/breakbulk service", true
	}
	return "", false
}

func isLaneInappropriateHistorical(q RateQuote, originCountry, destCountry string) (string, bool) {
	if q.Source != QuoteSourceHistorical {
		return "", false
	}
	orig := strings.ToUpper(strings.TrimSpace(originCountry))
	dest := strings.ToUpper(strings.TrimSpace(destCountry))
	u := strings.ToUpper(strings.TrimSpace(q.ServiceName))

	// Domestic-only tariff label on an international lane is non-sensical.
	if orig != "" && dest != "" && orig != dest && strings.HasPrefix(u, "DOMESTIC") {
		return "Domestic-only service on international destination", true
	}
	// Non-EU-only Worldwide label on an intra-EU lane (unless explicitly marked EU).
	if orig != "" && dest != "" && IsEUCountry(orig) && IsEUCountry(dest) &&
		strings.Contains(u, "WORLDWIDE") && !strings.Contains(u, "EU") {
		return "Non-EU worldwide service on intra-EU lane", true
	}
	return "", false
}

func checkQuoteCriteria(q RateQuote, customsRequired bool, criteria RateFilterCriteria) (string, bool) {
	if criteria.MaxDeliveryDays > 0 && q.TransitDays > 0 && q.TransitDays > criteria.MaxDeliveryDays {
		return fmt.Sprintf("Exceeds max delivery duration (%dd > %dd)", q.TransitDays, criteria.MaxDeliveryDays), true
	}
	if customsRequired && !q.CustomsIncluded {
		return "Does not include customs clearance", true
	}
	if criteria.RequireTracking && trackingRank(q.TrackingLevel) < trackingRank(TrackingLevelFull) {
		return "Does not include full parcel tracking", true
	}
	if criteria.RequirePickup && !q.PickupIncluded {
		return "Does not include pickup at sender's address", true
	}
	return "", false
}

func isStrictlyDominatedPriced(candidate, other RateQuote) bool {
	if candidate.Source != other.Source {
		return false
	}
	if candidate.Source != QuoteSourceLiveAPI && candidate.Source != QuoteSourcePublishedList {
		return false
	}
	if !strings.EqualFold(candidate.Carrier, other.Carrier) {
		return false
	}
	if candidate.EstimatedCost == nil || other.EstimatedCost == nil {
		return false
	}
	if !strings.EqualFold(candidate.Currency, other.Currency) {
		return false
	}
	// "other" must be strictly cheaper and at least as fast.
	if *other.EstimatedCost >= *candidate.EstimatedCost {
		return false
	}
	if candidate.TransitDays > 0 && (other.TransitDays <= 0 || other.TransitDays > candidate.TransitDays) {
		return false
	}
	// A time-definite morning delivery (e.g. 10:30, 12:00) adds real value over end-of-day
	// or a later cutoff, so it is NOT dominated unless "other" guarantees an equal or earlier slot.
	if candidate.TimeDefinite != "" {
		if other.TimeDefinite == "" || other.TimeDefinite > candidate.TimeDefinite {
			return false
		}
	}
	if candidate.CustomsIncluded && !other.CustomsIncluded {
		return false
	}
	if candidate.PickupIncluded && !other.PickupIncluded {
		return false
	}
	if trackingRank(candidate.TrackingLevel) > trackingRank(other.TrackingLevel) {
		return false
	}
	return true
}

func collectCarrierSourceSets(quotes []RateQuote) (map[string]struct{}, map[string]struct{}) {
	liveCarriers := make(map[string]struct{})
	listCarriers := make(map[string]struct{})
	for _, q := range quotes {
		if q.EstimatedCost == nil {
			continue
		}
		if _, isSpec := isSpecialtyPrunedService(q); isSpec {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(q.Carrier))
		switch q.Source {
		case QuoteSourceLiveAPI:
			liveCarriers[key] = struct{}{}
		case QuoteSourcePublishedList:
			listCarriers[key] = struct{}{}
		}
	}
	return liveCarriers, listCarriers
}

func pruneSingleQuoteReason(
	q RateQuote,
	liveCarriers map[string]struct{},
	listCarriers map[string]struct{},
	originCountry string,
	destCountry string,
	customsRequired bool,
	criteria RateFilterCriteria,
) string {
	if reason, pruned := isSpecialtyPrunedService(q); pruned {
		return reason
	}
	ck := strings.ToUpper(strings.TrimSpace(q.Carrier))
	if _, hasLive := liveCarriers[ck]; hasLive && (q.Source == QuoteSourcePublishedList || q.Source == QuoteSourceHistorical) {
		return "Superseded by live carrier rates"
	}
	if _, hasList := listCarriers[ck]; hasList && q.Source == QuoteSourceHistorical {
		return "Superseded by published list rates"
	}
	if reason, pruned := isLaneInappropriateHistorical(q, originCountry, destCountry); pruned {
		return reason
	}
	if reason, pruned := checkQuoteCriteria(q, customsRequired, criteria); pruned {
		return reason
	}
	return ""
}

func findDominatedBy(candidates []RateQuote, idx int) string {
	cand := candidates[idx]
	for j, other := range candidates {
		if j != idx && isStrictlyDominatedPriced(cand, other) {
			return other.ServiceName
		}
	}
	return ""
}

// FilterAndPruneQuotes applies specialty-service exclusion, live-supersedes-list/historical
// deduplication, lane sanity checks, per-parcel physical weight/dimension eligibility checks,
// operator criteria filters (max delivery days, customs, full tracking, sender pickup), and
// same-carrier Pareto dominance pruning. Pruned options are returned in hidden with explicit
// PrunedReason strings so operators can optionally inspect them.
func FilterAndPruneQuotes(
	quotes []RateQuote,
	originCountry string,
	destCountry string,
	customsRequired bool,
	criteria RateFilterCriteria,
	parcels ...ParcelDimensions,
) ([]RateQuote, []RateQuote) {
	if len(quotes) == 0 {
		return []RateQuote{}, nil
	}
	liveCarriers, listCarriers := collectCarrierSourceSets(quotes)
	candidates := make([]RateQuote, 0, len(quotes))
	hidden := make([]RateQuote, 0)
	for _, q := range quotes {
		if reason := pruneSingleQuoteReason(q, liveCarriers, listCarriers, originCountry, destCountry, customsRequired, criteria); reason != "" {
			q.PrunedReason = reason
			hidden = append(hidden, q)
			continue
		}
		if len(parcels) > 0 && q.Source != QuoteSourceLiveAPI {
			ineligible, warns := CheckParcelEligibility(q.Carrier, q.IsFreight, parcels)
			if ineligible != "" {
				q.PrunedReason = ineligible
				hidden = append(hidden, q)
				continue
			}
			if len(warns) > 0 {
				q.Warnings = append(q.Warnings, warns...)
			}
		}
		candidates = append(candidates, q)
	}

	visible := make([]RateQuote, 0, len(candidates))
	for i, cand := range candidates {
		if domBy := findDominatedBy(candidates, i); domBy != "" {
			cand.PrunedReason = fmt.Sprintf("More expensive than %s without faster delivery or extra service", domBy)
			hidden = append(hidden, cand)
			continue
		}
		visible = append(visible, cand)
	}
	return RankQuotes(visible), hidden
}

// EstimateCarrierFromService infers a display carrier brand from a static tariff service label.
func EstimateCarrierFromService(service string) string {
	u := strings.ToUpper(strings.TrimSpace(service))
	switch {
	case strings.Contains(u, "DHL"):
		return "DHL"
	case strings.Contains(u, "FEDEX") || strings.Contains(u, "FDX"):
		return carrierNameFedEx
	case strings.Contains(u, "UPS"):
		return "UPS"
	default:
		return "Freight"
	}
}
