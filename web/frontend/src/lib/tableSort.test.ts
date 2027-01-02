import { describe, expect, it } from 'vitest';
import {
  compareTableCells,
  extractCompanyCode,
  parseSortableTimestamp,
  shouldAutoHydrate
} from './tableSort';

describe('table sorting & dynamic auto-hydration helpers', () => {
  it('parses ISO, German, and US dates chronologically', () => {
    const isoOlder = parseSortableTimestamp('2024-03-09')!;
    const isoNewer = parseSortableTimestamp('2026-12-28')!;
    expect(isoOlder).toBeLessThan(isoNewer);

    // German DD.MM.YYYY: 09.03.2024 must sort BEFORE 01.01.2026 (even though "09" > "01" lexicographically)
    expect(compareTableCells('09.03.2024', '01.01.2026', 'date')).toBeLessThan(0);
    // US MM/DD/YYYY: 12/28/2024 must sort BEFORE 01/02/2026
    expect(compareTableCells('12/28/2024', '01/02/2026', 'date')).toBeLessThan(0);
  });

  it('compares currency and unit numbers numerically rather than lexicographically', () => {
    expect(compareTableCells('€99.50', '€620.45', 'number')).toBeLessThan(0);
    expect(compareTableCells('9.5 kg', '12.58 kg', 'text')).toBeLessThan(0);
  });

  it('hydrates remaining pages on active sort or when active filter yields fewer rows than viewport', () => {
    // Active reverse sort while more pages exist -> must hydrate!
    expect(
      shouldAutoHydrate({
        hasMore: true,
        loadingMore: false,
        loadedCount: 200,
        visibleCount: 200,
        minViewportRows: 20,
        hasActiveSort: true,
        hasActiveFilter: false
      })
    ).toBe(true);

    // Active obscure filter yielding 0 matches on first page -> must keep hydrating!
    expect(
      shouldAutoHydrate({
        hasMore: true,
        loadingMore: false,
        loadedCount: 200,
        visibleCount: 0,
        minViewportRows: 20,
        hasActiveSort: false,
        hasActiveFilter: true
      })
    ).toBe(true);

    // Active filter already filled viewport (25 >= 20) -> stop auto-hydrating until user scrolls
    expect(
      shouldAutoHydrate({
        hasMore: true,
        loadingMore: false,
        loadedCount: 400,
        visibleCount: 25,
        minViewportRows: 20,
        hasActiveSort: false,
        hasActiveFilter: true
      })
    ).toBe(false);

    // Stops at safety cap or while already loading
    expect(
      shouldAutoHydrate({
        hasMore: true,
        loadingMore: true,
        loadedCount: 200,
        visibleCount: 0,
        minViewportRows: 20,
        hasActiveSort: true,
        hasActiveFilter: true
      })
    ).toBe(false);
    expect(
      shouldAutoHydrate({
        hasMore: true,
        loadingMore: false,
        loadedCount: 10000,
        visibleCount: 0,
        minViewportRows: 20,
        hasActiveSort: true,
        hasActiveFilter: true
      })
    ).toBe(false);
  });

  it('extracts company codes from formatted facet labels', () => {
    expect(extractCompanyCode('Example GmbH (318)')).toBe('318');
    expect(extractCompanyCode('319')).toBe('319');
    expect(extractCompanyCode('')).toBe('');
  });
});
