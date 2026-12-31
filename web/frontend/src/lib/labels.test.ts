import { describe, expect, it } from 'vitest';
import { formatMoney, formatNumber, formatTableCell, formatUnit, isMoneyColumn } from './labels';

describe('number and money formatting', () => {
  it('strips unnecessary trailing decimals on general numbers', () => {
    expect(formatNumber('4.0000')).toBe('4');
    expect(formatNumber('1.5000')).toBe('1.5');
    expect(formatNumber('0.1250')).toBe('0.125');
    expect(formatNumber('0.0000')).toBe('0');
  });

  it('uses proper accounting decimals for money values', () => {
    expect(formatMoney('1250')).toBe('1,250.00');
    expect(formatMoney('19.5')).toBe('19.50');
    expect(formatMoney('1250', 'EUR')).toContain('1,250.00');
    expect(formatMoney('1250', 'JPY')).not.toContain('.00');
  });

  it('distinguishes money columns from weight/quantity columns in tables', () => {
    expect(isMoneyColumn('unit_price', 'Unit Price')).toBe(true);
    expect(isMoneyColumn('price', 'Price')).toBe(true);
    expect(isMoneyColumn('value_from', 'Value From')).toBe(false);
    expect(formatTableCell('4.0000', 'number', 'quantity', 'Qty')).toBe('4');
    expect(formatTableCell('12.5', 'number', 'unit_price', 'Unit Price')).toBe('12.50');
  });

  it('normalizes and localizes legacy quantity units per locale', () => {
    expect(formatUnit('ST', 'en')).toBe('pcs');
    expect(formatUnit('ST', 'de')).toBe('Stk.');
    expect(formatUnit('ST', 'jp')).toBe('個');
    expect(formatUnit('000', 'en')).toBe('pcs');
    expect(formatUnit('003', 'en')).toBe('m');
    expect(formatUnit('070', 'en')).toBe('ctn');
    expect(formatUnit('070', 'de')).toBe('Krt.');
    expect(formatUnit('047', 'en')).toBe('');
    expect(formatTableCell('ST', 'text', 'quantity_unit', 'Unit')).toBe('pcs');
  });
});
