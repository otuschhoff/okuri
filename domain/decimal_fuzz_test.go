package domain_test

import (
	"testing"

	"github.com/otuschhoff/okuri/domain"
)

func FuzzParseDecimal(f *testing.F) {
	for _, seed := range []string{
		"0", "1", "-1", "123.456789", "-0.000001", "999999999999.999999",
		"", "   ", "abc", "1.2.3", "+42.5", "1e10", "NaN", "Inf", "99999999999999999999999",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		d, err := domain.ParseDecimal(raw)
		if err != nil {
			return
		}
		// Any successfully parsed Decimal must survive round-trip formatting and re-parsing.
		formatted := d.String()
		reparsed, err := domain.ParseDecimal(formatted)
		if err != nil {
			t.Fatalf("reparse(%q) from %q failed: %v", formatted, raw, err)
		}
		if reparsed != d {
			t.Fatalf("round-trip mismatch for %q: %v != %v", raw, reparsed, d)
		}
	})
}
