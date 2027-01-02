import type { NavTab } from './components/Sidebar.svelte';

export interface AppRoute {
  tab: NavTab;
  objectId?: string;
  query?: string;
}

const VALID_TABS = new Set<NavTab>([
  'dashboard',
  'consignments',
  'customers',
  'customer-orders',
  'products',
  'carrier-orders',
  'tracking-ids',
  'agents',
  'packing',
  'carrier',
  'masterdata',
  'routing',
  'prefcalc',
  'migration',
  'audit',
  'settings'
]);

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
  const aliasMap: Record<string, NavTab> = {
    recipients: 'customers',
    shipments: 'consignments',
    'purchase-orders': 'customer-orders'
  };
  const first = (aliasMap[rawFirst] ?? rawFirst) as NavTab;
  if (!VALID_TABS.has(first)) {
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
  const out: AppRoute = { tab: first };
  if (objectId) out.objectId = objectId;
  if (query) out.query = query;
  return out;
}

export function formatRoute(tab: NavTab, objectId?: string, query?: string): string {
  const base = `/${tab}`;
  const trimmed = objectId?.trim();
  const path = trimmed ? `${base}/${encodeURIComponent(trimmed)}` : base;
  const q = query?.trim();
  return q ? `${path}?q=${encodeURIComponent(q)}` : path;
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
