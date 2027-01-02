package carrierbridge_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/config"
)

func TestRateClient_DHLLiveQuotesCacheAndFedEx403Note(t *testing.T) {
	t.Setenv("TEST_DHL_ACCT_319", "140000001")
	t.Setenv("TEST_FEDEX_ACCT_319", "630000001")

	var dhlCalls atomic.Int32
	dhlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rates" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		dhlCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"products":[{"productName":"EXPRESS WORLDWIDE","productCode":"P","totalPrice":[{"currencyType":"BILLC","priceCurrency":"EUR","price":66.88}],"deliveryCapabilities":{"estimatedDeliveryDateAndTime":"2027-01-07T23:59:00","totalTransitDays":3}}]}`))
	}))
	defer dhlSrv.Close()

	fedexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok-123"}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"errors":[{"code":"FORBIDDEN.ERROR"}]}`))
	}))
	defer fedexSrv.Close()

	rc := carrierbridge.NewRateClient(map[string]config.CarrierProviderConfig{
		"dhl": {
			BaseURL:      dhlSrv.URL,
			ClientID:     "dhl-user",
			ClientSecret: "dhl-pass",
			CompanyAccounts: map[string]string{
				"319": "env:TEST_DHL_ACCT_319",
			},
		},
		"fedex": {
			BaseURL:      fedexSrv.URL,
			ClientID:     "fed-id",
			ClientSecret: "fed-sec",
			CompanyAccounts: map[string]string{
				"319": "env:TEST_FEDEX_ACCT_319",
			},
		},
	})

	req := carrierbridge.LiveRateRequest{
		CompanyCode:     "319",
		Origin:          carrierbridge.RateAddress{CountryCode: "DE", PostalCode: "63225", CityName: "Langen"},
		Destination:     carrierbridge.RateAddress{CountryCode: "US", PostalCode: "48178", CityName: "South Lyon"},
		Parcels:         []carrierbridge.ParcelDimensions{{LengthMM: 210, WidthMM: 140, HeightMM: 40, GrossWeightKg: 1.2}},
		CustomsRequired: true,
		ShipDate:        time.Date(2027, time.January, 4, 10, 0, 0, 0, time.UTC),
	}

	quotes, notes := rc.FetchLiveRates(context.Background(), req)
	if len(quotes) != 1 {
		t.Fatalf("len(quotes) = %d, want 1 (quotes=%+v, notes=%+v)", len(quotes), quotes, notes)
	}
	if quotes[0].Carrier != "DHL" || quotes[0].Source != carrierbridge.QuoteSourceLiveAPI || quotes[0].EstimatedCost == nil || *quotes[0].EstimatedCost != 66.88 || quotes[0].Currency != "EUR" {
		t.Errorf("unexpected DHL quote: %+v", quotes[0])
	}
	if len(notes) == 0 || !strings.Contains(notes[0], "FedEx") {
		t.Errorf("expected helpful FedEx scope note, got %+v", notes)
	}

	// Second call must hit the 5-minute TTL cache without re-calling DHL.
	quotes2, _ := rc.FetchLiveRates(context.Background(), req)
	if len(quotes2) != 1 || dhlCalls.Load() != 1 {
		t.Errorf("expected cache hit with dhlCalls=1, got quotes=%d dhlCalls=%d", len(quotes2), dhlCalls.Load())
	}
}
