import { describe, expect, it } from 'vitest';
import { computeDecimalColumnLayout, splitDecimalParts } from './decimalAlign';

describe('decimal separator alignment helpers', () => {
  it('splits English decimal numbers and integers so 1.2 aligns with 0.00001 and 12', () => {
    expect(splitDecimalParts('1.2')).toEqual({ intPart: '1', fracPart: '.2', suffix: '' });
    expect(splitDecimalParts('0.00001')).toEqual({ intPart: '0', fracPart: '.00001', suffix: '' });
    expect(splitDecimalParts('12')).toEqual({ intPart: '12', fracPart: '', suffix: '' });
    expect(splitDecimalParts('1,234.50')).toEqual({ intPart: '1,234', fracPart: '.50', suffix: '' });
    expect(splitDecimalParts('1,234')).toEqual({ intPart: '1,234', fracPart: '', suffix: '' });
  });

  it('handles currency prefixes, units, and European decimal commas cleanly', () => {
    expect(splitDecimalParts('€620.45')).toEqual({ intPart: '€620', fracPart: '.45', suffix: '' });
    expect(splitDecimalParts('€1,192.98')).toEqual({ intPart: '€1,192', fracPart: '.98', suffix: '' });
    expect(splitDecimalParts('1.192,98 €')).toEqual({ intPart: '1.192', fracPart: ',98', suffix: ' €' });
    expect(splitDecimalParts('0,00001 kg')).toEqual({ intPart: '0', fracPart: ',00001', suffix: ' kg' });
    expect(splitDecimalParts('182.952 kg')).toEqual({ intPart: '182', fracPart: '.952', suffix: ' kg' });
    expect(splitDecimalParts('18×')).toEqual({ intPart: '18', fracPart: '', suffix: '×' });
  });

  it('rejects placeholders, IDs, dates, dimensions, and multi-dot HS codes', () => {
    expect(splitDecimalParts('—')).toBeNull();
    expect(splitDecimalParts('')).toBeNull();
    expect(splitDecimalParts('#894')).toBeNull();
    expect(splitDecimalParts('2026-12-15')).toBeNull();
    expect(splitDecimalParts('15.12.2026')).toBeNull();
    expect(splitDecimalParts('450 × 440 × 420 mm')).toBeNull();
    expect(splitDecimalParts('8542.31.90')).toBeNull();
    expect(splitDecimalParts('1–2 business days')).toBeNull();
  });

  it('computes column-wide maxFracChars and maxSuffixChars for vertical dot alignment', () => {
    const layout = computeDecimalColumnLayout(['1.2 kg', '0.00001 kg', '12 kg', '—']);
    expect(layout).toEqual({ aligned: true, maxFracChars: 6, maxSuffixChars: 3 });

    const intOnly = computeDecimalColumnLayout(['5', '120', '1,250']);
    expect(intOnly).toEqual({ aligned: true, maxFracChars: 0, maxSuffixChars: 0 });

    const mixedProse = computeDecimalColumnLayout(['Express Worldwide', 'Economy Select', '12']);
    expect(mixedProse.aligned).toBe(false);
  });
});
