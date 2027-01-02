export interface DecimalParts {
  /** Leading sign/currency symbol + integer digits before the decimal separator. */
  intPart: string;
  /** Decimal separator + fractional digits (e.g. ".00001" or ",50"), or "" for integers. */
  fracPart: string;
  /** Trailing unit/currency/symbol including any separating whitespace (e.g. " kg", "%", "×"). */
  suffix: string;
}

export interface DecimalColumnLayout {
  aligned: boolean;
  maxFracChars: number;
  maxSuffixChars: number;
}

const DATE_RE = /^\d{4}-\d{2}-\d{2}|\d{2}\.\d{2}\.\d{4}|\d{2}\/\d{2}\/\d{4}/;
const NUMERIC_CELL_RE = /^([€$£¥+-]?\s*)(\d[\d.,\s]*\d|\d)((?:\s*(?:[%×€$£¥]|[A-Za-z]{1,6}))?)$/;
const GROUPED_THOUSANDS_DOT_RE = /^\d{1,3}(?:\.\d{3})+(?:,\d+)?$/;
const GROUPED_THOUSANDS_COMMA_RE = /^\d{1,3}(?:,\d{3})+(?:\.\d+)?$/;
const GROUPED_THOUSANDS_SPACE_RE = /^\d{1,3}(?:\s\d{3})+(?:[.,]\d+)?$/;
const PLAIN_NUMBER_RE = /^\d+(?:[.,]\d+)?$/;

/**
 * Splits a formatted numeric/currency/unit cell into integer, fractional, and
 * trailing-suffix parts so a column can align every real or imaginary decimal
 * separator on the same vertical axis.
 *
 * Returns null for non-numeric strings, placeholders ("—"), identifiers ("#894"),
 * dates, dimensions ("450 × 440 × 420 mm"), or multi-dot codes ("8542.31.90").
 */
export function splitDecimalParts(raw: string | number | undefined): DecimalParts | null {
  if (raw === undefined || raw === null) return null;
  const s = typeof raw === 'number' ? (Number.isFinite(raw) ? String(raw) : '') : raw.trim();
  if (!s || s === '—' || s === '-' || s.startsWith('#')) return null;
  if (DATE_RE.test(s)) return null;
  if (s.includes('×') && /\d\s*×\s*\d/.test(s)) return null;

  const m = NUMERIC_CELL_RE.exec(s);
  if (!m) return null;

  const prefix = m[1];
  const numToken = m[2].trim();
  const suffix = m[3];

  const validNumShape =
    PLAIN_NUMBER_RE.test(numToken) ||
    GROUPED_THOUSANDS_COMMA_RE.test(numToken) ||
    GROUPED_THOUSANDS_DOT_RE.test(numToken) ||
    GROUPED_THOUSANDS_SPACE_RE.test(numToken);
  if (!validNumShape) return null;

  const decIdx = findDecimalSeparatorIndex(numToken);
  if (decIdx < 0) {
    return {
      intPart: prefix + numToken,
      fracPart: '',
      suffix
    };
  }
  return {
    intPart: prefix + numToken.slice(0, decIdx),
    fracPart: numToken.slice(decIdx),
    suffix
  };
}

function findDecimalSeparatorIndex(numToken: string): number {
  const firstDot = numToken.indexOf('.');
  const lastDot = numToken.lastIndexOf('.');
  const firstComma = numToken.indexOf(',');
  const lastComma = numToken.lastIndexOf(',');

  const hasDot = firstDot >= 0;
  const hasComma = firstComma >= 0;

  if (hasDot && hasComma) {
    if (lastDot > lastComma) {
      // English style: "1,234.56" -> dot must appear only once after all commas
      return firstDot === lastDot ? lastDot : -1;
    }
    // European style: "1.234,56" -> comma must appear only once after all dots
    return firstComma === lastComma ? lastComma : -1;
  }

  if (hasDot) {
    // Multiple dots ("1.234.567") are thousands separators; a single dot ("1.2", "0.00001") is decimal.
    return firstDot === lastDot ? lastDot : -1;
  }

  if (hasComma) {
    // Multiple commas ("1,234,567") are English thousands separators.
    if (firstComma !== lastComma) return -1;
    const before = numToken.slice(0, lastComma);
    const after = numToken.slice(lastComma + 1);
    // "1,234" / "12,345" (non-zero 1..3 digits + 3 digits) is English thousands grouping.
    if (after.length === 3 && before.length >= 1 && before.length <= 3 && !before.startsWith('0')) {
      return -1;
    }
    return lastComma;
  }

  return -1;
}

/**
 * Computes column-wide fractional and suffix character widths across all
 * formatted cells in a column so every real or imaginary decimal separator
 * locks onto the exact same horizontal position.
 */
export function computeDecimalColumnLayout(values: readonly string[]): DecimalColumnLayout {
  let nonEmpty = 0;
  let parsed = 0;
  let maxFracChars = 0;
  let maxSuffixChars = 0;

  for (const raw of values) {
    const trimmed = (raw ?? '').trim();
    if (!trimmed || trimmed === '—' || trimmed === '-') continue;
    nonEmpty++;
    const parts = splitDecimalParts(trimmed);
    if (!parts) continue;
    parsed++;
    if (parts.fracPart.length > maxFracChars) {
      maxFracChars = parts.fracPart.length;
    }
    if (parts.suffix.length > maxSuffixChars) {
      maxSuffixChars = parts.suffix.length;
    }
  }

  if (parsed === 0 || parsed * 2 < nonEmpty) {
    return { aligned: false, maxFracChars: 0, maxSuffixChars: 0 };
  }
  return { aligned: true, maxFracChars, maxSuffixChars };
}
