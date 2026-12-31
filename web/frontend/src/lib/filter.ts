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
}

export function matchesColumnFilter(value: string, filter: ColumnFilterState | undefined): boolean {
  if (!filter) return true;
  const hasSelected = filter.selected.length > 0;
  const hasPattern = filter.pattern.trim().length > 0;
  if (!hasSelected && !hasPattern) return true;
  if (hasSelected && !filter.selected.includes(value)) return false;
  if (hasPattern && !matchesWildcard(value, filter.pattern)) return false;
  return true;
}

export function isColumnFilterActive(filter: ColumnFilterState | undefined): boolean {
  if (!filter) return false;
  return filter.selected.length > 0 || filter.pattern.trim().length > 0;
}
