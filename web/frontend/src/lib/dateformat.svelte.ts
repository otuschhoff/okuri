import { intlLocale } from './i18n.svelte';

export type DateFormatPreset = 'iso' | 'de' | 'us' | 'locale';
export type UserDateFormatPref = 'default' | DateFormatPreset;

const USER_DATE_FMT_KEY = 'okuri_date_format_pref_v1';
const VALID_PRESETS = new Set<DateFormatPreset>(['iso', 'de', 'us', 'locale']);

function parsePreset(raw: string | null | undefined): DateFormatPreset | null {
  const s = (raw ?? '').trim().toLowerCase() as DateFormatPreset;
  return VALID_PRESETS.has(s) ? s : null;
}

function loadUserPref(): UserDateFormatPref {
  if (typeof window === 'undefined') return 'default';
  try {
    const raw = window.localStorage.getItem(USER_DATE_FMT_KEY);
    if (!raw || raw === 'default') return 'default';
    return parsePreset(raw) ?? 'default';
  } catch {
    return 'default';
  }
}

let globalFormat = $state<DateFormatPreset>('iso');
let userPref = $state<UserDateFormatPref>(loadUserPref());

export function getGlobalDateFormat(): DateFormatPreset {
  return globalFormat;
}

export function setGlobalDateFormat(raw: string | undefined): void {
  const parsed = parsePreset(raw);
  if (parsed) {
    globalFormat = parsed;
  }
}

export function getUserDateFormatPref(): UserDateFormatPref {
  return userPref;
}

export function setUserDateFormatPref(pref: UserDateFormatPref): void {
  userPref = pref === 'default' ? 'default' : (parsePreset(pref) ?? 'default');
  if (typeof window !== 'undefined') {
    try {
      window.localStorage.setItem(USER_DATE_FMT_KEY, userPref);
    } catch {
      // Ignore storage errors.
    }
  }
}

export function getEffectiveDateFormat(): DateFormatPreset {
  return userPref === 'default' ? globalFormat : userPref;
}

export function dateFormatPresetLabel(preset: DateFormatPreset): string {
  switch (preset) {
    case 'iso':
      return 'ISO (YYYY-MM-DD)';
    case 'de':
      return 'EU (DD.MM.YYYY)';
    case 'us':
      return 'US (MM/DD/YYYY)';
    case 'locale':
      return 'Browser Locale';
  }
}

function pad2(n: number): string {
  return n < 10 ? `0${n}` : String(n);
}

const DATE_ONLY_RE = /^(\d{4})-(\d{2})-(\d{2})$/;
const MIDNIGHT_ISO_RE = /^(\d{4})-(\d{2})-(\d{2})[T ]00:00:00(?:\.0+)?(?:Z|\+00:00)?$/i;

function formatYMD(y: number, m: number, d: number, preset: DateFormatPreset): string {
  switch (preset) {
    case 'iso':
      return `${y}-${pad2(m)}-${pad2(d)}`;
    case 'de':
      return `${pad2(d)}.${pad2(m)}.${y}`;
    case 'us':
      return `${pad2(m)}/${pad2(d)}/${y}`;
    case 'locale': {
      const dt = new Date(Date.UTC(y, m - 1, d));
      return new Intl.DateTimeFormat(intlLocale(), { dateStyle: 'medium', timeZone: 'UTC' }).format(dt);
    }
  }
}

function formatTime12h(h: number, min: number): string {
  const period = h >= 12 ? 'PM' : 'AM';
  const h12 = h % 12 === 0 ? 12 : h % 12;
  return `${h12}:${pad2(min)} ${period}`;
}

/**
 * Formats a date or timestamp string as a date only using the active WebGUI preset
 * (user override if set, otherwise admin global default). Date-only and UTC-midnight
 * values never shift across local timezones.
 */
export function formatDate(raw: string | undefined, preset: DateFormatPreset = getEffectiveDateFormat()): string {
  const s = (raw ?? '').trim();
  if (!s) return '—';

  const dateOnly = DATE_ONLY_RE.exec(s) ?? MIDNIGHT_ISO_RE.exec(s);
  if (dateOnly) {
    return formatYMD(Number(dateOnly[1]), Number(dateOnly[2]), Number(dateOnly[3]), preset);
  }

  const dt = new Date(s);
  if (Number.isNaN(dt.getTime())) return s;
  if (preset === 'locale') {
    return new Intl.DateTimeFormat(intlLocale(), { dateStyle: 'medium' }).format(dt);
  }
  return formatYMD(dt.getFullYear(), dt.getMonth() + 1, dt.getDate(), preset);
}

/**
 * Formats a timestamp string with date and time using the active WebGUI preset.
 * Pure date-only strings (YYYY-MM-DD) or UTC-midnight dates automatically render
 * as date-only without fabricating a 00:00 or timezone-shifted clock time.
 */
export function formatDateTime(raw: string | undefined, preset: DateFormatPreset = getEffectiveDateFormat()): string {
  const s = (raw ?? '').trim();
  if (!s) return '—';

  if (DATE_ONLY_RE.test(s) || MIDNIGHT_ISO_RE.test(s)) {
    return formatDate(s, preset);
  }

  const dt = new Date(s);
  if (Number.isNaN(dt.getTime())) return s;

  if (preset === 'locale') {
    return new Intl.DateTimeFormat(intlLocale(), {
      dateStyle: 'medium',
      timeStyle: 'short'
    }).format(dt);
  }

  const datePart = formatYMD(dt.getFullYear(), dt.getMonth() + 1, dt.getDate(), preset);
  if (preset === 'us') {
    return `${datePart} ${formatTime12h(dt.getHours(), dt.getMinutes())}`;
  }
  return `${datePart} ${pad2(dt.getHours())}:${pad2(dt.getMinutes())}`;
}
