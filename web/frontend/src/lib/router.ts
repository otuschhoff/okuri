import type { NavTab } from './components/Sidebar.svelte';

export interface AppRoute {
  tab: NavTab;
  objectId?: string;
}

const VALID_TABS = new Set<NavTab>([
  'dashboard',
  'consignments',
  'customers',
  'packing',
  'carrier',
  'masterdata',
  'routing',
  'prefcalc',
  'migration',
  'audit',
  'settings'
]);

export function parseRoute(pathname: string): AppRoute {
  const segments = pathname
    .split('/')
    .map((s) => s.trim())
    .filter(Boolean);
  if (segments.length === 0) {
    return { tab: 'dashboard' };
  }
  const first = segments[0].toLowerCase() as NavTab;
  if (!VALID_TABS.has(first)) {
    return { tab: 'dashboard' };
  }
  if (segments.length >= 2) {
    try {
      const decoded = decodeURIComponent(segments[1]).trim();
      if (decoded) {
        return { tab: first, objectId: decoded };
      }
    } catch {
      return { tab: first, objectId: segments[1] };
    }
  }
  return { tab: first };
}

export function formatRoute(tab: NavTab, objectId?: string): string {
  const base = `/${tab}`;
  const trimmed = objectId?.trim();
  if (!trimmed) return base;
  return `${base}/${encodeURIComponent(trimmed)}`;
}

export function syncBrowserURL(tab: NavTab, objectId?: string, replace = false): void {
  if (typeof window === 'undefined' || !window.history) return;
  const next = formatRoute(tab, objectId);
  if (window.location.pathname === next) return;
  if (replace) {
    window.history.replaceState({ tab, objectId }, '', next);
  } else {
    window.history.pushState({ tab, objectId }, '', next);
  }
}
