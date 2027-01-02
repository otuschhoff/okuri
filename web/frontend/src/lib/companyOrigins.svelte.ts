let companyOrigins = $state<Record<string, string>>({});

export function setCompanyOrigins(origins: Record<string, string> | undefined): void {
  if (!origins) return;
  const cleaned: Record<string, string> = {};
  for (const [k, v] of Object.entries(origins)) {
    const code = k.trim();
    const cc = v.trim().toUpperCase();
    if (code && cc) {
      cleaned[code] = cc;
    }
  }
  companyOrigins = cleaned;
}

/**
 * Resolves the ISO-3166-1 alpha-2 origin country for a sender company code,
 * falling back to the primary configured company origin or "DE".
 */
export function getSenderCountry(companyCode?: string): string {
  const raw = (companyCode ?? '').trim();
  if (raw) {
    if (companyOrigins[raw]) return companyOrigins[raw];
    // Handle formatted labels such as "Example GmbH (318)"
    const m = /\(([^()]+)\)\s*$/.exec(raw);
    if (m && companyOrigins[m[1].trim()]) {
      return companyOrigins[m[1].trim()];
    }
  }
  const vals = Object.values(companyOrigins);
  if (vals.length > 0) {
    return vals[0];
  }
  return 'DE';
}
