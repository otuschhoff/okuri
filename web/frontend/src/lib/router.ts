import type { NavTab } from './components/Sidebar.svelte';

export interface AppRoute {
  tab: NavTab;
  objectId?: string;
  query?: string;
}

/**
 * Canonical URL path segment for every GUI navigation tab.
 * Matches the user-facing GUI terminology (e.g. Shipments -> /shipments,
 * Recipients -> /recipients, Purchase Orders -> /purchase-orders).
 */
export const CANONICAL_TAB_PATH: Record<NavTab, string> = {
  dashboard: 'dashboard',
  consignments: 'shipments',
  customers: 'recipients',
  'customer-orders': 'purchase-orders',
  products: 'products',
  'carrier-orders': 'carrier-orders',
  'tracking-ids': 'tracking-ids',
  agents: 'agents',
  packing: 'packing',
  carrier: 'carrier-dispatch',
  masterdata: 'data-explorer',
  routing: 'routing',
  migration: 'migration',
  audit: 'compliance',
  settings: 'settings'
};

const PATH_TO_TAB: Record<string, NavTab> = {
  // Canonical GUI paths
  dashboard: 'dashboard',
  shipments: 'consignments',
  recipients: 'customers',
  'purchase-orders': 'customer-orders',
  products: 'products',
  'carrier-orders': 'carrier-orders',
  'tracking-ids': 'tracking-ids',
  agents: 'agents',
  packing: 'packing',
  'carrier-dispatch': 'carrier',
  'data-explorer': 'masterdata',
  routing: 'routing',
  migration: 'migration',
  compliance: 'audit',
  settings: 'settings',

  // Backwards-compatible legacy URL aliases (normalized via replaceState on mount)
  consignments: 'consignments',
  customers: 'customers',
  'customer-orders': 'customer-orders',
  carrier: 'carrier',
  masterdata: 'masterdata',
  audit: 'audit'
};

export function parseRoute(pathname: string, search = ''): AppRoute {
  const segments = pathname
    .split('/')
    .map((s) => s.trim())
    .filter(Boolean);
  const qs = search ? new URLSearchParams(search) : null;
  const query = qs?.get('q')?.trim() || undefined;
  if (segments.length === 0) {
    return query ? { tab: 'dashboard', query } : { tab: 'dashboard' };
  }
  const rawFirst = segments[0].toLowerCase();
  const tab = PATH_TO_TAB[rawFirst];
  if (!tab) {
    return { tab: 'dashboard' };
  }
  let objectId: string | undefined;
  if (segments.length >= 2) {
    try {
      const decoded = decodeURIComponent(segments[1]).trim();
      if (decoded) objectId = decoded;
    } catch {
      objectId = segments[1];
    }
  }
  const out: AppRoute = { tab };
  if (objectId) out.objectId = objectId;
  if (query) out.query = query;
  return out;
}

export function formatRoute(tab: NavTab, objectId?: string, query?: string): string {
  const base = `/${CANONICAL_TAB_PATH[tab] ?? tab}`;
  const trimmed = objectId?.trim();
  const path = trimmed ? `${base}/${encodeURIComponent(trimmed)}` : base;
  const q = query?.trim();
  return q ? `${path}?q=${encodeURIComponent(q)}` : path;
}

export function sanitizeReturnTo(raw: string | null | undefined): string | null {
  const s = (raw ?? '').trim();
  if (!s || s.length > 512 || !s.startsWith('/')) return null;
  if (s.length > 1 && (s[1] === '/' || s[1] === '\\')) return null;
  if (/[\r\n\0\\]/.test(s)) return null;
  if (s === '/' || s.startsWith('/auth/')) return null;
  return s;
}

export function syncBrowserURL(tab: NavTab, objectId?: string, query?: string, replace = false): void {
  if (typeof window === 'undefined' || !window.history) return;
  const next = formatRoute(tab, objectId, query);
  const current = window.location.pathname + window.location.search;
  if (current === next) return;
  if (replace) {
    window.history.replaceState({ tab, objectId, query }, '', next);
  } else {
    window.history.pushState({ tab, objectId, query }, '', next);
  }
}

/**
 * Parses an internal SPA href (e.g. `/shipments/3031`, `/customers/239`, `/routing/994`)
 * and dispatches it to `onNavigate`. Returns true when handled as an internal route.
 */
export function navigateByHref(
  href: string,
  onNavigate?: (tab: NavTab, objectId?: string, query?: string) => void
): boolean {
  const trimmed = (href ?? '').trim();
  if (!onNavigate || !trimmed.startsWith('/') || trimmed.startsWith('/api/') || trimmed.startsWith('//')) {
    return false;
  }
  const qIdx = trimmed.indexOf('?');
  const pathname = qIdx >= 0 ? trimmed.slice(0, qIdx) : trimmed;
  const search = qIdx >= 0 ? trimmed.slice(qIdx) : '';
  const parsed = parseRoute(pathname, search);
  onNavigate(parsed.tab, parsed.objectId, parsed.query);
  return true;
}
