package textutil_test

import (
	"testing"
	"unicode/utf8"

	"github.com/otuschhoff/okuri/internal/textutil"
)

func TestSingleLineUTF8(t *testing.T) {
	t.Parallel()

	if got := textutil.SingleLineUTF8("  hello\r\nworld\x00\x1b[31m!  ", 64); got != "hello  world[31m!" {
		t.Fatalf("SingleLineUTF8 control strip = %q", got)
	}
	// Multi-byte UTF-8 boundary check: "送り" is 6 bytes (3 bytes each).
	got := textutil.SingleLineUTF8("送り状", 7)
	if !utf8.ValidString(got) || got != "送り" {
		t.Fatalf("SingleLineUTF8 UTF-8 boundary = %q", got)
	}
	if empty := textutil.SingleLineUTF8("abc", 0); empty != "" {
		t.Fatalf("SingleLineUTF8 maxBytes=0 = %q, want empty", empty)
	}
}
