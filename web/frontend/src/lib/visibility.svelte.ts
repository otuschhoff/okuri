const STORAGE_KEY = 'okuri_include_hidden_v1';

function loadInitial(): boolean {
  if (typeof window === 'undefined') return false;
  try {
    return window.localStorage.getItem(STORAGE_KEY) === '1';
  } catch {
    return false;
  }
}

let includeHidden = $state<boolean>(loadInitial());
let hiddenCompanies = $state<string[]>([]);

export function getIncludeHidden(): boolean {
  return includeHidden;
}

export function getHiddenCompanies(): string[] {
  return hiddenCompanies;
}

export function hasHiddenCompanies(): boolean {
  return hiddenCompanies.length > 0;
}

export function setHiddenCompanies(codes: string[] | undefined): void {
  hiddenCompanies = (codes ?? []).map((c) => c.trim()).filter(Boolean);
}

export function setIncludeHidden(enabled: boolean): void {
  includeHidden = enabled;
  if (typeof window !== 'undefined') {
    try {
      window.localStorage.setItem(STORAGE_KEY, enabled ? '1' : '0');
    } catch {
      // Ignore storage errors.
    }
  }
}

export function toggleIncludeHidden(): void {
  setIncludeHidden(!includeHidden);
}

export function appendVisibilityParam(qs: URLSearchParams): URLSearchParams {
  if (includeHidden) {
    qs.set('include_hidden', '1');
  }
  return qs;
}

export function withVisibilityQuery(path: string): string {
  if (!includeHidden) return path;
  return path.includes('?') ? `${path}&include_hidden=1` : `${path}?include_hidden=1`;
}
