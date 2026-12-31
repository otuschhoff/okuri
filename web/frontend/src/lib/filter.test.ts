import { describe, expect, it } from 'vitest';
import { matchesColumnFilter, matchesWildcard } from './filter';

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
});
