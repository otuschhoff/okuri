// Package audit provides structured, log-injection-safe audit event recording
// for security-relevant actions, consignment mutations, and storage cutovers.
package audit

import (
	"context"
	"log/slog"
	"time"

	"github.com/otuschhoff/okuri/internal/textutil"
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

// LedgerSink receives every sanitized audit event for durable hash-chained persistence.
type LedgerSink func(ctx context.Context, ev Event, ts time.Time)

// Logger writes sanitized structured audit records to an underlying [*slog.Logger],
// optionally ships RFC 5424 copies to a [SyslogSink], and optionally appends to a [LedgerSink].
type Logger struct {
	log    *slog.Logger
	syslog *SyslogSink
	ledger LedgerSink
	now    func() time.Time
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

// WithSyslog attaches an optional [SyslogSink] to l and returns l for chaining.
func (l *Logger) WithSyslog(sink *SyslogSink) *Logger {
	if l != nil {
		l.syslog = sink
	}
	return l
}

// WithLedger attaches an optional durable [LedgerSink] (e.g. GoBD hash-chained SQLite ledger).
func (l *Logger) WithLedger(sink LedgerSink) *Logger {
	if l != nil {
		l.ledger = sink
	}
	return l
}

// Record emits ev as a sanitized structured audit entry.
func (l *Logger) Record(ctx context.Context, ev Event) {
	if l == nil || l.log == nil {
		return
	}
	ts := ev.Timestamp
	if ts.IsZero() {
		nowFn := l.now
		if nowFn == nil {
			nowFn = time.Now
		}
		ts = nowFn().UTC()
	}
	outcome := textutil.SingleLineUTF8(ev.Outcome, maxAuditFieldLen)
	if outcome == "" {
		outcome = OutcomeSuccess
	}
	actor := textutil.SingleLineUTF8(ev.Actor, maxAuditFieldLen)
	if actor == "" {
		actor = "anonymous"
	}

	l.log.InfoContext(
		ctx,
		"audit event",
		"audit", true,
		"ts", ts.UTC().Format(time.RFC3339Nano),
		"actor", actor,
		"role", textutil.SingleLineUTF8(ev.Role, maxAuditFieldLen),
		"action", textutil.SingleLineUTF8(ev.Action, maxAuditFieldLen),
		"resource", textutil.SingleLineUTF8(ev.Resource, maxAuditFieldLen),
		"resource_id", textutil.SingleLineUTF8(ev.ResourceID, maxAuditFieldLen),
		"outcome", outcome,
		"detail", textutil.SingleLineUTF8(ev.Detail, maxAuditFieldLen),
	)
	if l.syslog != nil {
		ev.Actor = actor
		ev.Outcome = outcome
		l.syslog.Send(ev, ts)
	}
	if l.ledger != nil {
		sanitized := Event{
			Timestamp:  ts.UTC(),
			Actor:      actor,
			Role:       textutil.SingleLineUTF8(ev.Role, maxAuditFieldLen),
			Action:     textutil.SingleLineUTF8(ev.Action, maxAuditFieldLen),
			Resource:   textutil.SingleLineUTF8(ev.Resource, maxAuditFieldLen),
			ResourceID: textutil.SingleLineUTF8(ev.ResourceID, maxAuditFieldLen),
			Outcome:    outcome,
			Detail:     textutil.SingleLineUTF8(ev.Detail, maxAuditFieldLen),
		}
		l.ledger(ctx, sanitized, ts.UTC())
	}
}
