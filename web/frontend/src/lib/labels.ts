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

const KNOWN_STATES = new Set(['O', 'F', 'R', 'V', 'S', 'E', 'D', 'C', 'X']);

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
  if (s === 'D' || s === 'S' || s === 'V' || s === 'E' || s === 'C') return 'ok';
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

/**
 * Formats an ISO timestamp or date string into a clean, locale-appropriate
 * human-readable date & time (dropping raw ISO T/.894Z noise).
 */
export function formatDateTime(raw: string | undefined): string {
  const s = (raw ?? '').trim();
  if (!s) return '—';
  // Date-only strings (YYYY-MM-DD) should format as date without midnight time.
  if (/^\d{4}-\d{2}-\d{2}$/.test(s)) {
    const dt = new Date(`${s}T00:00:00Z`);
    if (!Number.isNaN(dt.getTime())) {
      return new Intl.DateTimeFormat(intlLocale(), { dateStyle: 'medium', timeZone: 'UTC' }).format(dt);
    }
    return s;
  }
  const dt = new Date(s);
  if (Number.isNaN(dt.getTime())) return s;
  return new Intl.DateTimeFormat(intlLocale(), {
    dateStyle: 'medium',
    timeStyle: 'short'
  }).format(dt);
}

const LOG_STATE_NAMES: Record<string, string> = {
  O: 'Open',
  F: 'Released',
  R: 'Ready',
  T: 'Prepared',
  V: 'Shipped',
  S: 'Shipped',
  E: 'Exported',
  C: 'Closed',
  X: 'Cancelled',
  U: 'In Progress',
  EG: 'EU Export',
  AF: 'Export Released'
};

function expandStateCode(code: string): string {
  const c = code.trim().toUpperCase();
  return LOG_STATE_NAMES[c] ?? c;
}

function humanizeTransitionInfo(info: string): string {
  const s = info.trim();
  // Pattern: "E (T  => E )" or "E (   => E )"
  const parenMatch = s.match(/^([A-Z]{1,3})\s*\(\s*([A-Z]{0,3})\s*=>\s*([A-Z]{1,3})\s*\)$/i);
  if (parenMatch) {
    const from = parenMatch[2]?.trim();
    const to = parenMatch[3]?.trim() || parenMatch[1]?.trim();
    return from ? `${expandStateCode(from)} → ${expandStateCode(to)}` : `→ ${expandStateCode(to)}`;
  }
  // Pattern: "V -> O" or "-> E"
  const arrowMatch = s.match(/^([A-Z]{0,3})\s*->\s*([A-Z]{1,3})$/i);
  if (arrowMatch) {
    const from = arrowMatch[1]?.trim();
    const to = arrowMatch[2]?.trim();
    return from ? `${expandStateCode(from)} → ${expandStateCode(to)}` : `→ ${expandStateCode(to)}`;
  }
  return s;
}

export interface FormattedAuditAction {
  title: string;
  detail: string;
  tone: 'ok' | 'warn' | 'err' | 'neutral';
}

export function formatAuditAction(actionType: number | undefined, rawInfo: string | undefined): FormattedAuditAction {
  const info = (rawInfo ?? '').trim();
  switch (actionType) {
    case 1:
      return { title: 'Consignment created', detail: info, tone: 'ok' };
    case 2:
      return { title: 'Consignment reopened / deleted', detail: info, tone: 'warn' };
    case 3:
      return { title: 'Consignment saved', detail: info, tone: 'neutral' };
    case 4:
      return { title: 'Document printed', detail: info, tone: 'neutral' };
    case 5:
      return { title: 'Document archived / exported', detail: info, tone: 'neutral' };
    case 6:
    case 7:
      return { title: 'Customs status updated', detail: info ? expandStateCode(info) : '', tone: 'neutral' };
    case 8:
      return { title: 'Documents updated', detail: info, tone: 'neutral' };
    case 10:
      return { title: 'State changed', detail: humanizeTransitionInfo(info), tone: 'warn' };
    case 11:
      return { title: 'Consignment finalized', detail: info, tone: 'ok' };
    case 12:
      return { title: 'Packing / items updated', detail: info, tone: 'neutral' };
    case 14:
    case 15:
      return { title: 'Customs declaration updated', detail: info, tone: 'neutral' };
    case 16:
      return { title: 'Shipping email failed', detail: info, tone: 'err' };
    case 17:
      return { title: 'Tracking / reference recorded', detail: info, tone: 'ok' };
    case 18:
      return { title: 'Shipping date updated', detail: info, tone: 'neutral' };
    case 20:
      return { title: 'Carrier order booked', detail: info, tone: 'ok' };
    case 21:
      return { title: 'Carrier label / manifest generated', detail: info, tone: 'ok' };
    case 22:
    case 23:
    case 27:
      return { title: 'Customs message linked', detail: info, tone: 'neutral' };
    case 26:
      return { title: 'Notification email sent', detail: info, tone: 'ok' };
    case 28:
      return { title: 'Customs MRN issued', detail: info, tone: 'ok' };
    case 29:
      return { title: 'Carrier handover / dispatched', detail: info, tone: 'ok' };
    case 31:
      return { title: 'Workflow transition', detail: humanizeTransitionInfo(info), tone: 'warn' };
    default:
      return {
        title: info ? humanizeTransitionInfo(info) : (actionType ? `Action #${actionType}` : 'Event recorded'),
        detail: '',
        tone: 'neutral'
      };
  }
}

export interface IncotermMeta {
  code: string;
  name: string;
  summary: string;
}

const INCOTERMS: Record<string, IncotermMeta> = {
  EXW: { code: 'EXW', name: 'Ex Works', summary: 'Buyer bears all costs and risks from the seller’s premises, including export clearance.' },
  FCA: { code: 'FCA', name: 'Free Carrier', summary: 'Seller clears export and hands goods over to the buyer’s carrier at the named place; risk transfers on handover.' },
  CPT: { code: 'CPT', name: 'Carriage Paid To', summary: 'Seller pays freight to the named destination; risk transfers to the buyer upon handover to the first carrier.' },
  CIP: { code: 'CIP', name: 'Carriage and Insurance Paid To', summary: 'Seller pays freight and all-risk cargo insurance to the named destination; risk transfers at first carrier handover.' },
  DAP: { code: 'DAP', name: 'Delivered at Place', summary: 'Seller bears all costs and risks until goods arrive ready for unloading at the named destination; buyer clears import.' },
  DPU: { code: 'DPU', name: 'Delivered at Place Unloaded', summary: 'Seller delivers and unloads goods at the named destination; buyer handles import customs and duties.' },
  DDP: { code: 'DDP', name: 'Delivered Duty Paid', summary: 'Seller bears maximum responsibility, including transport, import customs clearance, duties, and taxes to destination.' },
  FAS: { code: 'FAS', name: 'Free Alongside Ship', summary: 'Sea/inland waterway: seller places export-cleared goods alongside the vessel at the named port of shipment.' },
  FOB: { code: 'FOB', name: 'Free on Board', summary: 'Sea/inland waterway: seller loads export-cleared goods on board the vessel at the named port; risk transfers on board.' },
  CFR: { code: 'CFR', name: 'Cost and Freight', summary: 'Sea/inland waterway: seller pays ocean freight to destination port; risk transfers once goods are loaded on board.' },
  CIF: { code: 'CIF', name: 'Cost, Insurance and Freight', summary: 'Sea/inland waterway: seller pays freight and minimum marine insurance to destination port; risk transfers on board.' },
  DAT: { code: 'DAT', name: 'Delivered at Terminal (Incoterms 2010)', summary: 'Replaced by DPU in Incoterms 2020: seller delivers and unloads goods at the named terminal.' },
  DDU: { code: 'DDU', name: 'Delivered Duty Unpaid (legacy)', summary: 'Legacy term (similar to DAP): seller delivers to destination without import customs clearance or duties.' }
};

export function incotermInfo(raw: string | undefined): IncotermMeta | null {
  const code = (raw ?? '').trim().toUpperCase().split(/\s+/)[0];
  return code ? (INCOTERMS[code] ?? null) : null;
}

export function stripDateTimePrefix(name: string): string {
  return (name || '').replace(/^\d{4}-\d{2}-\d{2}\s*-\s*(?:\d{2}-\d{2}-\d{2}\s*-\s*)?/, '').trim();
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
