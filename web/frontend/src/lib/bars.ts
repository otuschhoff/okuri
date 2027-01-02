export type CostBarTone = 'best' | 'moderate' | 'high' | 'extreme';

const ID_COL_RE = /(?:^|[_\s-])(id|no|nr|number|num|code|zip|postal|consignment|shipment|order|account|kvno|item_?number|hs)(?:$|[_\s-])/i;
const GRAPHABLE_TEXT_COL_RE = /(?:^|[_\s-])(weight|gross|tare|price|cost|total|value|amount|count|units|shipments|tariffs|zones|events|qty|quantity|actions|size)(?:$|[_\s-])/i;

/**
 * Extracts a positive finite numeric magnitude from formatted numeric, currency,
 * or weight table cells (e.g. "1,234.50", "€620.45", "182.9 kg", "40.45 EUR").
 * Rejects identifier tokens like "#894", dates, and empty/dash placeholders.
 */
export function parseCellMagnitude(raw: string | number | undefined): number | null {
  if (raw === undefined || raw === null) return null;
  if (typeof raw === 'number') {
    return Number.isFinite(raw) && raw >= 0 ? raw : null;
  }
  const s = raw.trim();
  if (!s || s === '—' || s === '-' || s.startsWith('#')) return null;
  // Reject ISO/EU/US dates & timestamps
  if (/^\d{4}-\d{2}-\d{2}|\d{2}\.\d{2}\.\d{4}|\d{2}\/\d{2}\/\d{4}/.test(s)) return null;
  // Reject dimension strings ("450 × 440 × 420 mm")
  if (s.includes('×') || /\d+\s*x\s*\d+/i.test(s)) return null;

  // Strip currency symbols, ISO codes, trailing units (kg, g, pcs, ×, %)
  const stripped = s
    .replace(/[€$£¥]/g, '')
    .replace(/\b(?:EUR|USD|GBP|CHF|JPY|CNY|KRW|kg|g|mm|cm|pcs|ea|st)\b/gi, '')
    .replace(/[×%]/g, '')
    .trim();
  if (!stripped) return null;

  // Normalize thousands/decimal separators ("1,234.56" or "1.234,56" or "1,234")
  let normalized = stripped.replace(/\s+/g, '');
  const lastComma = normalized.lastIndexOf(',');
  const lastDot = normalized.lastIndexOf('.');
  if (lastComma >= 0 && lastDot >= 0) {
    normalized = lastDot > lastComma ? normalized.replace(/,/g, '') : normalized.replace(/\./g, '').replace(',', '.');
  } else if (lastComma >= 0) {
    const afterComma = normalized.slice(lastComma + 1);
    normalized = afterComma.length === 3 && /^\d{3}$/.test(afterComma)
      ? normalized.replace(/,/g, '')
      : normalized.replace(',', '.');
  }

  if (!/^-?\d+(?:\.\d+)?$/.test(normalized)) return null;
  const n = Number.parseFloat(normalized);
  return Number.isFinite(n) && n >= 0 ? n : null;
}

/**
 * Determines whether a TblxTable column represents a continuous numeric magnitude
 * (counts, weights, prices, percentages) rather than an identifier (ID, Shipment #).
 */
export function isGraphableColumn(key: string, header: string, kind: string): boolean {
  if (kind === 'date' || kind === 'status' || kind === 'carrier' || kind === 'package') {
    return false;
  }
  const combined = `${key} ${header}`.trim();
  if (ID_COL_RE.test(combined)) {
    return false;
  }
  if (kind === 'number' || kind === 'percent' || kind === 'bytes' || kind === 'graph') {
    return true;
  }
  return GRAPHABLE_TEXT_COL_RE.test(combined);
}

/**
 * Computes a zero-anchored bar width percentage [0..100] where 0 maps to 0%
 * and `maxValue` maps to 100%.
 */
export function computeBarPct(value: number, maxValue: number): number {
  if (!Number.isFinite(value) || !Number.isFinite(maxValue) || value <= 0 || maxValue <= 0) {
    return 0;
  }
  return Math.max(0, Math.min(100, Math.round((value / maxValue) * 1000) / 10));
}

/**
 * Classifies a carrier quote's cost relative to the cheapest eligible option:
 * - best:     within +25% of cheapest (sage green)
 * - moderate: 1.25× .. 2.0× cheapest (steel blue)
 * - high:     2.0× .. 3.0× cheapest (warm ochre)
 * - extreme:  > 3.0× cheapest (muted rose)
 */
export function classifyCostRatio(cost: number, minCost: number): CostBarTone {
  if (!Number.isFinite(cost) || !Number.isFinite(minCost) || minCost <= 0) {
    return 'moderate';
  }
  const ratio = cost / minCost;
  if (ratio <= 1.25) return 'best';
  if (ratio <= 2.0) return 'moderate';
  if (ratio <= 3.0) return 'high';
  return 'extreme';
}

export function costToneColors(tone: CostBarTone): { bar: string; text: string } {
  switch (tone) {
    case 'best':
      return { bar: '#3F7A5A', text: '#2D6A4F' };
    case 'moderate':
      return { bar: '#41638F', text: 'var(--text-main)' };
    case 'high':
      return { bar: '#C27803', text: '#B45309' };
    case 'extreme':
      return { bar: '#B44343', text: '#B44343' };
  }
}
