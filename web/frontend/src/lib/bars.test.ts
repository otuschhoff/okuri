import { describe, expect, it } from 'vitest';
import {
  classifyCostRatio,
  computeBarPct,
  isGraphableColumn,
  parseCellMagnitude
} from './bars';

describe('inline table graph bar helpers', () => {
  it('parses formatted numbers, currencies, and weights while rejecting IDs, dates, and dimensions', () => {
    expect(parseCellMagnitude('€620.45')).toBe(620.45);
    expect(parseCellMagnitude('1,192.98 EUR')).toBe(1192.98);
    expect(parseCellMagnitude('1.192,98 €')).toBe(1192.98);
    expect(parseCellMagnitude('182.9 kg')).toBe(182.9);
    expect(parseCellMagnitude('2,196')).toBe(2196);
    expect(parseCellMagnitude('0')).toBe(0);
    expect(parseCellMagnitude('0.00 kg')).toBe(0);
    expect(parseCellMagnitude('-5')).toBeNull();
    expect(parseCellMagnitude('—')).toBeNull();
    expect(parseCellMagnitude('#894')).toBeNull();
    expect(parseCellMagnitude('2026-12-15')).toBeNull();
    expect(parseCellMagnitude('450 × 440 × 420 mm')).toBeNull();
  });

  it('identifies continuous numeric columns and skips identifier columns', () => {
    expect(isGraphableColumn('unit_count', 'Handling Units', 'number')).toBe(true);
    expect(isGraphableColumn('weight', 'Gross Weight', 'text')).toBe(true);
    expect(isGraphableColumn('shipments', 'Shipments', 'number')).toBe(true);
    expect(isGraphableColumn('id', 'ID', 'number')).toBe(false);
    expect(isGraphableColumn('consignment', 'Shipment', 'number')).toBe(false);
    expect(isGraphableColumn('date', 'Date', 'date')).toBe(false);
  });

  it('computes zero-anchored bar percentages cleanly', () => {
    expect(computeBarPct(0, 100)).toBe(0);
    expect(computeBarPct(620.45, 1192.98)).toBe(52);
    expect(computeBarPct(1192.98, 1192.98)).toBe(100);
    expect(computeBarPct(150, 100)).toBe(100);
  });

  it('classifies carrier cost ratios relative to the cheapest eligible option', () => {
    expect(classifyCostRatio(439.35, 439.35)).toBe('best');
    expect(classifyCostRatio(500, 439.35)).toBe('best');
    expect(classifyCostRatio(620.45, 439.35)).toBe('moderate');
    expect(classifyCostRatio(1192.98, 439.35)).toBe('high');
    expect(classifyCostRatio(1500, 439.35)).toBe('extreme');
  });
});
