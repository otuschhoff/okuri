// Package audit provides structured, log-injection-safe audit event recording
// for security-relevant actions, consignment mutations, and storage cutovers.
package audit

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

const (
	// OutcomeSuccess marks a completed audited operation.
	OutcomeSuccess = "success"
	// OutcomeDenied marks an operation rejected by auth/RBAC/CSRF.
	OutcomeDenied = "denied"
	// OutcomeFailure marks an operation that failed due to validation or backend error.
	OutcomeFailure = "failure"

	maxAuditFieldLen = 256
)

// Event describes a single structured audit log record.
type Event struct {
	Timestamp  time.Time
	Actor      string
	Role       string
	Action     string
	Resource   string
	ResourceID string
	Outcome    string
	Detail     string
}

// Logger writes sanitized structured audit records to an underlying [*slog.Logger].
type Logger struct {
	log *slog.Logger
	now func() time.Time
}

// NewLogger constructs a [Logger] backed by log. If log is nil, [slog.Default] is used.
func NewLogger(log *slog.Logger) *Logger {
	if log == nil {
		log = slog.Default()
	}
	return &Logger{
		log: log,
		now: time.Now,
	}
}

// Record emits ev as a sanitized structured audit entry.
func (l *Logger) Record(ctx context.Context, ev Event) {
	if l == nil || l.log == nil {
		return
	}
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = l.now().UTC()
	}
	outcome := sanitizeField(ev.Outcome)
	if outcome == "" {
		outcome = OutcomeSuccess
	}
	actor := sanitizeField(ev.Actor)
	if actor == "" {
		actor = "anonymous"
	}

	l.log.InfoContext(
		ctx,
		"audit event",
		"audit", true,
		"ts", ts.UTC().Format(time.RFC3339Nano),
		"actor", actor,
		"role", sanitizeField(ev.Role),
		"action", sanitizeField(ev.Action),
		"resource", sanitizeField(ev.Resource),
		"resource_id", sanitizeField(ev.ResourceID),
		"outcome", outcome,
		"detail", sanitizeField(ev.Detail),
	)
}

func sanitizeField(s string) string {
	clean := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(s))
	if len(clean) > maxAuditFieldLen {
		return clean[:maxAuditFieldLen]
	}
	return clean
}
