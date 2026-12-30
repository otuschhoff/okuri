package domain

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

const (
	// DecimalPlaces is the fixed number of fractional digits stored by Decimal.
	DecimalPlaces = 4
	// DecimalScale is 10^DecimalPlaces (10,000), representing 1.0000 in scaled int64 units.
	DecimalScale int64 = 10_000

	decimalBase       = 10
	decimalHalfDiv    = 2
	decimalFmtBufSize = 32
	maxInt64Uint      = uint64(math.MaxInt64)
	minInt64AbsUint   = uint64(math.MaxInt64) + 1
)

// Decimal is a deterministic fixed-point numeric value scaled by DecimalScale (4 decimal places).
// It represents quantities, weights, distances, and monetary amounts without IEEE-754 float drift.
type Decimal struct {
	scaled int64
}

// DecimalFromScaled constructs a Decimal directly from a pre-scaled int64 value.
func DecimalFromScaled(scaled int64) Decimal {
	return Decimal{scaled: scaled}
}

// DecimalFromInt constructs a Decimal from a whole integer, checking for overflow.
func DecimalFromInt(v int64) (Decimal, error) {
	if v > math.MaxInt64/DecimalScale || v < math.MinInt64/DecimalScale {
		return Decimal{}, fmt.Errorf("%w: integer %d exceeds Decimal range", ErrOverflow, v)
	}
	return Decimal{scaled: v * DecimalScale}, nil
}

// ParseDecimal parses a base-10 decimal string (e.g. "123.45", "-0.005", "+10") into a Decimal.
// Fractional digits beyond DecimalPlaces are rounded half-away-from-zero.
func ParseDecimal(raw string) (Decimal, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Decimal{}, fmt.Errorf("%w: empty string", ErrInvalidDecimal)
	}

	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return Decimal{}, fmt.Errorf("%w: %q", ErrInvalidDecimal, raw)
	}

	intPart, fracPart, hasDot := strings.Cut(s, ".")
	if hasDot && strings.ContainsRune(fracPart, '.') {
		return Decimal{}, fmt.Errorf("%w: multiple decimal points in %q", ErrInvalidDecimal, raw)
	}
	if intPart == "" && fracPart == "" {
		return Decimal{}, fmt.Errorf("%w: %q", ErrInvalidDecimal, raw)
	}

	whole, err := parseUnsignedDigits(intPart)
	if err != nil {
		return Decimal{}, fmt.Errorf("%w: %q", err, raw)
	}
	frac, roundCarry, err := parseFractionalDigits(fracPart)
	if err != nil {
		return Decimal{}, fmt.Errorf("%w: %q", err, raw)
	}

	scaleU := uint64(DecimalScale)
	hi, lo := bits.Mul64(whole, scaleU)
	if hi != 0 {
		return Decimal{}, fmt.Errorf("%w: %q", ErrOverflow, raw)
	}
	total, carry := bits.Add64(lo, frac+roundCarry, 0)
	if carry != 0 {
		return Decimal{}, fmt.Errorf("%w: %q", ErrOverflow, raw)
	}

	return signedFromMagnitude(total, neg, raw)
}

func parseUnsignedDigits(s string) (uint64, error) {
	if s == "" {
		return 0, nil
	}
	var acc uint64
	for i := range len(s) {
		ch := s[i]
		if ch < '0' || ch > '9' {
			return 0, ErrInvalidDecimal
		}
		hi, lo := bits.Mul64(acc, decimalBase)
		if hi != 0 {
			return 0, ErrOverflow
		}
		next, carry := bits.Add64(lo, uint64(ch-'0'), 0)
		if carry != 0 {
			return 0, ErrOverflow
		}
		acc = next
	}
	return acc, nil
}

func parseFractionalDigits(fracPart string) (uint64, uint64, error) {
	for i := range len(fracPart) {
		if fracPart[i] < '0' || fracPart[i] > '9' {
			return 0, 0, ErrInvalidDecimal
		}
	}
	var frac uint64
	limit := min(len(fracPart), DecimalPlaces)
	for i := range limit {
		frac = frac*decimalBase + uint64(fracPart[i]-'0')
	}
	for i := limit; i < DecimalPlaces; i++ {
		frac *= decimalBase
	}
	var roundCarry uint64
	if len(fracPart) > DecimalPlaces && fracPart[DecimalPlaces] >= '5' {
		roundCarry = 1
	}
	return frac, roundCarry, nil
}

func signedFromMagnitude(mag uint64, neg bool, label string) (Decimal, error) {
	if neg {
		if mag > minInt64AbsUint {
			return Decimal{}, fmt.Errorf("%w: %s", ErrOverflow, label)
		}
		if mag == minInt64AbsUint {
			return Decimal{scaled: math.MinInt64}, nil
		}
		// mag < minInt64AbsUint guarantees mag <= math.MaxInt64, so int64(mag) cannot overflow.
		return Decimal{scaled: -int64(mag)}, nil //nolint:gosec // G115: bounded by mag < minInt64AbsUint
	}
	if mag > maxInt64Uint {
		return Decimal{}, fmt.Errorf("%w: %s", ErrOverflow, label)
	}
	return Decimal{scaled: int64(mag)}, nil
}

func absMagnitude(v int64) (uint64, bool) {
	if v < 0 {
		if v == math.MinInt64 {
			return minInt64AbsUint, true
		}
		return uint64(-v), true
	}
	return uint64(v), false
}

// Scaled returns the raw int64 representation multiplied by DecimalScale.
func (d Decimal) Scaled() int64 {
	return d.scaled
}

// IsZero reports whether d equals zero.
func (d Decimal) IsZero() bool {
	return d.scaled == 0
}

// IsNegative reports whether d is strictly less than zero.
func (d Decimal) IsNegative() bool {
	return d.scaled < 0
}

// Cmp compares d and other, returning -1, 0, or +1.
func (d Decimal) Cmp(other Decimal) int {
	if d.scaled < other.scaled {
		return -1
	}
	if d.scaled > other.scaled {
		return 1
	}
	return 0
}

// Neg returns -d, returning ErrOverflow if d equals [math.MinInt64].
func (d Decimal) Neg() (Decimal, error) {
	if d.scaled == math.MinInt64 {
		return Decimal{}, fmt.Errorf("%w: cannot negate MinInt64 decimal", ErrOverflow)
	}
	return Decimal{scaled: -d.scaled}, nil
}

// Add returns d + other with overflow checking.
func (d Decimal) Add(other Decimal) (Decimal, error) {
	if (other.scaled > 0 && d.scaled > math.MaxInt64-other.scaled) ||
		(other.scaled < 0 && d.scaled < math.MinInt64-other.scaled) {
		return Decimal{}, fmt.Errorf("%w: %s + %s", ErrOverflow, d.String(), other.String())
	}
	return Decimal{scaled: d.scaled + other.scaled}, nil
}

// Sub returns d - other with overflow checking.
func (d Decimal) Sub(other Decimal) (Decimal, error) {
	if (other.scaled < 0 && d.scaled > math.MaxInt64+other.scaled) ||
		(other.scaled > 0 && d.scaled < math.MinInt64+other.scaled) {
		return Decimal{}, fmt.Errorf("%w: %s - %s", ErrOverflow, d.String(), other.String())
	}
	return Decimal{scaled: d.scaled - other.scaled}, nil
}

// Mul returns d * other rounded half-away-from-zero to DecimalPlaces using 128-bit intermediate math.
func (d Decimal) Mul(other Decimal) (Decimal, error) {
	if d.scaled == 0 || other.scaled == 0 {
		return Decimal{}, nil
	}
	aMag, aNeg := absMagnitude(d.scaled)
	bMag, bNeg := absMagnitude(other.scaled)
	neg := aNeg != bNeg

	hi, lo := bits.Mul64(aMag, bMag)
	scaleU := uint64(DecimalScale)
	lo, carry := bits.Add64(lo, scaleU/decimalHalfDiv, 0)
	hi += carry
	if hi >= scaleU {
		return Decimal{}, fmt.Errorf("%w: %s * %s", ErrOverflow, d.String(), other.String())
	}
	quo, _ := bits.Div64(hi, lo, scaleU)
	return signedFromMagnitude(quo, neg, "mul")
}

// Div returns d / other rounded half-away-from-zero to DecimalPlaces using 128-bit intermediate math.
func (d Decimal) Div(other Decimal) (Decimal, error) {
	if other.scaled == 0 {
		return Decimal{}, ErrDivisionByZero
	}
	if d.scaled == 0 {
		return Decimal{}, nil
	}
	aMag, aNeg := absMagnitude(d.scaled)
	bMag, bNeg := absMagnitude(other.scaled)
	neg := aNeg != bNeg

	hi, lo := bits.Mul64(aMag, uint64(DecimalScale))
	lo, carry := bits.Add64(lo, bMag/decimalHalfDiv, 0)
	hi += carry
	if hi >= bMag {
		return Decimal{}, fmt.Errorf("%w: %s / %s", ErrOverflow, d.String(), other.String())
	}
	quo, _ := bits.Div64(hi, lo, bMag)
	return signedFromMagnitude(quo, neg, "div")
}

// appendFormatted appends the canonical decimal representation of d (with DecimalPlaces
// fractional digits) into dst without heap allocations when dst has sufficient capacity.
func (d Decimal) appendFormatted(dst []byte) []byte {
	mag, neg := absMagnitude(d.scaled)
	scaleU := uint64(DecimalScale)
	whole := mag / scaleU
	frac := mag % scaleU

	if neg {
		dst = append(dst, '-')
	}
	dst = strconv.AppendUint(dst, whole, decimalBase)
	dst = append(dst, '.')

	var fracBuf [DecimalPlaces]byte
	for i := DecimalPlaces - 1; i >= 0; i-- {
		fracBuf[i] = byte('0' + frac%decimalBase)
		frac /= decimalBase
	}
	return append(dst, fracBuf[:]...)
}

// String formats d with DecimalPlaces fractional digits (e.g. "12.5000", "-0.0025").
func (d Decimal) String() string {
	var buf [decimalFmtBufSize]byte
	return string(d.appendFormatted(buf[:0]))
}

// MarshalText encodes d as its canonical decimal string.
func (d Decimal) MarshalText() ([]byte, error) {
	out := make([]byte, 0, decimalFmtBufSize)
	return d.appendFormatted(out), nil
}

// UnmarshalText parses a canonical decimal string into d.
func (d *Decimal) UnmarshalText(text []byte) error {
	if d == nil {
		return fmt.Errorf("%w: nil decimal receiver", ErrInvalidDecimal)
	}
	parsed, err := ParseDecimal(string(text))
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// MarshalJSON encodes d as a JSON string to preserve exact fixed-point precision across JavaScript clients.
func (d Decimal) MarshalJSON() ([]byte, error) {
	out := make([]byte, 0, decimalFmtBufSize)
	out = append(out, '"')
	out = d.appendFormatted(out)
	out = append(out, '"')
	return out, nil
}

// UnmarshalJSON accepts either a JSON string ("12.34") or an RFC 8259 JSON number (12.34).
func (d *Decimal) UnmarshalJSON(data []byte) error {
	if d == nil {
		return fmt.Errorf("%w: nil decimal receiver", ErrInvalidDecimal)
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "null" {
		*d = Decimal{}
		return nil
	}
	if len(trimmed) >= decimalHalfDiv && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidDecimal, err)
		}
		parsed, err := ParseDecimal(s)
		if err != nil {
			return err
		}
		*d = parsed
		return nil
	}
	// RFC 8259 §6: bare JSON numbers cannot carry a leading '+'.
	if strings.HasPrefix(trimmed, "+") {
		return fmt.Errorf("%w: leading plus not allowed in JSON number %q", ErrInvalidDecimal, trimmed)
	}
	parsed, err := ParseDecimal(trimmed)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// Value implements [database/sql/driver.Valuer], returning the canonical decimal string for lossless SQL storage.
func (d Decimal) Value() (driver.Value, error) {
	return d.String(), nil
}

// Scan implements sql.Scanner for string, []byte, int64, and float64 database values.
func (d *Decimal) Scan(src any) error {
	if d == nil {
		return fmt.Errorf("%w: nil decimal receiver", ErrInvalidDecimal)
	}
	switch v := src.(type) {
	case nil:
		*d = Decimal{}
		return nil
	case string:
		parsed, err := ParseDecimal(v)
		if err != nil {
			return err
		}
		*d = parsed
		return nil
	case []byte:
		parsed, err := ParseDecimal(string(v))
		if err != nil {
			return err
		}
		*d = parsed
		return nil
	case int64:
		parsed, err := DecimalFromInt(v)
		if err != nil {
			return err
		}
		*d = parsed
		return nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: non-finite float64 %v", ErrInvalidDecimal, v)
		}
		// Format with full precision (-1) so ParseDecimal applies half-away-from-zero
		// rounding consistently instead of FormatFloat's banker's rounding.
		parsed, err := ParseDecimal(strconv.FormatFloat(v, 'f', -1, 64))
		if err != nil {
			return err
		}
		*d = parsed
		return nil
	default:
		return fmt.Errorf("%w: unsupported sql scan type %T", ErrInvalidDecimal, src)
	}
}
