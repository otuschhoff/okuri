// Package textutil provides shared, allocation-conscious UTF-8 string
// sanitization helpers for logs, audit attribution, and database fields.
package textutil

import (
	"strings"
	"unicode/utf8"
)

const (
	asciiSpace = 0x20
	asciiDEL   = 0x7f
)

// SingleLineUTF8 strips ASCII control characters (including CR, LF, NUL, and ANSI ESC),
// normalizes CR/LF/TAB to spaces, and truncates on a valid UTF-8 rune boundary to at most
// maxBytes bytes. Clean strings within budget return without allocating.
func SingleLineUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	trimmed := strings.TrimSpace(s)
	if isCleanBounded(trimmed, maxBytes) {
		return trimmed
	}
	var b strings.Builder
	b.Grow(min(len(trimmed), maxBytes))
	for _, r := range trimmed {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			if b.Len()+1 > maxBytes {
				return strings.TrimSpace(b.String())
			}
			b.WriteByte(' ')
		case r < asciiSpace || r == asciiDEL:
			continue
		default:
			rLen := utf8.RuneLen(r)
			if rLen < 0 || b.Len()+rLen > maxBytes {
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
