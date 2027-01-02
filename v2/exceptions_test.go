package v2_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	v2 "github.com/otuschhoff/okuri/v2"
)

func TestClassifyTrackingEvent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		code    string
		desc    string
		wantCat string
		wantSev string
	}{
		{"DL", "Delivered - Signed for by: RECEPTION", "", ""},
		{"OK", "Delivered", "", ""},
		{"IT", "Arrived at DHL Sort Facility", "", ""},
		{"RT", "Returned to shipper", v2.ExceptionCategoryReturned, v2.SeverityCritical},
		{"", "Undeliverable - recipient refused delivery", v2.ExceptionCategoryReturned, v2.SeverityCritical},
		{"CD", "Clearance delay - commercial invoice required", v2.ExceptionCategoryCustomsHold, v2.SeverityCritical},
		{"", "Customs clearance event", v2.ExceptionCategoryCustomsHold, v2.SeverityWarning},
		{"DE", "Delivery exception - incorrect address", v2.ExceptionCategoryDelivery, v2.SeverityCritical},
		{"", "Shipment delay due to weather", v2.ExceptionCategoryDelivery, v2.SeverityWarning},
	}

	for _, tc := range cases {
		cat, sev := v2.ClassifyTrackingEvent(tc.code, tc.desc)
		if cat != tc.wantCat || sev != tc.wantSev {
			t.Errorf("ClassifyTrackingEvent(%q, %q) = (%q, %q), want (%q, %q)", tc.code, tc.desc, cat, sev, tc.wantCat, tc.wantSev)
		}
	}
}

func TestListTrackingExceptions_ResolvedStalledAndWindowFiltering(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "okuri-exc.db")})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })

	if initErr := v2.InitSchema(ctx, h); initErr != nil {
		t.Fatalf("v2 InitSchema: %v", initErr)
	}
	st := v2.NewStore(h)

	const seed = `
		INSERT INTO customers (id, canonical_key, name, city, country_code) VALUES
			(1, 'acme-us', 'Acme Corp', 'Austin', 'US'),
			(2, 'demo-de', 'Demo Co', 'Berlin', 'DE');

		INSERT INTO consignments (id, company_code, consignment_number, consignment_date, state, destination_country, customer_id, recipient_name) VALUES
			(101, '318', 1001, '2026-12-28', 'V', 'US', 1, 'Acme Corp'),
			(102, '318', 1002, '2026-12-20', 'V', 'US', 1, 'Acme Corp'),
			(103, '318', 1003, '2026-12-29', 'V', 'US', 1, 'Acme Corp'),
			(104, '318', 1004, '2025-01-10', 'V', 'US', 1, 'Acme Corp'),
			(199, '99',  9999, '2026-12-29', 'V', 'DE', 2, 'Demo Co');

		INSERT INTO consignment_logs (id, consignment_id, action_type, info, username, logged_at) VALUES
			(1, 101, 29, 'TRK-CUSTOMS', 'alice', '2026-12-28T10:00:00Z'),
			(2, 102, 29, 'TRK-STALLED', 'alice', '2026-12-20T10:00:00Z'),
			(3, 103, 29, 'TRK-RESOLVED', 'alice', '2026-12-29T10:00:00Z'),
			(4, 104, 29, 'TRK-ANCIENT', 'alice', '2025-01-10T10:00:00Z'),
			(5, 199, 29, 'TRK-HIDDEN', 'demo', '2026-12-29T10:00:00Z');

		INSERT INTO tracking_events (tracking_id, carrier, event_time, status_code, description, location) VALUES
			-- 101: active customs hold 2 days ago -> MUST appear as customs_hold / critical.
			('TRK-CUSTOMS', 'FedEx', '2026-12-31T08:00:00Z', 'CD', 'Clearance delay - commercial invoice required', 'Memphis, TN'),
			-- 102: normal scan 10 days ago, never delivered -> MUST appear as stalled / warning.
			('TRK-STALLED', 'DHL', '2026-12-23T09:00:00Z', 'IT', 'Processed at Leipzig Hub', 'Leipzig, DE'),
			-- 103: had a delay earlier, then delivered -> MUST NOT appear!
			('TRK-RESOLVED', 'DHL', '2026-12-29T12:00:00Z', 'DE', 'Delivery exception - incorrect address', 'New York, US'),
			('TRK-RESOLVED', 'DHL', '2026-12-30T15:00:00Z', 'DL', 'Delivered - Signed for by Reception', 'New York, US'),
			-- 104: old 2025 non-delivered scan outside 90-day window -> MUST NOT flood alerts!
			('TRK-ANCIENT', 'UPS', '2025-01-12T10:00:00Z', 'IT', 'In transit', 'Cologne, DE'),
			-- 199: hidden demo company '99' exception -> excluded by default.
			('TRK-HIDDEN', 'DHL', '2026-12-31T10:00:00Z', 'RT', 'Returned to sender', 'Berlin, DE');
	`
	if _, execErr := h.Writer().ExecContext(ctx, seed); execErr != nil {
		t.Fatalf("seed tracking exceptions: %v", execErr)
	}

	now := time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC)
	resp, err := st.ListTrackingExceptions(ctx, now, 5, 90, 50, "99")
	if err != nil {
		t.Fatalf("ListTrackingExceptions: %v", err)
	}

	if resp.Counts.Total != 2 || resp.Counts.CustomsHold != 1 || resp.Counts.Stalled != 1 {
		t.Fatalf("unexpected counts (excl 99): %+v (items=%+v)", resp.Counts, resp.Items)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(resp.Items))
	}
	// Critical customs hold must sort ahead of warning stalled transit.
	if resp.Items[0].TrackingID != "TRK-CUSTOMS" || resp.Items[0].Severity != v2.SeverityCritical {
		t.Errorf("first exception = %+v, want TRK-CUSTOMS critical", resp.Items[0])
	}
	if resp.Items[1].TrackingID != "TRK-STALLED" || resp.Items[1].Category != v2.ExceptionCategoryStalled || resp.Items[1].DaysSinceLastScan != 10 {
		t.Errorf("second exception = %+v, want TRK-STALLED (10 days)", resp.Items[1])
	}

	// Including hidden company '99' must include TRK-HIDDEN (returned).
	respAll, err := st.ListTrackingExceptions(ctx, now, 5, 90, 50)
	if err != nil {
		t.Fatalf("ListTrackingExceptions(all): %v", err)
	}
	if respAll.Counts.Total != 3 || respAll.Counts.Returned != 1 {
		t.Errorf("unexpected counts with hidden included: %+v", respAll.Counts)
	}
}
