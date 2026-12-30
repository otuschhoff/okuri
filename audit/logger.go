// Package audit provides structured, log-injection-safe audit event recording
// for security-relevant actions, consignment mutations, and storage cutovers.
package audit

import (
	"context"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// OutcomeSuccess marks a completed audited operation.
	OutcomeSuccess = "success"
	// OutcomeDenied marks an operation rejected by auth/RBAC/CSRF.
	OutcomeDenied = "denied"
	// OutcomeFailure marks an operation that failed due to validation or backend error.
	OutcomeFailure = "failure"

	maxAuditFieldLen = 256
	asciiSpace       = 0x20
	asciiDEL         = 0x7f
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
		nowFn := l.now
		if nowFn == nil {
			nowFn = time.Now
		}
		ts = nowFn().UTC()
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

// sanitizeField strips ASCII control characters (including CR, LF, NUL, and ANSI ESC)
// and truncates on a valid UTF-8 rune boundary at most maxAuditFieldLen bytes.
// Clean strings within budget return without allocating.
func sanitizeField(s string) string {
	trimmed := strings.TrimSpace(s)
	if isCleanBounded(trimmed, maxAuditFieldLen) {
		return trimmed
	}
	var b strings.Builder
	b.Grow(min(len(trimmed), maxAuditFieldLen))
	for _, r := range trimmed {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			if b.Len()+1 > maxAuditFieldLen {
				return strings.TrimSpace(b.String())
			}
			b.WriteByte(' ')
		case r < asciiSpace || r == asciiDEL:
			// Drop NUL, ESC (ANSI escape sequences), and other non-printable control chars.
			continue
		default:
			rLen := utf8.RuneLen(r)
			if rLen < 0 || b.Len()+rLen > maxAuditFieldLen {
				return strings.TrimSpace(b.String())
			}
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func isCleanBounded(s string, maxBytes int) bool {
	if len(s) > maxBytes {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if c < asciiSpace || c == asciiDEL {
			return false
		}
	}
	return utf8.ValidString(s)
}
