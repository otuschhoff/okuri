import { afterEach, describe, expect, it } from 'vitest';
import {
  formatDate,
  formatDateTime,
  getEffectiveDateFormat,
  setGlobalDateFormat,
  setUserDateFormatPref
} from './dateformat.svelte';

describe('WebGUI dateformat store & formatters', () => {
  afterEach(() => {
    setGlobalDateFormat('iso');
    setUserDateFormatPref('default');
  });

  it('formats date-only and UTC-midnight values consistently across all presets without timezone drift', () => {
    expect(formatDate('2026-12-15', 'iso')).toBe('2026-12-15');
    expect(formatDate('2026-12-15', 'de')).toBe('15.12.2026');
    expect(formatDate('2026-12-15', 'us')).toBe('12/15/2026');
    expect(formatDate('2026-12-15T00:00:00Z', 'de')).toBe('15.12.2026');
    expect(formatDateTime('2026-12-15', 'de')).toBe('15.12.2026');
    expect(formatDateTime('2026-12-15T00:00:00.000Z', 'iso')).toBe('2026-12-15');
    expect(formatDate('')).toBe('—');
  });

  it('formats full timestamps per preset (24h for ISO/EU, 12h AM/PM for US)', () => {
    // Use local constructor string without Z so local time is deterministic across CI timezones.
    const iso = formatDateTime('2026-12-15T13:05:00', 'iso');
    const de = formatDateTime('2026-12-15T13:05:00', 'de');
    const us = formatDateTime('2026-12-15T13:05:00', 'us');
    expect(iso).toBe('2026-12-15 13:05');
    expect(de).toBe('15.12.2026 13:05');
    expect(us).toBe('12/15/2026 1:05 PM');
  });

  it('falls back to global default unless user explicitly overrides', () => {
    setGlobalDateFormat('de');
    setUserDateFormatPref('default');
    expect(getEffectiveDateFormat()).toBe('de');
    expect(formatDate('2026-12-15')).toBe('15.12.2026');

    setUserDateFormatPref('us');
    expect(getEffectiveDateFormat()).toBe('us');
    expect(formatDate('2026-12-15')).toBe('12/15/2026');

    setUserDateFormatPref('default');
    expect(getEffectiveDateFormat()).toBe('de');
  });
});
