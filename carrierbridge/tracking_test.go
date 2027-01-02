package carrierbridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
)

func TestTrackingClientDHLFedExUPS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/shipments/1366852745/tracking":
			_, _ = w.Write([]byte(`{"shipments":[{"events":[{"date":"2026-12-07","time":"14:13:08","typeCode":"PU","description":"Shipment picked up","serviceArea":[{"code":"MUC","description":"Munich-DE"}]}]}]}`))
		case r.URL.Path == "/wsbexpress/TrackingRequest":
			_, _ = w.Write([]byte(`{"trackShipmentRequestResponse":{"trackingResponse":{"TrackingResponse":{"AWBInfo":{"ArrayOfAWBInfoItem":[{"ShipmentInfo":{"ShipmentEvent":{"ArrayOfShipmentEventItem":[{"Date":"2026-12-22","Time":"14:10:00","ServiceEvent":{"EventCode":"OK","Description":"Delivered"},"ServiceArea":{"ServiceAreaCode":"FRA","Description":"Frankfurt - Germany"}}]}}}]}}}}}`))
		case strings.HasPrefix(r.URL.Path, "/track/shipments"):
			_, _ = w.Write([]byte(`{"shipments":[{"events":[{"timestamp":"2026-12-22T14:10:00Z","statusCode":"delivered","description":"Delivered - Signed for by Receiver","location":{"address":{"addressLocality":"Yokohama","countryCode":"JP"}}}]}]}`))
		case strings.HasSuffix(r.URL.Path, "/oauth/token"):
			_, _ = w.Write([]byte(`{"access_token":"tok-123"}`))
		case r.URL.Path == "/track/v1/trackingnumbers":
			_, _ = w.Write([]byte(`{"output":{"completeTrackResults":[{"trackResults":[{"scanEvents":[{"date":"2026-12-15T18:00:00Z","eventType":"DL","eventDescription":"Delivered","scanLocation":{"city":"Munich","countryCode":"DE"}}]}]}]}}`))
		case strings.HasPrefix(r.URL.Path, "/api/track/v1/details/"):
			_, _ = w.Write([]byte(`{"trackResponse":{"shipment":[{"package":[{"activity":[{"date":"20260714","time":"101500","location":{"address":{"city":"London","countryCode":"GB"}},"status":{"code":"D","description":"Delivered"}}]}]}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	tc := NewTrackingClient(map[string]config.CarrierProviderConfig{
		"dhl":   {BaseURL: srv.URL, APIKey: "dhl-key"},
		"fedex": {BaseURL: srv.URL, ClientID: "fx-id", ClientSecret: "fx-sec"},
		"ups":   {BaseURL: srv.URL, ClientID: "ups-id", ClientSecret: "ups-sec"},
	})
	tc.httpClient = srv.Client()

	ctx := context.Background()

	dhlEvents, err := tc.FetchEvents(ctx, "DHL", "7127086735")
	if err != nil || len(dhlEvents) != 1 || dhlEvents[0].Location != "Yokohama, JP" {
		t.Fatalf("unexpected DHL events: %+v err=%v", dhlEvents, err)
	}

	fdxEvents, err := tc.FetchEvents(ctx, "FedEx", "386788142629")
	if err != nil || len(fdxEvents) != 1 || fdxEvents[0].Location != "Munich, DE" {
		t.Fatalf("unexpected FedEx events: %+v err=%v", fdxEvents, err)
	}

	upsEvents, err := tc.FetchEvents(ctx, "UPS", "1Z999AA10123456784")
	if err != nil || len(upsEvents) != 1 || upsEvents[0].EventTime != "2026-07-14T10:15:00Z" || upsEvents[0].Location != "London, GB" {
		t.Fatalf("unexpected UPS events: %+v err=%v", upsEvents, err)
	}

	myDHLTC := NewTrackingClient(map[string]config.CarrierProviderConfig{
		"dhl": {BaseURL: srv.URL, ClientID: "site-id", ClientSecret: "site-pass"},
	})
	myDHLTC.httpClient = srv.Client()
	myDHLEvents, err := myDHLTC.FetchEvents(ctx, "DHL", "1366852745")
	if err != nil || len(myDHLEvents) != 1 || myDHLEvents[0].StatusCode != "PU" || myDHLEvents[0].Location != "Munich-DE" {
		t.Fatalf("unexpected MyDHL Express events: %+v err=%v", myDHLEvents, err)
	}

	wsbTC := NewTrackingClient(map[string]config.CarrierProviderConfig{
		"dhl": {BaseURL: srv.URL + "/wsbexpress", ClientID: "site-id", ClientSecret: "site-pass"},
	})
	wsbTC.httpClient = srv.Client()
	wsbEvents, err := wsbTC.FetchEvents(ctx, "DHL", "7127086735")
	if err != nil || len(wsbEvents) != 1 || wsbEvents[0].StatusCode != "OK" || wsbEvents[0].Location != "Frankfurt - Germany" {
		t.Fatalf("unexpected DHL WSBExpress events: %+v err=%v", wsbEvents, err)
	}
}

func TestTrackingClient_OAuthTokenReuseAndSingleflightCoalescing(t *testing.T) {
	t.Parallel()

	var oauthCalls, trackCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/oauth/token") {
			oauthCalls.Add(1)
			_, _ = w.Write([]byte(`{"access_token":"tok-reused","expires_in":3600}`))
			return
		}
		trackCalls.Add(1)
		time.Sleep(20 * time.Millisecond)
		_, _ = w.Write([]byte(`{"output":{"completeTrackResults":[{"trackResults":[{"scanEvents":[{"date":"2026-12-15T18:00:00Z","eventType":"DL","eventDescription":"Delivered","scanLocation":{"city":"Munich","countryCode":"DE"}}]}]}]}}`))
	}))
	defer srv.Close()

	tc := NewTrackingClient(map[string]config.CarrierProviderConfig{
		"fedex": {BaseURL: srv.URL, ClientID: "fx-id", ClientSecret: "fx-sec"},
	})
	tc.httpClient = srv.Client()
	tc.tokens.httpClient = srv.Client()

	// 1. 8 concurrent FetchEvents calls for the SAME tracking ID coalesce into 1 tracking call + 1 OAuth call.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			evs, err := tc.FetchEvents(context.Background(), "FedEx", "386788142629")
			if err != nil || len(evs) != 1 {
				t.Errorf("concurrent FetchEvents failed: %+v err=%v", evs, err)
			}
		})
	}
	wg.Wait()
	if trackCalls.Load() != 1 || oauthCalls.Load() != 1 {
		t.Fatalf("expected 1 track call + 1 oauth call, got track=%d oauth=%d", trackCalls.Load(), oauthCalls.Load())
	}

	// 2. Different tracking IDs reuse the cached OAuth token (oauthCalls stays 1!).
	if _, err := tc.FetchEvents(context.Background(), "FedEx", "386788142630"); err != nil {
		t.Fatalf("second tracking ID failed: %v", err)
	}
	if oauthCalls.Load() != 1 || trackCalls.Load() != 2 {
		t.Fatalf("expected OAuth reuse (oauth=1, track=2), got oauth=%d track=%d", oauthCalls.Load(), trackCalls.Load())
	}
}
