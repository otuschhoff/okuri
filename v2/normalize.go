// Package v2 implements okuri's normalized, deduplicated post-cutover SQLite
// schema (okuri-v2.db), deterministic projection from legacy MSSQL/SQLite
// tables, customer data-hygiene heuristics, and fast v2 read repositories.
package v2

import (
	"slices"
	"strings"
	"unicode"
)

const (
	preferredMixedCaseBonus = 10
	maxDisplayLenBonus      = 80
)

// NormalizeCountryISO2 maps legacy country strings (ISO alpha-2, ISO alpha-3,
// European vehicle oval codes, German DESTATIS 3-digit numeric codes, and
// common English/German country names) to canonical uppercase ISO 3166-1 alpha-2.
func NormalizeCountryISO2(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if mapped, ok := countryAliases()[s]; ok {
		return mapped
	}
	trimmedZeros := strings.TrimLeft(s, "0")
	if trimmedZeros != "" && trimmedZeros != s {
		if mapped, ok := countryAliases()[trimmedZeros]; ok {
			return mapped
		}
	}
	if len(s) == 2 && isASCIIAlpha(s[0]) && isASCIIAlpha(s[1]) {
		return s
	}
	if len(s) == 1 {
		return ""
	}
	return s
}

// NormalizeUnitCode maps legacy tEx / SAP / German unit-of-measure codes
// (e.g. "ST", "stk", "000", "003", "070", "Kt") to canonical uppercase unit codes
// ("PCS", "M", "KG", "G", "L", "ML", "PKG", "CTN", "PAL", "BAG", "BTL", "SET", "PR", ...).
func NormalizeUnitCode(raw string) string {
	s := strings.ToUpper(strings.TrimRight(strings.TrimSpace(raw), "."))
	switch s {
	case "", "047", "092", "765":
		return ""
	case "0", "000", "001", "002", "005", "010", "036", "ST", "STK", "STM",
		"EA", "PC", "PCS", "PIECE", "PIECES", "STÜCK", "STUECK":
		return "PCS"
	case "003", "004", "006", "008", "020", "20", "M", "METER", "METRE":
		return "M"
	case "10", "KG", "KILOGRAM", "KILOGRAMM":
		return "KG"
	case "011", "G", "GRAM", "GRAMM":
		return "G"
	case "L", "LITER", "LITRE":
		return "L"
	case "026", "ML", "MILLILITER":
		return "ML"
	case "025", "080", "PCK", "PKG", "PACK", "PACKUNG":
		return "PKG"
	case "070", "KRT", "KT", "CRT", "KTN", "KARTON", "BOX":
		return "CTN"
	case "091", "PAL", "PALETTE", "PALETTE(N)":
		return "PAL"
	case "012", "BTL", "BEUTEL", "BAG":
		return "BAG"
	case "009", "FL", "BO", "FLASCHE", "BOTTLE":
		return "BTL"
	case "013", "SAT", "SATZ", "SET":
		return "SET"
	case "030", "PA", "PAAR", "PAIR", "PR":
		return "PR"
	case "031", "PCM", "MODULE", "MODUL":
		return "MOD"
	case "032", "STE", "PCE", "ERWEITERUNGEN":
		return "EXT"
	case "007", "TFL", "TAFEL", "SHEET":
		return "SHT"
	case "140", "KAN", "KANISTER", "CANISTER":
		return "CAN"
	case "HRS", "HR", "H", "STD", "HOURS":
		return "H"
	case "100", "X", "MAL":
		return "X"
	default:
		return s
	}
}

func isASCIIAlpha(b byte) bool {
	return b >= 'A' && b <= 'Z'
}

func countryAliases() map[string]string {
	return map[string]string{
		"D": "DE", "A": "AT", "F": "FR", "H": "HU", "B": "BE",
		"I": "IT", "N": "NO", "S": "SE", "J": "JP", "E": "ES",
		"L": "LU", "P": "PT", "SLO": "SI", "CDN": "CA",
		"USA": "US", "UK": "GB", "GB-NI": "GB", "GBR": "GB",
		"PRC": "CN", "CHN": "CN", "ROC": "TW", "RC": "TW", "TWN": "TW",
		"DEU": "DE", "GER": "DE", "AUT": "AT", "CHE": "CH",
		"FRA": "FR", "ITA": "IT", "ESP": "ES", "NLD": "NL",
		"BEL": "BE", "SWE": "SE", "NOR": "NO", "DNK": "DK",
		"FIN": "FI", "IRL": "IE", "POL": "PL", "CZE": "CZ",
		"SVK": "SK", "HUN": "HU", "ROU": "RO", "BGR": "BG",
		"HRV": "HR", "SVN": "SI", "PRT": "PT", "GRC": "GR",
		"TUR": "TR", "RUS": "RU", "UKR": "UA", "JPN": "JP",
		"KOR": "KR", "IND": "IN", "AUS": "AU", "NZL": "NZ",
		"CAN": "CA", "MEX": "MX", "BRA": "BR", "ARG": "AR",
		"UAE": "AE", "ARE": "AE", "SAU": "SA", "KWT": "KW",
		"ISR": "IL", "SGP": "SG", "HKG": "HK", "MYS": "MY",
		"THA": "TH", "VNM": "VN", "ZAF": "ZA",
		"11": "ES", "28": "NO", "37": "LI", "38": "AT", "39": "CH",
		"52": "TR", "94": "HR", "400": "US", "416": "GT", "508": "BR", "800": "AU",
		"GERMANY": "DE", "DEUTSCHLAND": "DE",
		"AUSTRIA": "AT", "ÖSTERREICH": "AT", "OESTERREICH": "AT",
		"SWITZERLAND": "CH", "SCHWEIZ": "CH",
		"FRANCE": "FR", "FRANKREICH": "FR",
		"ITALY": "IT", "ITALIEN": "IT",
		"SPAIN": "ES", "SPANIEN": "ES",
		"NETHERLANDS": "NL", "NIEDERLANDE": "NL",
		"UNITED KINGDOM": "GB", "GROSSBRITANNIEN": "GB", "GREAT BRITAIN": "GB",
		"UNITED STATES": "US", "UNITED STATES OF AMERICA": "US",
		"JAPAN": "JP", "CHINA": "CN", "SOUTH KOREA": "KR", "KOREA": "KR",
	}
}

// IsJunkCustomer reports whether a raw bAddress customer row is a non-sensical,
// placeholder, or test entry that should be excluded from the clean v2_customers table.
// Legitimate companies containing "test" as a substring (e.g. "Advantest Europe GmbH")
// and short real acronyms (e.g. "FDI", "HWÖ") are preserved.
func IsJunkCustomer(name, street, zip, city string) bool {
	n := strings.TrimSpace(name)
	if n == "" || !hasLetter(n) {
		return true
	}

	nFold := foldText(n)
	sFold := foldText(street)
	zFold := foldText(zip)
	cFold := foldText(city)

	for _, bad := range []string{
		"testkunde", "test kunde", "testfirma", "test adresse", "testadresse",
		"test parcel", "test empfaenger", "dummy", "xxx",
	} {
		if strings.Contains(nFold, bad) {
			return true
		}
	}
	if hasStandaloneWord(nFold, "test") {
		return true
	}
	if strings.Contains(sFold, "teststr") || strings.Contains(sFold, "test str") {
		return true
	}
	if zFold == "plz" || cFold == "ort" || strings.Contains(cFold, "testort") || strings.Contains(cFold, "test ort") {
		return true
	}
	return false
}

// CanonicalCustomerKey builds a normalized deduplication key that coalesces rows
// differing only in casing, whitespace, punctuation, German umlauts/eszett,
// street suffix abbreviations ("Strasse"/"Straße"/"Str."), or country code aliases.
func CanonicalCustomerKey(name, street, zip, city, country string) string {
	n := foldText(name)
	st := normalizeStreet(street)
	z := normalizeZip(zip)
	c := foldText(city)
	co := NormalizeCountryISO2(country)
	return n + "|" + st + "|" + z + "|" + c + "|" + co
}

// ChoosePreferredDisplay picks the cleaner human-readable display string when
// coalescing multiple raw variants (preferring mixed-case over ALL-CAPS or all-lowercase).
func ChoosePreferredDisplay(current, candidate string) string {
	cur := collapseSpaces(current)
	cand := collapseSpaces(candidate)
	if cur == "" {
		return cand
	}
	if cand == "" {
		return cur
	}
	if displayQualityScore(cand) > displayQualityScore(cur) {
		return cand
	}
	return cur
}

func displayQualityScore(s string) int {
	hasUpper, hasLower := false, false
	for _, r := range s {
		if unicode.IsUpper(r) {
			hasUpper = true
		} else if unicode.IsLower(r) {
			hasLower = true
		}
	}
	score := 0
	if hasUpper && hasLower {
		score += preferredMixedCaseBonus
	}
	if len(s) > 0 && len(s) <= maxDisplayLenBonus {
		score++
	}
	return score
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func hasStandaloneWord(folded, word string) bool {
	return slices.Contains(strings.Fields(folded), word)
}

func foldText(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	repl := strings.NewReplacer(
		"ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss",
		"é", "e", "è", "e", "ê", "e", "á", "a", "à", "a", "â", "a",
		"ó", "o", "ò", "o", "ô", "o", "ú", "u", "ù", "u", "û", "u",
		"ñ", "n", "ç", "c", "´", " ", "'", " ", "`", " ",
	)
	lower = repl.Replace(lower)
	var b strings.Builder
	b.Grow(len(lower))
	lastSpace := true
	for _, r := range lower {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func normalizeStreet(street string) string {
	f := foldText(street)
	f = strings.ReplaceAll(f, " strasse", "str")
	f = strings.ReplaceAll(f, "strasse", "str")
	f = strings.ReplaceAll(f, " str ", "str ")
	f = strings.TrimSuffix(f, " str")
	f = strings.ReplaceAll(f, " ", "")
	return f
}

func normalizeZip(zip string) string {
	z := strings.ToUpper(strings.TrimSpace(zip))
	if idx := strings.IndexByte(z, '-'); idx > 0 && idx <= 2 {
		prefix := z[:idx]
		allAlpha := true
		for i := range len(prefix) {
			if !isASCIIAlpha(prefix[i]) {
				allAlpha = false
				break
			}
		}
		if allAlpha {
			z = z[idx+1:]
		}
	}
	return strings.ReplaceAll(z, " ", "")
}
