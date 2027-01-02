package carrierbridge

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	// Official European parcel service hard limits (converted to cm / kg).
	// Shipments with any single piece exceeding these limits require Freight/Pallet services.
	fedexMaxPieceWeightKg   = 68.0
	fedexMaxLongestCM       = 274.0
	fedexMaxLengthGirthCM   = 330.0
	fedexAddHandleLongestCM = 121.0
	fedexAddHandleSecondCM  = 76.0
	fedexAddHandleGirthCM   = 266.0
	fedexAddHandleWeightKg  = 31.5

	upsMaxPieceWeightKg   = 70.0
	upsMaxLongestCM       = 274.0
	upsMaxLengthGirthCM   = 400.0
	upsLargePkgGirthCM    = 300.0
	upsAddHandleLongestCM = 100.0
	upsAddHandleSecondCM  = 76.0
	upsAddHandleWeightKg  = 25.0

	dhlMaxPieceWeightKg   = 70.0
	dhlMaxLongestCM       = 300.0
	dhlOversizeLongestCM  = 120.0
	dhlOversizeSecondCM   = 80.0
	dhlHeavyPieceWeightKg = 31.5

	girthMultiplier = 2.0
	dimRoundScale   = 10.0
)

// ParcelProfile summarizes the largest physical piece dimensions (orientation-agnostic,
// sorted longest >= middle >= shortest in cm) and heaviest single piece weight (kg)
// across all handling units in a shipment.
type ParcelProfile struct {
	MaxPieceWeightKg   float64
	MaxLongestCM       float64
	MaxSecondLongestCM float64
	MaxLengthGirthCM   float64
}

// AnalyzeParcels inspects all parcels in orientation-agnostic descending dimension order
// (longest >= middle >= shortest) and computes Length + Girth (L + 2*W + 2*H) per piece.
func AnalyzeParcels(parcels []ParcelDimensions) ParcelProfile {
	var prof ParcelProfile
	for _, p := range parcels {
		if p.GrossWeightKg > prof.MaxPieceWeightKg {
			prof.MaxPieceWeightKg = p.GrossWeightKg
		}
		if p.LengthMM <= 0 || p.WidthMM <= 0 || p.HeightMM <= 0 {
			continue
		}
		dims := []float64{p.LengthMM / mmPerCM, p.WidthMM / mmPerCM, p.HeightMM / mmPerCM}
		sort.Float64s(dims) // dims[2]=longest, dims[1]=middle, dims[0]=shortest
		longest, middle, shortest := dims[2], dims[1], dims[0]
		girth := longest + girthMultiplier*middle + girthMultiplier*shortest
		if longest > prof.MaxLongestCM {
			prof.MaxLongestCM = math.Round(longest*dimRoundScale) / dimRoundScale
		}
		if middle > prof.MaxSecondLongestCM {
			prof.MaxSecondLongestCM = math.Round(middle*dimRoundScale) / dimRoundScale
		}
		if girth > prof.MaxLengthGirthCM {
			prof.MaxLengthGirthCM = math.Round(girth*dimRoundScale) / dimRoundScale
		}
	}
	return prof
}

// CheckParcelEligibility evaluates whether all parcels satisfy carrier's published
// physical weight and dimension limits for a given service.
//
// Returns:
//   - ineligibleReason: non-empty if any single parcel exceeds the hard parcel limit
//     for non-freight services (causing FilterAndPruneQuotes to hide the option).
//   - warnings: non-fatal surcharge notices (Additional Handling, Heavy Piece, Oversize,
//     Large Package) when parcels are shippable but incur carrier surcharges on top of
//     published list tariffs.
func CheckParcelEligibility(carrier string, isFreight bool, parcels []ParcelDimensions) (string, []string) {
	if len(parcels) == 0 {
		return "", nil
	}
	prof := AnalyzeParcels(parcels)
	c := strings.ToUpper(strings.TrimSpace(carrier))

	switch {
	case strings.Contains(c, "FEDEX") || strings.Contains(c, "FDX"):
		return checkFedExParcelLimits(prof, isFreight)
	case strings.Contains(c, "UPS"):
		return checkUPSParcelLimits(prof, isFreight)
	case strings.Contains(c, "DHL"):
		return checkDHLParcelLimits(prof, isFreight)
	default:
		return "", nil
	}
}

func checkFedExParcelLimits(prof ParcelProfile, isFreight bool) (string, []string) {
	if !isFreight {
		if prof.MaxPieceWeightKg > fedexMaxPieceWeightKg {
			return fmt.Sprintf("Piece weight %.1f kg exceeds FedEx parcel max (%.0f kg — Freight required)", prof.MaxPieceWeightKg, fedexMaxPieceWeightKg), nil
		}
		if prof.MaxLongestCM > fedexMaxLongestCM {
			return fmt.Sprintf("Longest side %.0f cm exceeds FedEx parcel max (%.0f cm — Freight required)", prof.MaxLongestCM, fedexMaxLongestCM), nil
		}
		if prof.MaxLengthGirthCM > fedexMaxLengthGirthCM {
			return fmt.Sprintf("Length+girth %.0f cm exceeds FedEx parcel max (%.0f cm — Freight required)", prof.MaxLengthGirthCM, fedexMaxLengthGirthCM), nil
		}
	}
	var warns []string
	if prof.MaxPieceWeightKg > fedexAddHandleWeightKg {
		warns = append(warns, fmt.Sprintf("Heavy piece (%.1f kg > %.1f kg): FedEx Additional Handling surcharge applies", prof.MaxPieceWeightKg, fedexAddHandleWeightKg))
	}
	if prof.MaxLongestCM > fedexAddHandleLongestCM || prof.MaxSecondLongestCM > fedexAddHandleSecondCM || prof.MaxLengthGirthCM > fedexAddHandleGirthCM {
		warns = append(warns, "Oversize dimensions: FedEx Additional Handling / Oversize surcharge applies")
	}
	return "", warns
}

func checkUPSParcelLimits(prof ParcelProfile, isFreight bool) (string, []string) {
	if !isFreight {
		if prof.MaxPieceWeightKg > upsMaxPieceWeightKg {
			return fmt.Sprintf("Piece weight %.1f kg exceeds UPS parcel max (%.0f kg — Freight required)", prof.MaxPieceWeightKg, upsMaxPieceWeightKg), nil
		}
		if prof.MaxLongestCM > upsMaxLongestCM {
			return fmt.Sprintf("Longest side %.0f cm exceeds UPS parcel max (%.0f cm — Freight required)", prof.MaxLongestCM, upsMaxLongestCM), nil
		}
		if prof.MaxLengthGirthCM > upsMaxLengthGirthCM {
			return fmt.Sprintf("Length+girth %.0f cm exceeds UPS parcel max (%.0f cm — Freight required)", prof.MaxLengthGirthCM, upsMaxLengthGirthCM), nil
		}
	}
	var warns []string
	if prof.MaxPieceWeightKg > upsAddHandleWeightKg {
		warns = append(warns, fmt.Sprintf("Heavy piece (%.1f kg > %.0f kg): UPS Additional Handling surcharge applies", prof.MaxPieceWeightKg, upsAddHandleWeightKg))
	}
	if prof.MaxLengthGirthCM > upsLargePkgGirthCM {
		warns = append(warns, fmt.Sprintf("Large package (L+girth %.0f cm > %.0f cm): UPS Large Package surcharge applies", prof.MaxLengthGirthCM, upsLargePkgGirthCM))
	} else if prof.MaxLongestCM > upsAddHandleLongestCM || prof.MaxSecondLongestCM > upsAddHandleSecondCM {
		warns = append(warns, "Oversize dimensions: UPS Additional Handling surcharge applies")
	}
	return "", warns
}

func checkDHLParcelLimits(prof ParcelProfile, isFreight bool) (string, []string) {
	if !isFreight {
		if prof.MaxPieceWeightKg > dhlMaxPieceWeightKg {
			return fmt.Sprintf("Piece weight %.1f kg exceeds DHL Express parcel max (%.0f kg — Freight required)", prof.MaxPieceWeightKg, dhlMaxPieceWeightKg), nil
		}
		if prof.MaxLongestCM > dhlMaxLongestCM {
			return fmt.Sprintf("Longest side %.0f cm exceeds DHL Express max (%.0f cm — Freight required)", prof.MaxLongestCM, dhlMaxLongestCM), nil
		}
	}
	var warns []string
	if prof.MaxPieceWeightKg > dhlHeavyPieceWeightKg {
		warns = append(warns, fmt.Sprintf("Heavy piece (%.1f kg > %.1f kg): DHL Overweight Piece surcharge applies", prof.MaxPieceWeightKg, dhlHeavyPieceWeightKg))
	}
	if prof.MaxLongestCM > dhlOversizeLongestCM || prof.MaxSecondLongestCM > dhlOversizeSecondCM {
		warns = append(warns, "Oversize piece (>120 cm or >80 cm): DHL Oversize Piece surcharge applies")
	}
	return "", warns
}
