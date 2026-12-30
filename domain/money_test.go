package domain_test

import (
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/otuschhoff/okuri/domain"
)

func mustParseDecimal(t *testing.T, s string) domain.Decimal {
	t.Helper()
	d, err := domain.ParseDecimal(s)
	if err != nil {
		t.Fatalf("ParseDecimal(%q) unexpected error: %v", s, err)
	}
	return d
}

func TestParseDecimalAndString(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "zero", in: "0", want: "0.0000"},
		{name: "positive integer", in: "42", want: "42.0000"},
		{name: "plus sign", in: "+12.3", want: "12.3000"},
		{name: "negative fractional", in: "-0.0025", want: "-0.0025"},
		{name: "leading dot", in: ".5", want: "0.5000"},
		{name: "trailing dot", in: "7.", want: "7.0000"},
		{name: "round half away positive", in: "1.00005", want: "1.0001"},
		{name: "round half away negative", in: "-1.00005", want: "-1.0001"},
		{name: "round down", in: "1.00004", want: "1.0000"},
		{name: "whitespace trimmed", in: "  99.99  ", want: "99.9900"},
		{name: "exact MaxInt64 boundary", in: "922337203685477.5807", want: "922337203685477.5807"},
		{name: "exact MinInt64 boundary", in: "-922337203685477.5808", want: "-922337203685477.5808"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := domain.ParseDecimal(tc.in)
			if err != nil {
				t.Fatalf("ParseDecimal(%q) error = %v", tc.in, err)
			}
			if got.String() != tc.want {
				t.Fatalf("ParseDecimal(%q) = %q, want %q", tc.in, got.String(), tc.want)
			}
		})
	}
}

func TestParseDecimalErrors(t *testing.T) {
	t.Parallel()

	invalid := []string{"", "   ", "+", "-", ".", "1.2.3", "12a", "1.2x"}
	for _, raw := range invalid {
		if _, err := domain.ParseDecimal(raw); !errors.Is(err, domain.ErrInvalidDecimal) {
			t.Errorf("ParseDecimal(%q) err = %v, want ErrInvalidDecimal", raw, err)
		}
	}

	overflow := []string{"999999999999999999", "-999999999999999999"}
	for _, raw := range overflow {
		if _, err := domain.ParseDecimal(raw); !errors.Is(err, domain.ErrOverflow) {
			t.Errorf("ParseDecimal(%q) err = %v, want ErrOverflow", raw, err)
		}
	}
}

func TestDecimalArithmeticAndOverflow(t *testing.T) {
	t.Parallel()

	a := mustParseDecimal(t, "12.5000")
	b := mustParseDecimal(t, "3.2500")

	sum, err := a.Add(b)
	if err != nil || sum.String() != "15.7500" {
		t.Fatalf("Add: got (%v, %v), want 15.7500", sum, err)
	}

	diff, err := a.Sub(b)
	if err != nil || diff.String() != "9.2500" {
		t.Fatalf("Sub: got (%v, %v), want 9.2500", diff, err)
	}

	prod, err := a.Mul(b)
	if err != nil || prod.String() != "40.6250" {
		t.Fatalf("Mul: got (%v, %v), want 40.6250", prod, err)
	}

	// Large multiplication requiring 128-bit intermediate precision without overflowing int64.
	bigQty := mustParseDecimal(t, "100000000.0000")
	unitPrice := mustParseDecimal(t, "12.3456")
	bigTotal, err := bigQty.Mul(unitPrice)
	if err != nil || bigTotal.String() != "1234560000.0000" {
		t.Fatalf("128-bit Mul: got (%v, %v), want 1234560000.0000", bigTotal, err)
	}

	quot, err := mustParseDecimal(t, "10.0000").Div(mustParseDecimal(t, "3.0000"))
	if err != nil || quot.String() != "3.3333" {
		t.Fatalf("Div: got (%v, %v), want 3.3333", quot, err)
	}

	if _, err := a.Div(domain.Decimal{}); !errors.Is(err, domain.ErrDivisionByZero) {
		t.Fatalf("Div by zero err = %v, want ErrDivisionByZero", err)
	}

	maxDec := domain.DecimalFromScaled(math.MaxInt64)
	minDec := domain.DecimalFromScaled(math.MinInt64)
	one := mustParseDecimal(t, "1")

	if _, err := maxDec.Add(one); !errors.Is(err, domain.ErrOverflow) {
		t.Fatalf("MaxInt64 Add overflow err = %v, want ErrOverflow", err)
	}
	if _, err := minDec.Sub(one); !errors.Is(err, domain.ErrOverflow) {
		t.Fatalf("MinInt64 Sub overflow err = %v, want ErrOverflow", err)
	}
	if _, err := minDec.Neg(); !errors.Is(err, domain.ErrOverflow) {
		t.Fatalf("MinInt64 Neg overflow err = %v, want ErrOverflow", err)
	}
	if _, err := maxDec.Mul(mustParseDecimal(t, "2")); !errors.Is(err, domain.ErrOverflow) {
		t.Fatalf("MaxInt64 Mul overflow err = %v, want ErrOverflow", err)
	}
}

func TestDecimalJSONAndSQLRoundTrip(t *testing.T) {
	t.Parallel()

	orig := mustParseDecimal(t, "-1234.5678")
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if string(raw) != `"-1234.5678"` {
		t.Fatalf("json.Marshal = %s, want %q", raw, "-1234.5678")
	}

	var decoded domain.Decimal
	if unmarshalErr := json.Unmarshal(raw, &decoded); unmarshalErr != nil || decoded.Cmp(orig) != 0 {
		t.Fatalf("json.Unmarshal string: got (%v, %v), want %v", decoded, unmarshalErr, orig)
	}
	if unmarshalErr := json.Unmarshal([]byte("45.25"), &decoded); unmarshalErr != nil || decoded.String() != "45.2500" {
		t.Fatalf("json.Unmarshal number: got (%v, %v), want 45.2500", decoded, unmarshalErr)
	}
	if unmarshalErr := json.Unmarshal([]byte("null"), &decoded); unmarshalErr != nil || !decoded.IsZero() {
		t.Fatalf("json.Unmarshal null: got (%v, %v), want 0", decoded, unmarshalErr)
	}

	val, err := orig.Value()
	if err != nil {
		t.Fatalf("Value(): %v", err)
	}
	var scanned domain.Decimal
	if err := scanned.Scan(val); err != nil || scanned.Cmp(orig) != 0 {
		t.Fatalf("Scan(string): got (%v, %v), want %v", scanned, err, orig)
	}
	if err := scanned.Scan([]byte("9.5")); err != nil || scanned.String() != "9.5000" {
		t.Fatalf("Scan([]byte): got (%v, %v), want 9.5000", scanned, err)
	}
	if err := scanned.Scan(int64(7)); err != nil || scanned.String() != "7.0000" {
		t.Fatalf("Scan(int64): got (%v, %v), want 7.0000", scanned, err)
	}
	if err := scanned.Scan(nil); err != nil || !scanned.IsZero() {
		t.Fatalf("Scan(nil): got (%v, %v), want 0", scanned, err)
	}
	if err := scanned.Scan(struct{}{}); !errors.Is(err, domain.ErrInvalidDecimal) {
		t.Fatalf("Scan(unsupported) err = %v, want ErrInvalidDecimal", err)
	}
}

func TestDecimalConformityFloatRoundingNaNNilReceiverAndRFC8259(t *testing.T) {
	t.Parallel()

	// Scan(float64) must apply half-away-from-zero (1.00025 -> 1.0003, not banker's 1.0002).
	var d domain.Decimal
	if err := d.Scan(1.00025); err != nil || d.String() != "1.0003" {
		t.Fatalf("Scan(1.00025) = (%v, %v), want 1.0003", d, err)
	}
	if err := d.Scan(-1.00025); err != nil || d.String() != "-1.0003" {
		t.Fatalf("Scan(-1.00025) = (%v, %v), want -1.0003", d, err)
	}

	// Non-finite float64 values must be rejected explicitly.
	for _, nonFinite := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := d.Scan(nonFinite); !errors.Is(err, domain.ErrInvalidDecimal) {
			t.Fatalf("Scan(%v) = %v, want ErrInvalidDecimal", nonFinite, err)
		}
	}

	// RFC 8259 §6: bare JSON numbers cannot start with '+', while quoted strings may.
	if err := d.UnmarshalJSON([]byte("+12.34")); !errors.Is(err, domain.ErrInvalidDecimal) {
		t.Fatalf("UnmarshalJSON(+12.34) = %v, want ErrInvalidDecimal", err)
	}
	if err := d.UnmarshalJSON([]byte(`"+12.34"`)); err != nil || d.String() != "12.3400" {
		t.Fatalf("UnmarshalJSON(\"+12.34\") = (%v, %v), want 12.3400", d, err)
	}

	// Nil receiver guards must never panic.
	var nilDec *domain.Decimal
	if err := nilDec.UnmarshalText([]byte("1.0")); !errors.Is(err, domain.ErrInvalidDecimal) {
		t.Fatalf("nil.UnmarshalText = %v, want ErrInvalidDecimal", err)
	}
	if err := nilDec.UnmarshalJSON([]byte(`"1.0"`)); !errors.Is(err, domain.ErrInvalidDecimal) {
		t.Fatalf("nil.UnmarshalJSON = %v, want ErrInvalidDecimal", err)
	}
	if err := nilDec.Scan("1.0"); !errors.Is(err, domain.ErrInvalidDecimal) {
		t.Fatalf("nil.Scan = %v, want ErrInvalidDecimal", err)
	}

	// Stack-formatted String/MarshalText/MarshalJSON must agree across full int64 boundaries.
	for _, sample := range []domain.Decimal{
		{},
		domain.DecimalFromScaled(-1),
		domain.DecimalFromScaled(1),
		domain.DecimalFromScaled(math.MaxInt64),
		domain.DecimalFromScaled(math.MinInt64),
	} {
		txt, err := sample.MarshalText()
		if err != nil || string(txt) != sample.String() {
			t.Fatalf("MarshalText(%v) = (%q, %v), want %q", sample, txt, err, sample.String())
		}
		js, err := sample.MarshalJSON()
		if err != nil || string(js) != `"`+sample.String()+`"` {
			t.Fatalf("MarshalJSON(%v) = (%s, %v)", sample, js, err)
		}
	}
}
