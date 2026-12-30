package audit_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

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
