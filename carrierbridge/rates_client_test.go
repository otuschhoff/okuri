package carrierbridge_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

	// Second call must hit the 15-minute TTL cache without re-calling DHL.
	quotes2, _ := rc.FetchLiveRates(context.Background(), req)
	if len(quotes2) != 1 || dhlCalls.Load() != 1 {
		t.Errorf("expected cache hit with dhlCalls=1, got quotes=%d dhlCalls=%d", len(quotes2), dhlCalls.Load())
	}
}

func TestRateClient_SingleflightCancellationIsolation(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		time.Sleep(40 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"products":[{"productName":"EXPRESS WORLDWIDE","productCode":"P","totalPrice":[{"currencyType":"BILLC","priceCurrency":"EUR","price":55.00}]}]}`))
	}))
	defer srv.Close()

	rc := carrierbridge.NewRateClient(map[string]config.CarrierProviderConfig{
		"dhl": {BaseURL: srv.URL, ClientID: "u", ClientSecret: "p", AccountNumber: "140000001"},
	})
	req := carrierbridge.LiveRateRequest{
		CompanyCode:     "319",
		Origin:          carrierbridge.RateAddress{CountryCode: "DE", PostalCode: "63225", CityName: "Langen"},
		Destination:     carrierbridge.RateAddress{CountryCode: "JP", PostalCode: "222-0033", CityName: "Yokohama"},
		Parcels:         []carrierbridge.ParcelDimensions{{LengthMM: 200, WidthMM: 150, HeightMM: 100, GrossWeightKg: 1.0}},
		CustomsRequired: true,
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	// Caller 0 cancels mid-flight — peers 1..9 MUST still receive valid quotes from the single shared call!
	wg.Go(func() {
		time.AfterFunc(5*time.Millisecond, cancel)
		_, _ = rc.FetchLiveRates(cancelCtx, req)
	})

	gotQuotes := make(chan int, 9)
	for range 9 {
		wg.Go(func() {
			qs, _ := rc.FetchLiveRates(context.Background(), req)
			gotQuotes <- len(qs)
		})
	}
	wg.Wait()
	close(gotQuotes)

	if calls.Load() != 1 {
		t.Fatalf("expected 1 coalesced upstream DHL call, got %d", calls.Load())
	}
	for n := range gotQuotes {
		if n != 1 {
			t.Errorf("peer goroutine got %d quotes, want 1 (caller cancellation must not poison peers)", n)
		}
	}
}

func TestRateClient_403CooldownStopsRepeatedOAuthAndRatesAndRecoversAfterTTL(t *testing.T) {
	t.Parallel()

	var oauthCalls, rateCalls atomic.Int32
	var allowRates atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token" {
			oauthCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok-1","expires_in":3600}`))
			return
		}
		rateCalls.Add(1)
		if !allowRates.Load() {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errors":[{"code":"FORBIDDEN.ERROR"}]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output":{"rateReplyDetails":[{"serviceType":"INTERNATIONAL_PRIORITY","serviceName":"FedEx International Priority","ratedShipmentDetails":[{"rateType":"ACCOUNT","totalNetCharge":72.40,"currency":"EUR"}]}]}}`))
	}))
	defer srv.Close()

	var mu sync.Mutex
	now := time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	rc := carrierbridge.NewRateClient(map[string]config.CarrierProviderConfig{
		"fedex": {BaseURL: srv.URL, ClientID: "fx-id", ClientSecret: "fx-sec", AccountNumber: "630000001"},
	}).WithClock(clock)

	req1 := carrierbridge.LiveRateRequest{
		CompanyCode: "319",
		Origin:      carrierbridge.RateAddress{CountryCode: "DE", PostalCode: "63225", CityName: "Langen"},
		Destination: carrierbridge.RateAddress{CountryCode: "US", PostalCode: "48178", CityName: "South Lyon"},
		Parcels:     []carrierbridge.ParcelDimensions{{GrossWeightKg: 1.0}},
	}
	req2 := req1
	req2.Destination = carrierbridge.RateAddress{CountryCode: "GB", PostalCode: "SW1A 1AA", CityName: "London"}

	// First shipment hits OAuth + /rates -> 403 triggers 30m cooldown.
	qs1, notes1 := rc.FetchLiveRates(context.Background(), req1)
	if len(qs1) != 0 || len(notes1) == 0 || oauthCalls.Load() != 1 || rateCalls.Load() != 1 {
		t.Fatalf("first call unexpected: qs=%d notes=%v oauth=%d rate=%d", len(qs1), notes1, oauthCalls.Load(), rateCalls.Load())
	}

	// Second DISTINCT shipment within 30m cooldown makes ZERO additional FedEx calls while returning the note.
	advance(5 * time.Minute)
	qs2, notes2 := rc.FetchLiveRates(context.Background(), req2)
	if len(qs2) != 0 || len(notes2) == 0 || oauthCalls.Load() != 1 || rateCalls.Load() != 1 {
		t.Fatalf("cooldown failed to suppress calls: oauth=%d rate=%d notes=%v", oauthCalls.Load(), rateCalls.Load(), notes2)
	}

	// After 31m cooldown elapses and scope is enabled, live FedEx rates succeed (and reuse cached OAuth token!).
	allowRates.Store(true)
	advance(26 * time.Minute)
	req3 := req1
	req3.Destination = carrierbridge.RateAddress{CountryCode: "JP", PostalCode: "222-0033", CityName: "Yokohama"}
	qs3, _ := rc.FetchLiveRates(context.Background(), req3)
	if len(qs3) != 1 || qs3[0].EstimatedCost == nil || *qs3[0].EstimatedCost != 72.40 {
		t.Fatalf("expected recovered FedEx live rate 72.40, got %+v", qs3)
	}
	if oauthCalls.Load() != 1 {
		t.Errorf("expected cached OAuth token reuse (oauthCalls=1), got %d", oauthCalls.Load())
	}
}

func TestRateClient_429RetryAfterAndDifferentialTTL(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	var mode atomic.Int32 // 0=429, 1=503, 2=200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		switch mode.Load() {
		case 0:
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"products":[{"productName":"EXPRESS WORLDWIDE","productCode":"P","totalPrice":[{"currencyType":"BILLC","priceCurrency":"EUR","price":42.00}]}]}`))
		}
	}))
	defer srv.Close()

	var mu sync.Mutex
	now := time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	rc := carrierbridge.NewRateClient(map[string]config.CarrierProviderConfig{
		"dhl": {BaseURL: srv.URL, ClientID: "u", ClientSecret: "p", AccountNumber: "140000001"},
	}).WithClock(clock)

	reqA := carrierbridge.LiveRateRequest{
		CompanyCode: "319",
		Origin:      carrierbridge.RateAddress{CountryCode: "DE", PostalCode: "63225", CityName: "Langen"},
		Destination: carrierbridge.RateAddress{CountryCode: "US", PostalCode: "10001", CityName: "New York"},
		Parcels:     []carrierbridge.ParcelDimensions{{GrossWeightKg: 1.0}},
	}
	reqB := reqA
	reqB.Destination.PostalCode = "94105"

	// 1. HTTP 429 with Retry-After: 120 pauses even distinct routes for 120s.
	_, notes := rc.FetchLiveRates(context.Background(), reqA)
	if calls.Load() != 1 || len(notes) == 0 || !strings.Contains(notes[0], "429") {
		t.Fatalf("expected 429 note, got calls=%d notes=%v", calls.Load(), notes)
	}
	advance(60 * time.Second)
	_, _ = rc.FetchLiveRates(context.Background(), reqB)
	if calls.Load() != 1 {
		t.Fatalf("expected 429 cooldown to block reqB at 60s, calls=%d", calls.Load())
	}

	// 2. After 120s cooldown, transient 503 uses short 45s negative TTL (so at +50s it retries and succeeds!).
	mode.Store(1)
	advance(65 * time.Second)
	reqC := reqA
	reqC.Destination.PostalCode = "60601"
	qs503, _ := rc.FetchLiveRates(context.Background(), reqC)
	if len(qs503) != 0 || calls.Load() != 2 {
		t.Fatalf("expected 503 probe (calls=2), got qs=%d calls=%d", len(qs503), calls.Load())
	}
	mode.Store(2)
	advance(50 * time.Second)
	qsOK, _ := rc.FetchLiveRates(context.Background(), reqC)
	if len(qsOK) != 1 || calls.Load() != 3 {
		t.Fatalf("expected short negative TTL expiry & recovery (calls=3), got qs=%d calls=%d", len(qsOK), calls.Load())
	}

	// 3. Valid quote stays cached for 15m (hit at +10m without extra call).
	advance(10 * time.Minute)
	qsCached, _ := rc.FetchLiveRates(context.Background(), reqC)
	if len(qsCached) != 1 || calls.Load() != 3 {
		t.Fatalf("expected 15m success TTL cache hit at +10m, got qs=%d calls=%d", len(qsCached), calls.Load())
	}
}

func TestRateClient_PerCarrierConcurrencyCap(t *testing.T) {
	t.Parallel()

	var current, peak atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		inFlight := current.Add(1)
		for {
			old := peak.Load()
			if inFlight <= old || peak.CompareAndSwap(old, inFlight) {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
		current.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"products":[{"productName":"EXPRESS","productCode":"P","totalPrice":[{"currencyType":"BILLC","priceCurrency":"EUR","price":30.00}]}]}`))
	}))
	defer srv.Close()

	rc := carrierbridge.NewRateClient(map[string]config.CarrierProviderConfig{
		"dhl": {BaseURL: srv.URL, ClientID: "u", ClientSecret: "p", AccountNumber: "140000001"},
	})

	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := carrierbridge.LiveRateRequest{
				CompanyCode: "319",
				Origin:      carrierbridge.RateAddress{CountryCode: "DE", PostalCode: "63225", CityName: "Langen"},
				Destination: carrierbridge.RateAddress{CountryCode: "US", PostalCode: fmt.Sprintf("100%02d", idx), CityName: "New York"},
				Parcels:     []carrierbridge.ParcelDimensions{{GrossWeightKg: 1.0}},
			}
			qs, _ := rc.FetchLiveRates(context.Background(), req)
			if len(qs) != 1 {
				t.Errorf("request %d got %d quotes, want 1", idx, len(qs))
			}
		}(i)
	}
	wg.Wait()

	if p := peak.Load(); p > 3 {
		t.Fatalf("peak concurrent DHL requests = %d, want <= 3", p)
	}
}

func TestRateClient_FedExPickupTypeFollowsRequirePickup(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth/token" {
			_, _ = w.Write([]byte(`{"access_token":"tok-pu","expires_in":3600}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"output":{"rateReplyDetails":[{"serviceType":"INTERNATIONAL_PRIORITY","serviceName":"FedEx International Priority","ratedShipmentDetails":[{"rateType":"ACCOUNT","totalNetCharge":55.00,"currency":"EUR"}]}]}}`))
	}))
	defer srv.Close()

	rc := carrierbridge.NewRateClient(map[string]config.CarrierProviderConfig{
		"fedex": {BaseURL: srv.URL, ClientID: "fx-id", ClientSecret: "fx-sec", AccountNumber: "630000001"},
	})
	baseReq := carrierbridge.LiveRateRequest{
		CompanyCode:   "319",
		Origin:        carrierbridge.RateAddress{CountryCode: "DE", PostalCode: "63225", CityName: "Langen"},
		Destination:   carrierbridge.RateAddress{CountryCode: "FR", PostalCode: "75008", CityName: "Paris"},
		Parcels:       []carrierbridge.ParcelDimensions{{GrossWeightKg: 1.0}},
		RequirePickup: true,
	}
	qsPU, _ := rc.FetchLiveRates(context.Background(), baseReq)
	if len(qsPU) != 1 || !qsPU[0].PickupIncluded {
		t.Fatalf("expected PickupIncluded=true quote, got %+v", qsPU)
	}

	dropReq := baseReq
	dropReq.RequirePickup = false
	qsDrop, _ := rc.FetchLiveRates(context.Background(), dropReq)
	if len(qsDrop) != 1 || qsDrop[0].PickupIncluded {
		t.Fatalf("expected PickupIncluded=false quote on drop-off request, got %+v", qsDrop)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || !strings.Contains(bodies[0], `"USE_SCHEDULED_PICKUP"`) || !strings.Contains(bodies[1], `"DROPOFF_AT_FEDEX_LOCATION"`) {
		t.Fatalf("unexpected FedEx pickupType payloads: %+v", bodies)
	}
}
