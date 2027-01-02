import { describe, expect, it } from 'vitest';
import { extractDateISO, isColumnFilterActive, matchesColumnFilter, matchesWildcard } from './filter';

describe('wildcard and multi-choice column filtering', () => {
  it('supports plain substring matching when no wildcards are present', () => {
    expect(matchesWildcard('Germany (DE)', 'germ')).toBe(true);
    expect(matchesWildcard('Germany (DE)', 'japan')).toBe(false);
  });

  it('supports * and ? wildcard patterns case-insensitively', () => {
    expect(matchesWildcard('Germany (DE)', 'ger*')).toBe(true);
    expect(matchesWildcard('Germany (DE)', '*de)')).toBe(true);
    expect(matchesWildcard('894', '89?')).toBe(true);
    expect(matchesWildcard('8940', '89?')).toBe(false);
    expect(matchesWildcard('Open (O)', 'open (?)')).toBe(true);
  });

  it('combines multi-choice selection and wildcard pattern cleanly', () => {
    expect(matchesColumnFilter('Germany (DE)', { pattern: '', selected: ['Germany (DE)', 'France (FR)'] })).toBe(true);
    expect(matchesColumnFilter('Japan (JP)', { pattern: '', selected: ['Germany (DE)', 'France (FR)'] })).toBe(false);
    expect(matchesColumnFilter('Germany (DE)', { pattern: 'ger*', selected: ['Germany (DE)'] })).toBe(true);
    expect(matchesColumnFilter('France (FR)', { pattern: 'ger*', selected: ['France (FR)'] })).toBe(false);
  });

  it('filters inclusive from/to date ranges across ISO, German, and US formatted dates', () => {
    expect(extractDateISO('2026-12-28 14:30')).toBe('2026-12-28');
    expect(extractDateISO('28.12.2026 14:30')).toBe('2026-12-28');
    expect(extractDateISO('12/28/2026')).toBe('2026-12-28');
    expect(extractDateISO('—')).toBeNull();

    const range = { pattern: '', selected: [], dateFrom: '2026-12-01', dateTo: '2026-12-31' };
    expect(isColumnFilterActive(range)).toBe(true);
    expect(matchesColumnFilter('2026-12-15', range)).toBe(true);
    expect(matchesColumnFilter('15.12.2026 09:00', range)).toBe(true);
    expect(matchesColumnFilter('12/31/2026', range)).toBe(true);
    expect(matchesColumnFilter('2026-11-30', range)).toBe(false);
    expect(matchesColumnFilter('01.01.2027', range)).toBe(false);
    expect(matchesColumnFilter('—', range)).toBe(false);
  });
});
