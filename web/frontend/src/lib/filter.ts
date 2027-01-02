/**
 * Matches value against a case-insensitive pattern supporting '*' (any chars)
 * and '?' (single char) wildcards. Patterns without wildcards perform a
 * fast case-insensitive substring check.
 */
export function matchesWildcard(value: string, pattern: string): boolean {
  const p = pattern.trim().toLowerCase();
  if (!p) return true;
  const v = value.toLowerCase();
  if (!p.includes('*') && !p.includes('?')) {
    return v.includes(p);
  }
  const escaped = p.replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*').replace(/\?/g, '.');
  try {
    return new RegExp(`^${escaped}$`).test(v);
  } catch {
    return v.includes(p);
  }
}

export interface ColumnFilterState {
  pattern: string;
  selected: string[];
  dateFrom?: string;
  dateTo?: string;
}

/**
 * Extracts a canonical ISO date ("YYYY-MM-DD") from ISO ("2026-12-15",
 * "2026-12-15 14:30", "2026-12-15T14:30:00Z"), German ("15.12.2026"),
 * or US ("12/15/2026") date strings. Returns null when not parseable.
 */
export function extractDateISO(raw: string | undefined): string | null {
  const s = (raw ?? '').trim();
  if (!s || s === '—' || s === '-') return null;

  const iso = /^(\d{4})-(\d{2})-(\d{2})(?:$|[T\s])/.exec(s);
  if (iso) {
    return `${iso[1]}-${iso[2]}-${iso[3]}`;
  }

  const de = /^(\d{2})\.(\d{2})\.(\d{4})(?:$|\s)/.exec(s);
  if (de) {
    return `${de[3]}-${de[2]}-${de[1]}`;
  }

  const us = /^(\d{2})\/(\d{2})\/(\d{4})(?:$|\s)/.exec(s);
  if (us) {
    return `${us[3]}-${us[1]}-${us[2]}`;
  }

  return null;
}

export function matchesColumnFilter(value: string, filter: ColumnFilterState | undefined): boolean {
  if (!filter) return true;
  const hasSelected = filter.selected.length > 0;
  const hasPattern = filter.pattern.trim().length > 0;
  const from = (filter.dateFrom ?? '').trim();
  const to = (filter.dateTo ?? '').trim();
  const hasDateRange = from.length > 0 || to.length > 0;
  if (!hasSelected && !hasPattern && !hasDateRange) return true;
  if (hasDateRange) {
    const iso = extractDateISO(value);
    if (!iso) return false;
    if (from && iso < from) return false;
    if (to && iso > to) return false;
  }
  if (hasSelected && !filter.selected.includes(value)) return false;
  if (hasPattern && !matchesWildcard(value, filter.pattern)) return false;
  return true;
}

export function isColumnFilterActive(filter: ColumnFilterState | undefined): boolean {
  if (!filter) return false;
  return (
    filter.selected.length > 0 ||
    filter.pattern.trim().length > 0 ||
    Boolean(filter.dateFrom?.trim()) ||
    Boolean(filter.dateTo?.trim())
  );
}
