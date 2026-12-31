import { intlLocale, t, type MessageKey } from './i18n.svelte';

const displayNamesCache = new Map<string, Intl.DisplayNames | null>();

function getRegionDisplay(lang: string): Intl.DisplayNames | null {
  if (displayNamesCache.has(lang)) {
    return displayNamesCache.get(lang) ?? null;
  }
  const dn =
    typeof Intl !== 'undefined' && typeof Intl.DisplayNames === 'function'
      ? new Intl.DisplayNames([lang], { type: 'region' })
      : null;
  displayNamesCache.set(lang, dn);
  return dn;
}

const KNOWN_STATES = new Set(['O', 'F', 'R', 'V', 'S', 'E', 'C', 'X']);

export function formatCountry(code: string | undefined): string {
  const iso = (code ?? '').trim().toUpperCase();
  if (!iso) return '—';
  const regionDisplay = getRegionDisplay(intlLocale());
  if (regionDisplay && iso.length === 2) {
    try {
      const name = regionDisplay.of(iso);
      if (name && name !== iso) {
        return `${name} (${iso})`;
      }
    } catch {
      // Fallback to raw ISO code.
    }
  }
  return iso;
}

export function formatCompany(code: string | undefined, names: Record<string, string>): string {
  const c = (code ?? '').trim();
  if (!c) return '—';
  const name = names[c];
  return name ? `${name} (${c})` : c;
}

export function formatState(state: string | undefined): string {
  const s = (state ?? '').trim().toUpperCase();
  if (!s || s === 'UNSET') return t('state.UNSET');
  if (KNOWN_STATES.has(s)) {
    return t(`state.${s}` as MessageKey);
  }
  return s;
}

export function stateTone(state: string | undefined): 'ok' | 'warn' | 'err' | 'neutral' {
  const s = (state ?? '').trim().toUpperCase();
  if (s === 'S' || s === 'V' || s === 'E' || s === 'C') return 'ok';
  if (s === 'R' || s === 'F') return 'warn';
  if (s === 'X') return 'err';
  return 'neutral';
}

export interface MappableAddress {
  street?: string;
  zip?: string;
  city?: string;
  country?: string;
}

export function buildAddressQuery(addr: MappableAddress): string {
  const zipCity = [addr.zip?.trim(), addr.city?.trim()].filter(Boolean).join(' ');
  const country = addr.country?.trim().toUpperCase();
  let countryName = country ?? '';
  if (country && country.length === 2) {
    const enDisplay = getRegionDisplay('en');
    try {
      const resolved = enDisplay?.of(country);
      if (resolved && resolved !== country) countryName = resolved;
    } catch {
      // Keep ISO code.
    }
  }
  return [addr.street?.trim(), zipCity, countryName].filter(Boolean).join(', ');
}

export function osmMapUrl(addr: MappableAddress): string {
  const q = buildAddressQuery(addr);
  return q ? `https://www.openstreetmap.org/search?query=${encodeURIComponent(q)}` : '';
}

export function googleMapsUrl(addr: MappableAddress): string {
  const q = buildAddressQuery(addr);
  return q ? `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(q)}` : '';
}
