import { describe, expect, it, vi } from 'vitest';
import { CANONICAL_TAB_PATH, formatRoute, navigateByHref, parseRoute, sanitizeReturnTo } from './router';

describe('SPA router', () => {
  it('parses root and canonical GUI tab paths', () => {
    expect(parseRoute('/')).toEqual({ tab: 'dashboard' });
    expect(parseRoute('/shipments')).toEqual({ tab: 'consignments' });
    expect(parseRoute('/recipients/')).toEqual({ tab: 'customers' });
    expect(parseRoute('/purchase-orders')).toEqual({ tab: 'customer-orders' });
    expect(parseRoute('/carrier-dispatch')).toEqual({ tab: 'carrier' });
    expect(parseRoute('/data-explorer')).toEqual({ tab: 'masterdata' });
    expect(parseRoute('/compliance')).toEqual({ tab: 'audit' });
    expect(parseRoute('/unknown/path')).toEqual({ tab: 'dashboard' });
  });

  it('parses deep-linked canonical routes and search query', () => {
    expect(parseRoute('/shipments/894')).toEqual({ tab: 'consignments', objectId: '894' });
    expect(parseRoute('/recipients/42')).toEqual({ tab: 'customers', objectId: '42' });
    expect(parseRoute('/purchase-orders/PO-123')).toEqual({ tab: 'customer-orders', objectId: 'PO-123' });
    expect(parseRoute('/routing/994')).toEqual({ tab: 'routing', objectId: '994' });
    expect(parseRoute('/carrier-dispatch/3031')).toEqual({ tab: 'carrier', objectId: '3031' });
    expect(parseRoute('/packing/11111111-1111-1111-1111-111111111101')).toEqual({
      tab: 'packing',
      objectId: '11111111-1111-1111-1111-111111111101'
    });
    expect(parseRoute('/data-explorer/bPart', '?q=ABC-123')).toEqual({
      tab: 'masterdata',
      objectId: 'bPart',
      query: 'ABC-123'
    });
  });

  it('formats routes using canonical GUI names', () => {
    expect(formatRoute('dashboard')).toBe('/dashboard');
    expect(formatRoute('consignments', '894')).toBe('/shipments/894');
    expect(formatRoute('customers', '42')).toBe('/recipients/42');
    expect(formatRoute('customer-orders', 'PO-123')).toBe('/purchase-orders/PO-123');
    expect(formatRoute('carrier')).toBe('/carrier-dispatch');
    expect(formatRoute('carrier', '3031')).toBe('/carrier-dispatch/3031');
    expect(formatRoute('masterdata', 'bPart', 'ABC-123')).toBe('/data-explorer/bPart?q=ABC-123');
    expect(formatRoute('audit')).toBe('/compliance');
    expect(formatRoute('routing', '994')).toBe('/routing/994');
    expect(formatRoute('packing', '11111111-1111-1111-1111-111111111101')).toBe('/packing/11111111-1111-1111-1111-111111111101');
    // Every canonical path must round-trip back to its NavTab.
    for (const [tab, seg] of Object.entries(CANONICAL_TAB_PATH)) {
      expect(parseRoute(`/${seg}`).tab).toBe(tab);
    }
  });

  it('continues to resolve legacy URL aliases for backwards compatibility', () => {
    expect(parseRoute('/consignments/3031')).toEqual({ tab: 'consignments', objectId: '3031' });
    expect(parseRoute('/customers/239')).toEqual({ tab: 'customers', objectId: '239' });
    expect(parseRoute('/customer-orders/PO-123')).toEqual({ tab: 'customer-orders', objectId: 'PO-123' });
    expect(parseRoute('/carrier')).toEqual({ tab: 'carrier' });
    expect(parseRoute('/masterdata/bPart', '?q=SC1721')).toEqual({
      tab: 'masterdata',
      objectId: 'bPart',
      query: 'SC1721'
    });
    expect(parseRoute('/audit')).toEqual({ tab: 'audit' });
  });

  it('dispatches internal SPA links via navigateByHref and ignores external/API links', () => {
    const spy = vi.fn();
    expect(navigateByHref('/shipments/3031', spy)).toBe(true);
    expect(spy).toHaveBeenLastCalledWith('consignments', '3031', undefined);

    expect(navigateByHref('/recipients/239', spy)).toBe(true);
    expect(spy).toHaveBeenLastCalledWith('customers', '239', undefined);

    expect(navigateByHref('/data-explorer/bPart?q=SC1721', spy)).toBe(true);
    expect(spy).toHaveBeenLastCalledWith('masterdata', 'bPart', 'SC1721');

    expect(navigateByHref('/api/consignments/3031/pdf/delivery_note', spy)).toBe(false);
    expect(navigateByHref('https://example.com', spy)).toBe(false);
    expect(navigateByHref('//evil.test', spy)).toBe(false);
  });

  it('sanitizes same-origin post-login returnTo targets and rejects open redirects', () => {
    expect(sanitizeReturnTo('/api/consignments/3014/pdf/delivery_note')).toBe('/api/consignments/3014/pdf/delivery_note');
    expect(sanitizeReturnTo('/shipments/3014')).toBe('/shipments/3014');
    expect(sanitizeReturnTo('https://evil.example/phish')).toBeNull();
    expect(sanitizeReturnTo('//evil.example/phish')).toBeNull();
    expect(sanitizeReturnTo('/\\evil.example')).toBeNull();
    expect(sanitizeReturnTo('/auth/login')).toBeNull();
    expect(sanitizeReturnTo('/')).toBeNull();
  });
});
