package v2_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	v2 "github.com/otuschhoff/okuri/v2"
)

func TestCarrierListRates_ImportLookupBandsAndPerKgFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "list-rates.db")})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	if initErr := v2.InitSchema(ctx, h); initErr != nil {
		t.Fatalf("InitSchema: %v", initErr)
	}
	st := v2.NewStore(h)

	bundle := v2.CarrierListRateBundle{
		Zones: []v2.CarrierListZone{
			{Carrier: "UPS", OriginCountry: "DE", DestCountry: "FR", ServiceGroup: "standard", Zone: "3", SourceLabel: "UPS 2027 DE Guide", EffectiveDate: "2026-12-20"},
			{Carrier: "FedEx", OriginCountry: "DE", DestCountry: "FR", ServiceGroup: "export", Zone: "R", SourceLabel: "FedEx 2026 DE Guide", EffectiveDate: "2026-01-05"},
		},
		Rates: []v2.CarrierListRate{
			// UPS Standard Single Package (max_parcels=1) vs Multiple Package (min_parcels=2)
			{Carrier: "UPS", OriginCountry: "DE", ServiceCode: "UPS_STD_SINGLE", ServiceName: "UPS Standard", ServiceGroup: "standard", Zone: "3", MaxWeightKg: 5, MinParcels: 1, MaxParcels: 1, Price: 40.45, Currency: "EUR", TransitDays: 2, CustomsIncluded: true, SourceLabel: "UPS 2027 DE Guide"},
			{Carrier: "UPS", OriginCountry: "DE", ServiceCode: "UPS_STD_MULTI", ServiceName: "UPS Standard", ServiceGroup: "standard", Zone: "3", MaxWeightKg: 200, MinParcels: 2, Price: 439.35, Currency: "EUR", TransitDays: 2, CustomsIncluded: true, SourceLabel: "UPS 2027 DE Guide"},
			{Carrier: "UPS", OriginCountry: "DE", ServiceCode: "UPS_STD_MULTI", ServiceName: "UPS Standard", ServiceGroup: "standard", Zone: "3", MinWeightKg: 200.01, MaxWeightKg: 99999, MinParcels: 2, Price: 2.19, PerKg: true, MinPrice: 439.35, Currency: "EUR", TransitDays: 2, CustomsIncluded: true, SourceLabel: "UPS 2027 DE Guide"},
			// FedEx International Priority flat + per-kg > 68kg
			{Carrier: "FedEx", OriginCountry: "DE", ServiceCode: "IP", ServiceName: "FedEx International Priority", ServiceGroup: "export", Zone: "R", MaxWeightKg: 5, Price: 181.94, Currency: "EUR", TransitDays: 1, CustomsIncluded: true, SourceLabel: "FedEx 2026 DE Guide"},
			{Carrier: "FedEx", OriginCountry: "DE", ServiceCode: "IP", ServiceName: "FedEx International Priority", ServiceGroup: "export", Zone: "R", MinWeightKg: 100, MaxWeightKg: 299.99, Price: 3.81, PerKg: true, MinPrice: 695.02, Currency: "EUR", TransitDays: 1, CustomsIncluded: true, SourceLabel: "FedEx 2026 DE Guide"},
		},
	}

	zCnt, rCnt, err := st.ImportCarrierListRates(ctx, bundle)
	if err != nil || zCnt != 2 || rCnt != 5 {
		t.Fatalf("ImportCarrierListRates = (%d, %d, %v), want (2, 5, nil)", zCnt, rCnt, err)
	}

	// Re-importing must be idempotent (replacing existing carrier rows cleanly).
	if _, _, reErr := st.ImportCarrierListRates(ctx, bundle); reErr != nil {
		t.Fatalf("idempotent re-import failed: %v", reErr)
	}

	// 1. Single parcel 3.2 kg DE -> FR matches UPS Single Package (€40.45) and FedEx IP (€181.94).
	q1, err := st.LookupCarrierListRates(ctx, "DE", "FR", 3.2, 1)
	if err != nil || len(q1) != 2 {
		t.Fatalf("LookupCarrierListRates(3.2kg, 1pc) = (%+v, %v), want 2 quotes", q1, err)
	}
	if q1[0].Carrier != "FedEx" || *q1[0].EstimatedCost != 181.94 || q1[1].Carrier != "UPS" || *q1[1].EstimatedCost != 40.45 {
		t.Errorf("unexpected 3.2kg quotes: %+v", q1)
	}

	// 2. Multi-parcel 182.95 kg (11 cartons) DE -> FR matches UPS Multi 200kg band (€439.35) and FedEx per-kg (183 * 3.81 = €697.23).
	q2, err := st.LookupCarrierListRates(ctx, "DE", "FR", 182.95, 11)
	if err != nil || len(q2) != 2 {
		t.Fatalf("LookupCarrierListRates(182.95kg, 11pc) = (%+v, %v), want 2 quotes", q2, err)
	}
	if q2[0].Carrier != "FedEx" || *q2[0].EstimatedCost != 697.23 {
		t.Errorf("unexpected FedEx 182.95kg quote: %+v (want 697.23)", q2[0])
	}
	if q2[1].Carrier != "UPS" || *q2[1].EstimatedCost != 439.35 {
		t.Errorf("unexpected UPS 182.95kg quote: %+v (want 439.35)", q2[1])
	}

	// 3. When live FedEx rates arrive later, FilterAndPruneQuotes automatically supersedes published_list for FedEx!
	liveCost := 120.00
	combined := append([]carrierbridge.RateQuote{
		{Carrier: "FedEx", ServiceCode: "IP", ServiceName: "FedEx International Priority", Source: carrierbridge.QuoteSourceLiveAPI, EstimatedCost: &liveCost, Currency: "EUR", TransitDays: 1, CustomsIncluded: true, TrackingLevel: carrierbridge.TrackingLevelFull},
	}, q1...)
	vis, hid := carrierbridge.FilterAndPruneQuotes(combined, "DE", "FR", false, carrierbridge.RateFilterCriteria{RequireTracking: true})
	if len(vis) != 2 || vis[0].Source != carrierbridge.QuoteSourceLiveAPI || vis[1].Carrier != "UPS" || vis[1].Source != carrierbridge.QuoteSourcePublishedList {
		t.Errorf("expected live FedEx + list UPS visible, got vis=%+v hid=%+v", vis, hid)
	}
	if len(hid) != 1 || hid[0].Carrier != "FedEx" || hid[0].Source != carrierbridge.QuoteSourcePublishedList {
		t.Errorf("expected published_list FedEx superseded into hidden, got hid=%+v", hid)
	}
}
