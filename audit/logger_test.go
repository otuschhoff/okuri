package audit_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/otuschhoff/okuri/audit"
)

func TestLoggerRecordSanitizesInput(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	slogger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	al := audit.NewLogger(slogger)

	al.Record(context.Background(), audit.Event{
		Actor:      "alice@example.com\r\nFAKE=1",
		Role:       "admin",
		Action:     "consignment.update",
		Resource:   "dConsignment",
		ResourceID: "1001",
		Outcome:    audit.OutcomeSuccess,
		Detail:     "state O->R\x00extra",
	})

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("unmarshal audit json: %v (raw: %s)", err, buf.String())
	}
	if rec["audit"] != true {
		t.Fatalf("audit flag = %v, want true", rec["audit"])
	}
	actor, ok := rec["actor"].(string)
	if !ok || strings.ContainsAny(actor, "\r\n\x00") {
		t.Fatalf("unsanitized actor: %q", actor)
	}
	detail, ok := rec["detail"].(string)
	if !ok || strings.ContainsRune(detail, '\x00') {
		t.Fatalf("unsanitized detail: %q", detail)
	}
}

func TestLoggerUTF8SafeTruncationANSIControlStrippingAndNilSafety(t *testing.T) {
	t.Parallel()

	// Nil receiver and zero-value Logger must not panic.
	var nilLogger *audit.Logger
	nilLogger.Record(t.Context(), audit.Event{Action: "noop"})
	zeroLogger := &audit.Logger{}
	zeroLogger.Record(t.Context(), audit.Event{Action: "noop"})

	var buf bytes.Buffer
	al := audit.NewLogger(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))

	// Mix ANSI escape sequences, DEL, tabs, and >256 bytes of 3-byte Japanese runes (送り状).
	longUTF8 := "\x1b[31mRED\x1b[0m\t" + strings.Repeat("送り状", 100) + "\x7f"
	al.Record(t.Context(), audit.Event{
		Action: "export",
		Detail: longUTF8,
	})

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("unmarshal audit json: %v", err)
	}
	if rec["actor"] != "anonymous" {
		t.Fatalf("default actor = %v, want anonymous", rec["actor"])
	}
	if rec["outcome"] != audit.OutcomeSuccess {
		t.Fatalf("default outcome = %v, want %s", rec["outcome"], audit.OutcomeSuccess)
	}
	detail, ok := rec["detail"].(string)
	if !ok {
		t.Fatalf("missing detail string: %#v", rec["detail"])
	}
	if strings.ContainsAny(detail, "\x1b\x7f\t\r\n\x00") {
		t.Fatalf("control chars survived sanitization: %q", detail)
	}
	if len(detail) > 256 || !utf8.ValidString(detail) {
		t.Fatalf("invalid UTF-8 or over-limit detail (len=%d, valid=%v): %q", len(detail), utf8.ValidString(detail), detail)
	}
}
