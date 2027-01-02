package carrierbridge_test

import (
	"testing"

	"github.com/otuschhoff/okuri/carrierbridge"
)

func TestComputeWeightSummary_ActualVsVolumetricPerParcel(t *testing.T) {
	t.Parallel()

	// Parcel 1: 450 x 440 x 420 mm = 83,160 cm³ / 5000 = 16.632 kg volumetric vs 1.2 kg actual -> billed 16.632 kg.
	// Parcel 2: 210 x 140 x 40 mm = 1,176 cm³ / 5000 = 0.2352 kg volumetric vs 2.5 kg actual -> billed 2.5 kg.
	sum := carrierbridge.ComputeWeightSummary([]carrierbridge.ParcelDimensions{
		{LengthMM: 450, WidthMM: 440, HeightMM: 420, GrossWeightKg: 1.2},
		{LengthMM: 210, WidthMM: 140, HeightMM: 40, GrossWeightKg: 2.5},
	}, 0)

	if sum.ParcelCount != 2 {
		t.Fatalf("ParcelCount = %d, want 2", sum.ParcelCount)
	}
	if sum.ActualWeightKg != 3.7 {
		t.Errorf("ActualWeightKg = %v, want 3.7", sum.ActualWeightKg)
	}
	if sum.VolumetricWeightKg != 16.867 {
		t.Errorf("VolumetricWeightKg = %v, want 16.867", sum.VolumetricWeightKg)
	}
	// Per-parcel max: 16.632 + 2.5 = 19.132 kg (greater than max(3.7, 16.867)!)
	if sum.BillableWeightKg != 19.132 {
		t.Errorf("BillableWeightKg = %v, want 19.132 (sum of per-parcel max)", sum.BillableWeightKg)
	}
	if !sum.DimensionalApplied {
		t.Errorf("expected DimensionalApplied = true")
	}

	// Heavy compact parcel: actual exceeds volumetric -> DimensionalApplied must be false.
	dense := carrierbridge.ComputeWeightSummary([]carrierbridge.ParcelDimensions{
		{LengthMM: 200, WidthMM: 200, HeightMM: 100, GrossWeightKg: 5.0},
	}, 5000)
	if dense.BillableWeightKg != 5.0 || dense.DimensionalApplied {
		t.Errorf("dense parcel = %+v, want billable=5.0 dimensional=false", dense)
	}
}

func TestIsEUCountry(t *testing.T) {
	t.Parallel()

	for _, eu := range []string{"DE", "fr", "NL", "AT", "PL", "SE"} {
		if !carrierbridge.IsEUCountry(eu) {
			t.Errorf("IsEUCountry(%q) = false, want true", eu)
		}
	}
	for _, nonEU := range []string{"US", "JP", "GB", "CH", "CN", "KR", ""} {
		if carrierbridge.IsEUCountry(nonEU) {
			t.Errorf("IsEUCountry(%q) = true, want false", nonEU)
		}
	}
}

func TestRankQuotes_PrecedenceAndTieBreaking(t *testing.T) {
	t.Parallel()

	c1, c2 := 24.50, 18.00
	ranked := carrierbridge.RankQuotes([]carrierbridge.RateQuote{
		{Carrier: "DHL", ServiceName: "DHL Standard", Source: carrierbridge.QuoteSourceHistorical, HistoricalCount: 120},
		{Carrier: "FedEx", ServiceName: "Priority", Source: carrierbridge.QuoteSourceLiveAPI, EstimatedCost: &c1},
		{Carrier: "DHL", ServiceName: "Express Worldwide", Source: carrierbridge.QuoteSourceLiveAPI, EstimatedCost: &c2},
		{Carrier: "UPS", ServiceName: "Standard", Source: carrierbridge.QuoteSourceStaticZone, EstimatedCost: &c1},
	})

	if len(ranked) != 4 {
		t.Fatalf("len(ranked) = %d, want 4", len(ranked))
	}
	if !ranked[0].Recommended || ranked[0].ServiceName != "Express Worldwide" {
		t.Errorf("top recommendation = %+v, want cheapest live_api Express Worldwide", ranked[0])
	}
	for i := 1; i < len(ranked); i++ {
		if ranked[i].Recommended {
			t.Errorf("only top quote should have Recommended=true, index %d had true", i)
		}
	}
	if ranked[2].Source != carrierbridge.QuoteSourceStaticZone || ranked[3].Source != carrierbridge.QuoteSourceHistorical {
		t.Errorf("unexpected source ordering: %+v", ranked)
	}
}
