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

func TestFilterAndPruneQuotes_ParetoSpecialtyCriteriaAndLaneSanity(t *testing.T) {
	t.Parallel()

	p := func(v float64) *float64 { return &v }
	raw := []carrierbridge.RateQuote{
		{Carrier: "DHL", ServiceCode: "W", ServiceName: "ECONOMY SELECT", Source: carrierbridge.QuoteSourceLiveAPI, EstimatedCost: p(620.45), Currency: "EUR", TransitDays: 2, CustomsIncluded: true, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		{Carrier: "DHL", ServiceCode: "U", ServiceName: "Express EU", Source: carrierbridge.QuoteSourceLiveAPI, EstimatedCost: p(1192.98), Currency: "EUR", TransitDays: 1, CustomsIncluded: true, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		{Carrier: "DHL", ServiceCode: "T", ServiceName: "EXPRESS 12:00", Source: carrierbridge.QuoteSourceLiveAPI, EstimatedCost: p(1250.00), Currency: "EUR", TransitDays: 1, TimeDefinite: "12:00", CustomsIncluded: true, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		// Strictly dominated live quote: same day (1d), no time-definite, more expensive than Express EU.
		{Carrier: "DHL", ServiceCode: "X", ServiceName: "EXPRESS PREMIUM DUPLICATE", Source: carrierbridge.QuoteSourceLiveAPI, EstimatedCost: p(1500.00), Currency: "EUR", TransitDays: 1, CustomsIncluded: true, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		// Specialty medical service -> pruned.
		{Carrier: "DHL", ServiceCode: "Q", ServiceName: "MEDICAL EXPRESS", Source: carrierbridge.QuoteSourceLiveAPI, EstimatedCost: p(2965.50), Currency: "EUR", TransitDays: 1, CustomsIncluded: true, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		// Drop-off-only service -> pruned when RequirePickup=true!
		{Carrier: "UPS", ServiceCode: "AP", ServiceName: "UPS Access Point Drop-Off", Source: carrierbridge.QuoteSourcePublishedList, EstimatedCost: p(35.00), Currency: "EUR", TransitDays: 2, CustomsIncluded: true, PickupIncluded: false, TrackingLevel: carrierbridge.TrackingLevelFull},
		// Historical DHL row -> superseded because live DHL rates exist.
		{Carrier: "DHL", ServiceName: "DHL Standard", Source: carrierbridge.QuoteSourceHistorical, HistoricalCount: 15, TransitDays: 2, CustomsIncluded: true, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		// Historical FedEx row (no live FedEx rates) -> kept!
		{Carrier: "FedEx", ServiceName: "Priority Domestic / International Priority", Source: carrierbridge.QuoteSourceHistorical, HistoricalCount: 18, TransitDays: 2, CustomsIncluded: true, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		// Domestic-only FedEx label on DE -> FR international lane -> pruned!
		{Carrier: "FedEx", ServiceName: "Domestic Express", Source: carrierbridge.QuoteSourceHistorical, HistoricalCount: 5, TransitDays: 1, CustomsIncluded: true, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		// Non-EU worldwide label on DE -> FR intra-EU lane -> pruned!
		{Carrier: "UPS", ServiceName: "Express Worldwide", Source: carrierbridge.QuoteSourceHistorical, HistoricalCount: 4, TransitDays: 2, CustomsIncluded: true, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		// Untracked option -> pruned when RequireTracking=true!
		{Carrier: "Post", ServiceName: "Standard Letter", Source: carrierbridge.QuoteSourceStaticZone, EstimatedCost: p(12.00), Currency: "EUR", TransitDays: 4, CustomsIncluded: false, PickupIncluded: true, TrackingLevel: carrierbridge.TrackingLevelNone},
	}

	// Default criteria on DE -> FR (intra-EU, sender pickup required, tracking required, any delivery duration).
	vis, hid := carrierbridge.FilterAndPruneQuotes(raw, "DE", "FR", false, carrierbridge.RateFilterCriteria{
		CustomsMode:     "auto",
		RequireTracking: true,
		RequirePickup:   true,
	})
	// Visible must be: ECONOMY SELECT (€620.45), Express EU (€1192.98), EXPRESS 12:00 (€1250, time-definite!), FedEx Priority (historical).
	if len(vis) != 4 {
		t.Fatalf("len(visible) = %d, want 4; visible=%+v hidden=%+v", len(vis), vis, hid)
	}
	if !vis[0].Recommended || vis[0].ServiceName != "ECONOMY SELECT" {
		t.Errorf("top recommendation = %+v, want ECONOMY SELECT", vis[0])
	}
	if vis[1].ServiceName != "Express EU" || vis[2].ServiceName != "EXPRESS 12:00" || vis[3].Carrier != "FedEx" {
		t.Errorf("unexpected visible order: %+v", vis)
	}
	if len(hid) != 7 {
		t.Errorf("len(hidden) = %d, want 7; hidden=%+v", len(hid), hid)
	}

	// Tightening MaxDeliveryDays=1 must filter out 2-day ECONOMY SELECT & 2-day FedEx, promoting Express EU to Recommended!
	vis1d, _ := carrierbridge.FilterAndPruneQuotes(raw, "DE", "FR", false, carrierbridge.RateFilterCriteria{
		MaxDeliveryDays: 1,
		CustomsMode:     "auto",
		RequireTracking: true,
		RequirePickup:   true,
	})
	if len(vis1d) != 2 || !vis1d[0].Recommended || vis1d[0].ServiceName != "Express EU" {
		t.Fatalf("MaxDeliveryDays=1 visible = %+v, want [Express EU (recommended), EXPRESS 12:00]", vis1d)
	}

	// Physical parcel limit check: a 75 kg single piece must prune FedEx non-freight parcel & UPS parcel while keeping FedEx Freight!
	heavyPiece := carrierbridge.ParcelDimensions{LengthMM: 800, WidthMM: 600, HeightMM: 600, GrossWeightKg: 75.0}
	heavyQuotes := []carrierbridge.RateQuote{
		{Carrier: "FedEx", ServiceCode: "IP", ServiceName: "FedEx International Priority", Source: carrierbridge.QuoteSourcePublishedList, EstimatedCost: p(400), Currency: "EUR", TransitDays: 1, CustomsIncluded: true, PickupIncluded: true, IsFreight: false, TrackingLevel: carrierbridge.TrackingLevelFull},
		{Carrier: "FedEx", ServiceCode: "IPF", ServiceName: "FedEx International Priority Freight", Source: carrierbridge.QuoteSourcePublishedList, EstimatedCost: p(520), Currency: "EUR", TransitDays: 2, CustomsIncluded: true, PickupIncluded: true, IsFreight: true, TrackingLevel: carrierbridge.TrackingLevelFull},
		{Carrier: "UPS", ServiceCode: "STD", ServiceName: "UPS Standard", Source: carrierbridge.QuoteSourcePublishedList, EstimatedCost: p(350), Currency: "EUR", TransitDays: 2, CustomsIncluded: true, PickupIncluded: true, IsFreight: false, TrackingLevel: carrierbridge.TrackingLevelFull},
	}
	hVis, hHid := carrierbridge.FilterAndPruneQuotes(heavyQuotes, "DE", "FR", false, carrierbridge.RateFilterCriteria{RequireTracking: true, RequirePickup: true}, heavyPiece)
	if len(hVis) != 1 || hVis[0].ServiceCode != "IPF" || len(hHid) != 2 {
		t.Fatalf("75 kg piece pruning: vis=%+v hid=%+v, want only FedEx IPF Freight visible", hVis, hHid)
	}
}

func TestIsEUCustomsTerritory(t *testing.T) {
	t.Parallel()

	cases := []struct {
		iso2 string
		zip  string
		want bool
	}{
		// Standard EU member states
		{"DE", "82061", true},
		{"FR", "75001", true},
		{"IT", "20121", true},
		{"ES", "28001", true},
		// Non-EU territories INSIDE EU customs territory (UCC Art. 4 / Windsor Framework)
		{"MC", "98000", true},
		{"GP", "97100", true},
		{"XI", "BT1 5GS", true},
		{"GB", "BT1 5GS", true},
		// EU member state territories EXCLUDED from EU customs territory (UCC Art. 4)
		{"DE", "27498", false},    // Heligoland
		{"DE", "DE-78266", false}, // Büsingen am Hochrhein
		{"IT", "23041", false},    // Livigno
		{"IT", "22060", false},    // Campione d'Italia
		{"ES", "51001", false},    // Ceuta
		{"ES", "52002", false},    // Melilla
		{"FO", "", false},         // Faroe Islands (DK)
		{"GL", "", false},         // Greenland (DK)
		{"AW", "", false},         // Aruba (NL)
		{"PF", "", false},         // French Polynesia (FR)
		// Non-EU countries outside EU customs territory
		{"GB", "SW1A 1AA", false},
		{"CH", "8001", false},
		{"NO", "0150", false},
		{"TR", "34000", false},
		{"US", "10001", false},
		{"JP", "100-0001", false},
	}

	for _, tc := range cases {
		if got := carrierbridge.IsEUCustomsTerritory(tc.iso2, tc.zip); got != tc.want {
			t.Errorf("IsEUCustomsTerritory(%q, %q) = %v, want %v", tc.iso2, tc.zip, got, tc.want)
		}
	}
}
