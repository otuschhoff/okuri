import { getLocale, intlLocale, t, type Locale, type MessageKey } from './i18n.svelte';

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

const NUMERIC_TEXT_RE = /^-?\d+(?:\.\d+)?$/;
const MONEY_COL_RE = /(?:^|[_\s])(price|unit_?price|cost|total_?sum|total_?value|total_?amount|amount|fee|rebate|freight|charge|duty|value)(?:$|[_\s])/i;

/**
 * Formats a general numeric value (quantity, weight, percentage, index) showing
 * only as many decimal places as required (stripping trailing zeros).
 */
export function formatNumber(raw: string | number | undefined, maxFractionDigits = 4): string {
  if (raw === undefined || raw === null) return '';
  const str = String(raw).trim();
  if (!str) return '';
  const n = typeof raw === 'number' ? raw : Number.parseFloat(str);
  if (!Number.isFinite(n)) return str;
  return new Intl.NumberFormat(intlLocale(), {
    minimumFractionDigits: 0,
    maximumFractionDigits: maxFractionDigits
  }).format(n);
}

/**
 * Formats a currency / money / cost value using proper accounting formatting
 * (fixed minor units: 2 decimals for EUR/USD/GBP/CHF/RON, 0 for JPY/KRW, with grouping).
 */
export function formatMoney(raw: string | number | undefined, currency?: string): string {
  if (raw === undefined || raw === null) return '';
  const str = String(raw).trim();
  if (!str) return '';
  const n = typeof raw === 'number' ? raw : Number.parseFloat(str);
  if (!Number.isFinite(n)) return str;
  const iso = (currency ?? '').trim().toUpperCase();
  if (iso.length === 3 && /^[A-Z]{3}$/.test(iso)) {
    try {
      return new Intl.NumberFormat(intlLocale(), {
        style: 'currency',
        currency: iso
      }).format(n);
    } catch {
      // Fall back to fixed 2-decimal accounting format + code.
    }
  }
  const formatted = new Intl.NumberFormat(intlLocale(), {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2
  }).format(n);
  return iso ? `${formatted} ${iso}` : formatted;
}

export function isMoneyColumn(key: string, header: string): boolean {
  const combined = `${key} ${header}`;
  if (/value_?(from|to)/i.test(combined)) return false;
  return MONEY_COL_RE.test(combined);
}

const UNIT_ALIASES: Record<string, string> = {
  '0': 'PCS', '000': 'PCS', '001': 'PCS', '002': 'PCS', '005': 'PCS',
  '010': 'PCS', '036': 'PCS', ST: 'PCS', STK: 'PCS', STM: 'PCS',
  EA: 'PCS', PC: 'PCS', PCS: 'PCS', PIECE: 'PCS', PIECES: 'PCS',
  'STÜCK': 'PCS', STUECK: 'PCS',
  '003': 'M', '004': 'M', '006': 'M', '008': 'M', '020': 'M', '20': 'M',
  M: 'M', METER: 'M', METRE: 'M', MM: 'MM', CM: 'CM',
  '10': 'KG', KG: 'KG', KILOGRAM: 'KG', KILOGRAMM: 'KG',
  '011': 'G', G: 'G', GRAM: 'G', GRAMM: 'G',
  L: 'L', LITER: 'L', LITRE: 'L',
  '026': 'ML', ML: 'ML', MILLILITER: 'ML',
  '025': 'PKG', '080': 'PKG', PCK: 'PKG', PKG: 'PKG', PACK: 'PKG', PACKUNG: 'PKG',
  '070': 'CTN', KRT: 'CTN', KT: 'CTN', CRT: 'CTN', KTN: 'CTN', KARTON: 'CTN', BOX: 'CTN',
  '091': 'PAL', PAL: 'PAL', PALETTE: 'PAL', 'PALETTE(N)': 'PAL',
  '012': 'BAG', BTL: 'BAG', BEUTEL: 'BAG', BAG: 'BAG',
  '009': 'BTL', FL: 'BTL', BO: 'BTL', FLASCHE: 'BTL', BOTTLE: 'BTL',
  '013': 'SET', SAT: 'SET', SATZ: 'SET', SET: 'SET',
  '030': 'PR', PA: 'PR', PAAR: 'PR', PAIR: 'PR', PR: 'PR',
  '031': 'MOD', PCM: 'MOD', MODULE: 'MOD', MODUL: 'MOD',
  '032': 'EXT', STE: 'EXT', PCE: 'EXT', ERWEITERUNGEN: 'EXT',
  '007': 'SHT', TFL: 'SHT', TAFEL: 'SHT', SHEET: 'SHT',
  '140': 'CAN', KAN: 'CAN', KANISTER: 'CAN', CANISTER: 'CAN',
  HRS: 'H', HR: 'H', H: 'H', STD: 'H', HOURS: 'H',
  '100': 'X', X: 'X', MAL: 'X',
  '047': '', '092': '', '765': ''
};

const UNIT_LABELS: Record<string, Record<Locale, string>> = {
  PCS: { en: 'pcs', de: 'Stk.', jp: '個' },
  M:   { en: 'm', de: 'm', jp: 'm' },
  CM:  { en: 'cm', de: 'cm', jp: 'cm' },
  MM:  { en: 'mm', de: 'mm', jp: 'mm' },
  KG:  { en: 'kg', de: 'kg', jp: 'kg' },
  G:   { en: 'g', de: 'g', jp: 'g' },
  L:   { en: 'L', de: 'L', jp: 'L' },
  ML:  { en: 'mL', de: 'mL', jp: 'mL' },
  PKG: { en: 'pkg', de: 'Pck.', jp: 'パック' },
  CTN: { en: 'ctn', de: 'Krt.', jp: '箱' },
  PAL: { en: 'pal', de: 'Pal.', jp: 'パレット' },
  BAG: { en: 'bag', de: 'Btl.', jp: '袋' },
  BTL: { en: 'btl', de: 'Fl.', jp: '本' },
  SET: { en: 'set', de: 'Satz', jp: 'セット' },
  PR:  { en: 'pair', de: 'Paar', jp: '組' },
  MOD: { en: 'mod', de: 'Mod.', jp: 'モジュール' },
  EXT: { en: 'ext', de: 'Erw.', jp: '拡張' },
  SHT: { en: 'sheet', de: 'Tfl.', jp: '枚' },
  CAN: { en: 'can', de: 'Kan.', jp: '缶' },
  H:   { en: 'h', de: 'Std.', jp: '時間' },
  X:   { en: '×', de: '×', jp: '回' }
};

export function normalizeUnitCode(raw: string | undefined): string {
  const cleaned = (raw ?? '').trim().replace(/\.+$/, '').toUpperCase();
  if (!cleaned) return '';
  return cleaned in UNIT_ALIASES ? UNIT_ALIASES[cleaned] : cleaned;
}

export function formatUnit(raw: string | undefined, locale: Locale = getLocale()): string {
  const code = normalizeUnitCode(raw);
  if (!code) return '';
  return UNIT_LABELS[code]?.[locale] ?? code;
}

const UNIT_COL_RE = /^(?:unit|quantity_?unit|squantityunit|duty_?unit|sdutyunit)$/i;

export function formatTableCell(raw: string, kind: string | undefined, key: string, header: string): string {
  const trimmed = raw.trim();
  if (!trimmed || trimmed === '—') return raw;
  if (UNIT_COL_RE.test(key.trim()) || UNIT_COL_RE.test(header.trim())) {
    return formatUnit(trimmed) || '—';
  }
  if (!NUMERIC_TEXT_RE.test(trimmed)) return raw;
  if (isMoneyColumn(key, header)) {
    return formatMoney(trimmed);
  }
  if (kind === 'number' || kind === 'percent' || trimmed.includes('.')) {
    return formatNumber(trimmed);
  }
  return raw;
}
