package carrierbridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOAuthTokenCache_SingleflightTTLAndInvalidation(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := calls.Add(1)
		time.Sleep(15 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`{"access_token":"tok-1","expires_in":3600}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"tok-2","expires_in":3600}`))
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

	cache := newOAuthTokenCache(srv.Client(), clock)

	// 1. 12 concurrent callers must coalesce into exactly 1 OAuth exchange.
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for range 12 {
		wg.Go(func() {
			tok, status, err := cache.Get(context.Background(), srv.URL, "cid", "csec")
			if err != nil || status != http.StatusOK || tok != "tok-1" {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Get error: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("OAuth calls = %d, want 1 (singleflight coalesced)", got)
	}

	// 2. Subsequent call within TTL (30m < 59m) reuses tok-1 without hitting server.
	advance(30 * time.Minute)
	tok, _, err := cache.Get(context.Background(), srv.URL, "cid", "csec")
	if err != nil || tok != "tok-1" || calls.Load() != 1 {
		t.Fatalf("expected cached tok-1 with 1 call, got tok=%q calls=%d err=%v", tok, calls.Load(), err)
	}

	// 3. Explicit Invalidate forces a fresh token fetch (tok-2).
	cache.Invalidate(srv.URL, "cid")
	tok2, _, err := cache.Get(context.Background(), srv.URL, "cid", "csec")
	if err != nil || tok2 != "tok-2" || calls.Load() != 2 {
		t.Fatalf("expected fresh tok-2 after invalidate, got tok=%q calls=%d err=%v", tok2, calls.Load(), err)
	}

	// 4. Advancing past expiry skew (60m > 59m) triggers refresh cleanly.
	advance(60 * time.Minute)
	if _, _, expErr := cache.Get(context.Background(), srv.URL, "cid", "csec"); expErr != nil || calls.Load() != 3 {
		t.Fatalf("expected expiry refresh (calls=3), got calls=%d err=%v", calls.Load(), expErr)
	}
}
