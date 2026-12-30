package carrierbridge_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/domain"
)

func newMockCarrierServer(
	t *testing.T,
	samplePDF string,
	tokenCalls *atomic.Int32,
	forceRateLimit *atomic.Bool,
	rejectFirstToken *atomic.Bool,
) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth/token" {
			n := tokenCalls.Add(1)
			time.Sleep(10 * time.Millisecond)
			tok := "tok-live"
			if rejectFirstToken.Load() && n == 1 {
				tok = "tok-stale"
			}
			writeTestJSON(t, w, map[string]any{"access_token": tok, "expires_in": 3600})
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok-live" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if forceRateLimit.Load() {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}

		switch {
		case r.URL.Path == "/orders" && r.Method == http.MethodPost:
			writeTestJSON(t, w, map[string]string{"shipmentNo": "DHL-REST-1", "labelB64": samplePDF, "status": "ok"})
		case r.URL.Path == "/manifests":
			writeTestJSON(t, w, map[string]string{"manifestB64": samplePDF, "status": "closed"})
		case r.URL.Path == "/ship/v1/shipments":
			writeTestJSON(t, w, map[string]string{"masterTrackingNumber": "FDX-REST-2", "encodedLabel": samplePDF, "status": "ok"})
		case r.URL.Path == "/ship/v1/endofday":
			writeTestJSON(t, w, map[string]string{"encodedManifest": samplePDF, "status": "closed"})
		case r.URL.Path == "/api/shipments/v2403/ship":
			writeTestJSON(t, w, map[string]string{"trackingNumber": "1Z999AA101", "graphicImage": samplePDF, "status": "ok"})
		case r.URL.Path == "/api/shipments/v2403/manifest":
			writeTestJSON(t, w, map[string]string{"manifestPdf": samplePDF, "status": "closed"})
		default:
			writeTestJSON(t, w, map[string]string{"status": "ok"})
		}
	}))
}

func TestNativeProvidersRouterOAuth2AndRateLimit(t *testing.T) {
	t.Parallel()

	samplePDF := base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 native-label"))
	var tokenCalls atomic.Int32
	var forceRateLimit, rejectFirst atomic.Bool
	srv := newMockCarrierServer(t, samplePDF, &tokenCalls, &forceRateLimit, &rejectFirst)
	defer srv.Close()

	opts := carrierbridge.NativeProviderOptions{
		BaseURL:      srv.URL,
		TokenURL:     srv.URL + "/oauth/token",
		ClientID:     "cid",
		ClientSecret: "csec",
		AccountNo:    "ACC-01",
		HTTPClient:   srv.Client(),
	}
	router := carrierbridge.NewRouter(map[string]carrierbridge.CarrierProvider{
		"DHL":   carrierbridge.NewDHLProvider(opts),
		"FEDEX": carrierbridge.NewFedExProvider(opts),
		"UPS":   carrierbridge.NewUPSProvider(opts),
	})

	ctx := context.Background()
	weight, _ := domain.ParseDecimal("2.5")

	// 1. Concurrent DHL requests coalesce OAuth2 token acquisition via singleflight.
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			resp, err := router.CreateLabel(ctx, carrierbridge.LabelRequest{Carrier: "DHL", GrossWeight: weight})
			if err != nil || resp.TrackingNumber != "DHL-REST-1" || !strings.HasPrefix(string(resp.LabelPDF), "%PDF-1.7") {
				t.Errorf("DHL CreateLabel = (%+v, %v)", resp, err)
			}
		})
	}
	wg.Wait()
	if calls := tokenCalls.Load(); calls != 1 {
		t.Fatalf("OAuth2 token calls for DHL = %d, want 1 (singleflight)", calls)
	}

	// 2. FedEx (via legacy alias "FDX") and UPS routing + daily closing.
	fdxResp, err := router.CreateLabel(ctx, carrierbridge.LabelRequest{Carrier: "FDX", GrossWeight: weight})
	if err != nil || fdxResp.TrackingNumber != "FDX-REST-2" {
		t.Fatalf("FDX CreateLabel = (%+v, %v)", fdxResp, err)
	}
	upsResp, err := router.CreateLabel(ctx, carrierbridge.LabelRequest{Carrier: "UPS", GrossWeight: weight})
	if err != nil || upsResp.TrackingNumber != "1Z999AA101" {
		t.Fatalf("UPS CreateLabel = (%+v, %v)", upsResp, err)
	}
	if cl, clErr := router.DailyClosing(ctx, carrierbridge.ClosingRequest{Carrier: "FED", Station: "701", Full: true}); clErr != nil || len(cl.ManifestPDF) == 0 {
		t.Fatalf("FED DailyClosing = (%+v, %v)", cl, clErr)
	}

	// 3. Unknown carrier rejected.
	if _, badErr := router.CreateLabel(ctx, carrierbridge.LabelRequest{Carrier: "UNKNOWN"}); !errors.Is(badErr, carrierbridge.ErrInvalidCarrier) {
		t.Fatalf("unknown carrier err = %v, want ErrInvalidCarrier", badErr)
	}

	// 4. HTTP 429 mapped cleanly to ErrRateLimited.
	forceRateLimit.Store(true)
	if _, rlErr := router.CreateLabel(ctx, carrierbridge.LabelRequest{Carrier: "DHL"}); !errors.Is(rlErr, carrierbridge.ErrRateLimited) {
		t.Fatalf("429 err = %v, want ErrRateLimited", rlErr)
	}
}

func TestNativeProviderRetriesOn401TokenRefresh(t *testing.T) {
	t.Parallel()

	samplePDF := base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 refreshed"))
	var tokenCalls atomic.Int32
	var forceRateLimit, rejectFirst atomic.Bool
	rejectFirst.Store(true)
	srv := newMockCarrierServer(t, samplePDF, &tokenCalls, &forceRateLimit, &rejectFirst)
	defer srv.Close()

	dhl := carrierbridge.NewDHLProvider(carrierbridge.NativeProviderOptions{
		BaseURL:      srv.URL,
		TokenURL:     srv.URL + "/oauth/token",
		ClientID:     "cid",
		ClientSecret: "csec",
		HTTPClient:   srv.Client(),
	})
	resp, err := dhl.CreateLabel(context.Background(), carrierbridge.LabelRequest{Carrier: "DHL"})
	if err != nil || resp.TrackingNumber != "DHL-REST-1" {
		t.Fatalf("401 refresh retry = (%+v, %v)", resp, err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected 2 token calls after 401 refresh, got %d", tokenCalls.Load())
	}
}

func writeTestJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Errorf("marshal test json: %v", err)
		return
	}
	_, _ = w.Write(b)
}
