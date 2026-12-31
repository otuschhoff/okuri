const regionDisplay =
  typeof Intl !== 'undefined' && typeof Intl.DisplayNames === 'function'
    ? new Intl.DisplayNames(['en'], { type: 'region' })
    : null;

const STATE_LABELS: Record<string, string> = {
  O: 'Open (O)',
  F: 'Released (F)',
  R: 'Ready (R)',
  V: 'Shipped (V)',
  S: 'Shipped (S)',
  E: 'Exported (E)',
  C: 'Closed (C)',
  X: 'Cancelled (X)'
};

export function formatCountry(code: string | undefined): string {
  const iso = (code ?? '').trim().toUpperCase();
  if (!iso) return '—';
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
  if (!s) return 'Unset';
  return STATE_LABELS[s] ?? s;
}

export function stateTone(state: string | undefined): 'ok' | 'warn' | 'err' | 'neutral' {
  const s = (state ?? '').trim().toUpperCase();
  if (s === 'S' || s === 'V' || s === 'E' || s === 'C') return 'ok';
  if (s === 'R' || s === 'F') return 'warn';
  if (s === 'X') return 'err';
  return 'neutral';
}
