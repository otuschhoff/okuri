export type ThemePreference = 'system' | 'dark' | 'light';
export type ResolvedTheme = 'dark' | 'light';

const STORAGE_KEY = 'okuri_theme_preference';

export function resolveTheme(pref: ThemePreference, prefersDark: boolean): ResolvedTheme {
  if (pref === 'dark' || pref === 'light') {
    return pref;
  }
  return prefersDark ? 'dark' : 'light';
}

export function loadThemePreference(): ThemePreference {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw === 'dark' || raw === 'light' || raw === 'system') {
      return raw;
    }
  } catch {
    // Ignore storage access errors in restricted browser contexts.
  }
  return 'system';
}

export function applyTheme(pref: ThemePreference): ResolvedTheme {
  const prefersDark =
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-color-scheme: dark)').matches;
  const resolved = resolveTheme(pref, prefersDark);
  if (typeof document !== 'undefined') {
    document.documentElement.setAttribute('data-theme', resolved);
  }
  try {
    localStorage.setItem(STORAGE_KEY, pref);
  } catch {
    // Ignore storage errors.
  }
  return resolved;
}

export function nextThemePreference(cur: ThemePreference): ThemePreference {
  if (cur === 'dark') return 'light';
  if (cur === 'light') return 'system';
  return 'dark';
}
