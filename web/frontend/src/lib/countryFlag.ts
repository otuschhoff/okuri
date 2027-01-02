export type FlagRelation = 'domestic' | 'eu-customs' | 'external';

export interface ResolvedCountryFlag {
  /** ISO-3166-1 alpha-2 code or "EU" for the European Union flag. */
  flagCode: string;
  /** Underlying destination ISO2 code (always preserved for labeling). */
  destCode: string;
  relation: FlagRelation;
  tooltip: string;
}

const EU_MEMBER_STATES = new Set<string>([
  'AT', 'BE', 'BG', 'CY', 'CZ', 'DE', 'DK', 'EE', 'ES', 'FI',
  'FR', 'GR', 'HR', 'HU', 'IE', 'IT', 'LT', 'LU', 'LV', 'MT',
  'NL', 'PL', 'PT', 'RO', 'SE', 'SI', 'SK'
]);

/** Non-EU ISO2 territories explicitly inside the EU Customs Territory (UCC Art. 4 / Windsor Framework). */
const NON_EU_IN_EU_CUSTOMS = new Set<string>([
  'MC', // Monaco (UCC Art. 4(1))
  'GP', // Guadeloupe
  'MQ', // Martinique
  'GF', // French Guiana
  'RE', // Réunion
  'YT', // Mayotte
  'MF', // Saint-Martin (French part)
  'XI'  // Northern Ireland (Windsor Framework goods customs alignment)
]);

function normalizePostal(postalCode?: string): string {
  const z = (postalCode ?? '').trim().toUpperCase();
  const dash = z.indexOf('-');
  if (dash > 0 && dash <= 2) {
    return z.slice(dash + 1).trim();
  }
  return z;
}

/**
 * Extracts a 2-letter uppercase ISO country code from raw codes ("DE", "fr")
 * or formatted display strings ("Germany (DE)", "France (FR)").
 */
export function extractCountryCode(input?: string): string {
  const s = (input ?? '').trim();
  if (!s || s === '—' || s === '-') return '';
  if (/^[A-Za-z]{2}$/.test(s)) {
    const up = s.toUpperCase();
    return up === 'UK' ? 'GB' : up;
  }
  const paren = /\(([A-Za-z]{2})\)\s*$/.exec(s);
  if (paren) {
    const up = paren[1].toUpperCase();
    return up === 'UK' ? 'GB' : up;
  }
  return '';
}

/**
 * Reports whether an address lies inside the EU Customs Territory under Union
 * Customs Code (Regulation (EU) No 952/2013, Article 4) and the Windsor Framework.
 *
 * Distinguishes EU political membership from EU customs territory:
 * - Includes Monaco (MC), French DOMs (GP, MQ, GF, RE, YT, MF), Northern Ireland (XI / GB BT*).
 * - Excludes Heligoland (DE 27498), Büsingen (DE 78266), Livigno (IT 23041),
 *   Campione d'Italia (IT 22060), Ceuta (ES 51xxx), Melilla (ES 52xxx),
 *   Faroe Islands (FO), Greenland (GL), Dutch Caribbean (AW, CW, SX, BQ),
 *   and French overseas collectivities (BL, PM, PF, NC, WF, TF).
 */
export function isEUCustomsTerritory(iso2: string, postalCode?: string): boolean {
  const cc = extractCountryCode(iso2);
  if (!cc) return false;
  const zip = normalizePostal(postalCode);

  if (cc === 'DE') {
    return zip !== '27498' && zip !== '78266';
  }
  if (cc === 'IT') {
    return zip !== '23041' && zip !== '22060';
  }
  if (cc === 'ES') {
    return !zip.startsWith('51') && !zip.startsWith('52');
  }
  if (NON_EU_IN_EU_CUSTOMS.has(cc)) {
    return true;
  }
  if (cc === 'GB') {
    return zip.startsWith('BT');
  }
  return EU_MEMBER_STATES.has(cc);
}

/**
 * Selects the flag icon to render in front of a destination country:
 * 1. Same country as sender -> country flag (domestic).
 * 2. Different country, both inside EU Customs Territory -> EU flag.
 * 3. Otherwise -> destination country flag (customs boundary applies).
 */
export function resolveDisplayFlag(
  destCountry?: string,
  senderCountry?: string,
  destPostalCode?: string,
  senderPostalCode?: string
): ResolvedCountryFlag | null {
  const dest = extractCountryCode(destCountry);
  if (!dest) return null;

  const sender = extractCountryCode(senderCountry);
  const destInEUCustoms = isEUCustomsTerritory(dest, destPostalCode);
  const senderInEUCustoms = sender ? isEUCustomsTerritory(sender, senderPostalCode) : true;

  if (sender && dest === sender) {
    if (senderInEUCustoms !== destInEUCustoms) {
      return {
        flagCode: dest,
        destCode: dest,
        relation: 'external',
        tooltip: `${dest} — Outside EU Customs Territory (UCC Art. 4 exclusion)`
      };
    }
    return {
      flagCode: dest,
      destCode: dest,
      relation: 'domestic',
      tooltip: `${dest} — Domestic (same country as sender)`
    };
  }

  if (senderInEUCustoms && destInEUCustoms) {
    return {
      flagCode: 'EU',
      destCode: dest,
      relation: 'eu-customs',
      tooltip: `${dest} — EU Customs Territory (no export customs declaration)`
    };
  }

  return {
    flagCode: dest,
    destCode: dest,
    relation: 'external',
    tooltip: `${dest} — Outside EU Customs Territory (customs applies)`
  };
}
