package carrierbridge

import (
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
	HistoricalCount int      `json:"historical_count,omitempty"`
	Recommended     bool     `json:"recommended"`
	Reason          string   `json:"reason,omitempty"`
}

// ShipmentRatesResponse is returned by GET /api/consignments/{id}/rates.
type ShipmentRatesResponse struct {
	ConsignmentID      int           `json:"consignment_id"`
	ConsignmentNumber  int           `json:"consignment_number"`
	DestinationCountry string        `json:"destination_country"`
	DestinationZip     string        `json:"destination_zip,omitempty"`
	Incoterm           string        `json:"incoterm,omitempty"`
	CustomsRequired    bool          `json:"customs_required"`
	Weight             WeightSummary `json:"weight"`
	Quotes             []RateQuote   `json:"quotes"`
	Notes              []string      `json:"notes,omitempty"`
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

const (
	rankLiveAPI    = 0
	rankStaticZone = 1
	rankHistorical = 2
	rankFallback   = 3
)

func sourceRank(src string) int {
	switch src {
	case QuoteSourceLiveAPI:
		return rankLiveAPI
	case QuoteSourceStaticZone:
		return rankStaticZone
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
