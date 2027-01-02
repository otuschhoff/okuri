import { describe, expect, it, vi } from 'vitest';
import { formatRoute, navigateByHref, parseRoute } from './router';

describe('SPA router', () => {
  it('parses root and tab paths', () => {
    expect(parseRoute('/')).toEqual({ tab: 'dashboard' });
    expect(parseRoute('/consignments')).toEqual({ tab: 'consignments' });
    expect(parseRoute('/customers/')).toEqual({ tab: 'customers' });
    expect(parseRoute('/unknown/path')).toEqual({ tab: 'dashboard' });
  });

  it('parses deep-linked object routes and search query', () => {
    expect(parseRoute('/consignments/894')).toEqual({ tab: 'consignments', objectId: '894' });
    expect(parseRoute('/customers/42')).toEqual({ tab: 'customers', objectId: '42' });
    expect(parseRoute('/masterdata/bPart', '?q=ABC-123')).toEqual({
      tab: 'masterdata',
      objectId: 'bPart',
      query: 'ABC-123'
    });
  });

  it('formats routes cleanly', () => {
    expect(formatRoute('dashboard')).toBe('/dashboard');
    expect(formatRoute('consignments', '894')).toBe('/consignments/894');
    expect(formatRoute('customers', '42')).toBe('/customers/42');
    expect(formatRoute('routing', '994')).toBe('/routing/994');
    expect(formatRoute('packing', '11111111-1111-1111-1111-111111111101')).toBe('/packing/11111111-1111-1111-1111-111111111101');
    expect(formatRoute('masterdata', 'bPart', 'ABC-123')).toBe('/masterdata/bPart?q=ABC-123');
  });

  it('supports friendly harmonized route aliases', () => {
    expect(parseRoute('/shipments/3031')).toEqual({ tab: 'consignments', objectId: '3031' });
    expect(parseRoute('/recipients/239')).toEqual({ tab: 'customers', objectId: '239' });
    expect(parseRoute('/purchase-orders/PO-123')).toEqual({ tab: 'customer-orders', objectId: 'PO-123' });
    expect(parseRoute('/routing/994')).toEqual({ tab: 'routing', objectId: '994' });
    expect(parseRoute('/packing/11111111-1111-1111-1111-111111111101')).toEqual({
      tab: 'packing',
      objectId: '11111111-1111-1111-1111-111111111101'
    });
  });

  it('dispatches internal SPA links via navigateByHref and ignores external/API links', () => {
    const spy = vi.fn();
    expect(navigateByHref('/shipments/3031', spy)).toBe(true);
    expect(spy).toHaveBeenLastCalledWith('consignments', '3031', undefined);

    expect(navigateByHref('/masterdata/bPart?q=SC1721', spy)).toBe(true);
    expect(spy).toHaveBeenLastCalledWith('masterdata', 'bPart', 'SC1721');

    expect(navigateByHref('/api/consignments/3031/pdf/delivery_note', spy)).toBe(false);
    expect(navigateByHref('https://example.com', spy)).toBe(false);
    expect(navigateByHref('//evil.test', spy)).toBe(false);
  });
});
