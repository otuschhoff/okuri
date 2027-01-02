import { parseCellMagnitude } from './bars';

/**
 * Parses ISO ("2026-12-15", "2026-12-15 14:30:00", "2026-12-15T14:30:00Z"),
 * German ("15.12.2026", "15.12.2026 14:30"), and US ("12/15/2026", "12/15/2026 14:30")
 * date/timestamp strings into UTC epoch milliseconds for accurate chronological sorting.
 */
export function parseSortableTimestamp(raw: string | undefined): number | null {
  const s = (raw ?? '').trim();
  if (!s || s === '—' || s === '-') return null;

  // ISO: YYYY-MM-DD[T| ]HH:MM[:SS]
  const iso = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2}))?)?/.exec(s);
  if (iso) {
    return Date.UTC(
      Number(iso[1]),
      Number(iso[2]) - 1,
      Number(iso[3]),
      iso[4] ? Number(iso[4]) : 0,
      iso[5] ? Number(iso[5]) : 0,
      iso[6] ? Number(iso[6]) : 0
    );
  }

  // German: DD.MM.YYYY[ HH:MM[:SS]]
  const de = /^(\d{2})\.(\d{2})\.(\d{4})(?:\s+(\d{2}):(\d{2})(?::(\d{2}))?)?$/.exec(s);
  if (de) {
    return Date.UTC(
      Number(de[3]),
      Number(de[2]) - 1,
      Number(de[1]),
      de[4] ? Number(de[4]) : 0,
      de[5] ? Number(de[5]) : 0,
      de[6] ? Number(de[6]) : 0
    );
  }

  // US: MM/DD/YYYY[ HH:MM[:SS]]
  const us = /^(\d{2})\/(\d{2})\/(\d{4})(?:\s+(\d{2}):(\d{2})(?::(\d{2}))?)?$/.exec(s);
  if (us) {
    return Date.UTC(
      Number(us[3]),
      Number(us[1]) - 1,
      Number(us[2]),
      us[4] ? Number(us[4]) : 0,
      us[5] ? Number(us[5]) : 0,
      us[6] ? Number(us[6]) : 0
    );
  }

  return null;
}

/**
 * Compares two formatted table cells chronologically (for date columns),
 * numerically (for numbers/currencies/weights), or via natural locale collation.
 */
export function compareTableCells(a: string, b: string, kind?: string): number {
  const av = (a ?? '').trim();
  const bv = (b ?? '').trim();
  const aEmpty = !av || av === '—' || av === '-';
  const bEmpty = !bv || bv === '—' || bv === '-';
  if (aEmpty && bEmpty) return 0;
  if (aEmpty) return -1;
  if (bEmpty) return 1;

  if (kind === 'date') {
    const at = parseSortableTimestamp(av);
    const bt = parseSortableTimestamp(bv);
    if (at !== null && bt !== null) {
      return at - bt;
    }
  }

  const an = parseCellMagnitude(av);
  const bn = parseCellMagnitude(bv);
  if (an !== null && bn !== null) {
    return an - bn;
  }

  return av.localeCompare(bv, undefined, { numeric: true, sensitivity: 'base' });
}

export interface AutoHydrateInput {
  hasMore: boolean;
  loadingMore: boolean;
  loadedCount: number;
  visibleCount: number;
  minViewportRows: number;
  hasActiveSort: boolean;
  hasActiveFilter: boolean;
  maxAutoHydrateRows?: number;
}

export const DEFAULT_MAX_AUTO_HYDRATE_ROWS = 10_000;

/**
 * Decides whether a paginated table must fetch the next page immediately rather
 * than waiting for an IntersectionObserver transition.
 *
 * Necessary when:
 * 1. A client-side sort is active — partial-page sorting cannot find true
 *    minimum/maximum rows (e.g. oldest date in reverse sort).
 * 2. An active filter narrows visible rows below viewport capacity — otherwise
 *    the scroll sentinel remains permanently intersecting and never re-fires.
 */
export function shouldAutoHydrate(input: AutoHydrateInput): boolean {
  const cap = input.maxAutoHydrateRows ?? DEFAULT_MAX_AUTO_HYDRATE_ROWS;
  if (!input.hasMore || input.loadingMore || input.loadedCount >= cap) {
    return false;
  }
  if (input.hasActiveSort) {
    return true;
  }
  if (input.hasActiveFilter && input.visibleCount < input.minViewportRows) {
    return true;
  }
  if (!input.hasActiveFilter && input.loadedCount > 0 && input.visibleCount < input.minViewportRows) {
    return true;
  }
  return false;
}

/**
 * Extracts a sender company code from formatted facet labels like "Example GmbH (318)"
 * or raw codes like "318".
 */
export function extractCompanyCode(label: string): string {
  const s = (label ?? '').trim();
  if (!s) return '';
  const m = /\(([^()]+)\)\s*$/.exec(s);
  return m ? m[1].trim() : s;
}
