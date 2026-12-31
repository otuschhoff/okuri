import { describe, expect, it } from 'vitest';
import { formatRoute, parseRoute } from './router';

describe('SPA router', () => {
  it('parses root and tab paths', () => {
    expect(parseRoute('/')).toEqual({ tab: 'dashboard' });
    expect(parseRoute('/consignments')).toEqual({ tab: 'consignments' });
    expect(parseRoute('/customers/')).toEqual({ tab: 'customers' });
    expect(parseRoute('/unknown/path')).toEqual({ tab: 'dashboard' });
  });

  it('parses deep-linked object routes', () => {
    expect(parseRoute('/consignments/894')).toEqual({ tab: 'consignments', objectId: '894' });
    expect(parseRoute('/customers/42')).toEqual({ tab: 'customers', objectId: '42' });
    expect(parseRoute('/masterdata/bPart')).toEqual({ tab: 'masterdata', objectId: 'bPart' });
  });

  it('formats routes cleanly', () => {
    expect(formatRoute('dashboard')).toBe('/dashboard');
    expect(formatRoute('consignments', '894')).toBe('/consignments/894');
    expect(formatRoute('customers', '42')).toBe('/customers/42');
    expect(formatRoute('masterdata', 'bPart')).toBe('/masterdata/bPart');
  });
});
