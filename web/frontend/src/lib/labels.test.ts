import { describe, expect, it } from 'vitest';
import {
  formatAuditAction,
  formatDateTime,
  formatMoney,
  formatNumber,
  formatTableCell,
  formatUnit,
  incotermInfo,
  isMoneyColumn,
  stripDateTimePrefix
} from './labels';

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

  it('decodes cryptic audit actions and formats timestamps cleanly', () => {
    expect(formatAuditAction(31, 'E (T  => E )')).toEqual({
      title: 'Workflow transition',
      detail: 'Prepared → Exported',
      tone: 'warn'
    });
    expect(formatAuditAction(20, '994-251204-170').title).toBe('Carrier order booked');
    expect(formatAuditAction(4, '2x ZRE-Socionext').title).toBe('Document printed');
    expect(formatAuditAction(1, '').title).toBe('Consignment created');
    expect(formatDateTime('2025-12-04T11:20:39.894Z')).not.toContain('T11:20:39.894Z');
  });

  it('resolves Incoterms 2020 and legacy terms cleanly', () => {
    expect(incotermInfo('FCA')?.name).toBe('Free Carrier');
    expect(incotermInfo(' ddp munich ')?.code).toBe('DDP');
    expect(incotermInfo('DDU')?.code).toBe('DDU');
    expect(incotermInfo('UNKNOWN')).toBeNull();
    expect(incotermInfo('')).toBeNull();
  });

  it('strips leading date and datetime prefixes for display while leaving names intact', () => {
    expect(stripDateTimePrefix('2026-12-15 - 10-43-17 - FedEx Shipping Label.pdf')).toBe('FedEx Shipping Label.pdf');
    expect(stripDateTimePrefix('2026-12-15 - Commercial Invoice #893.pdf')).toBe('Commercial Invoice #893.pdf');
    expect(stripDateTimePrefix('claim Flo.pdf')).toBe('claim Flo.pdf');
  });
});
