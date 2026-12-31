package telemetry_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/telemetry"
)

func TestInfluxSenderPushAndLineProtocolEscaping(t *testing.T) {
	t.Parallel()

	var gotPath, gotQuery, gotAuth, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	sender, err := telemetry.NewInfluxSender(config.InfluxDBConfig{
		Enabled: true,
		URL:     srv.URL,
		Org:     "ops",
		Bucket:  "okuri-metrics",
	}, "secret-tok", srv.Client())
	if err != nil {
		t.Fatalf("NewInfluxSender: %v", err)
	}

	ts := time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC)
	err = sender.Push(t.Context(), []telemetry.Point{
		{
			Measurement: "okuri_db",
			Tags:        map[string]string{"host": "node 1", "dialect": "sqlite"},
			Fields:      map[string]any{"healthy": 1, "latency_us": int64(450), "note": `ok "quoted"`},
			Timestamp:   ts,
		},
	})
	if err != nil {
		t.Fatalf("Push: %v", err)
	}

	if gotPath != "/api/v2/write" || !strings.Contains(gotQuery, "org=ops") || !strings.Contains(gotQuery, "bucket=okuri-metrics") {
		t.Fatalf("unexpected write target: path=%q query=%q", gotPath, gotQuery)
	}
	if gotAuth != "Token secret-tok" {
		t.Fatalf("Authorization = %q, want Token secret-tok", gotAuth)
	}
	if !strings.Contains(gotBody, `okuri_db,dialect=sqlite,host=node\ 1 healthy=1i,latency_us=450i,note="ok \"quoted\""`) {
		t.Fatalf("unexpected line protocol payload:\n%s", gotBody)
	}

	// Proactive nil-context guard must return ErrInfluxWrite without panicking.
	//nolint:staticcheck // intentionally testing proactive nil-context rejection
	if nilErr := sender.Push(nil, []telemetry.Point{{Measurement: "m", Fields: map[string]any{"v": 1}, Timestamp: ts}}); nilErr == nil {
		t.Fatalf("expected error on nil context Push")
	}
}
