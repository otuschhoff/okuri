import { describe, expect, it } from 'vitest';
import { extractCountryCode, isEUCustomsTerritory, resolveDisplayFlag } from './countryFlag';

describe('EU customs territory & country flag resolution', () => {
  it('extracts ISO2 codes from raw and formatted country labels', () => {
    expect(extractCountryCode('DE')).toBe('DE');
    expect(extractCountryCode('France (FR)')).toBe('FR');
    expect(extractCountryCode('uk')).toBe('GB');
    expect(extractCountryCode('—')).toBe('');
  });

  it('distinguishes EU customs territory from EU political membership (UCC Art. 4)', () => {
    // Non-EU states/territories INSIDE EU customs territory
    expect(isEUCustomsTerritory('MC', '98000')).toBe(true);
    expect(isEUCustomsTerritory('GP', '97100')).toBe(true);
    expect(isEUCustomsTerritory('XI', 'BT1 5GS')).toBe(true);
    expect(isEUCustomsTerritory('GB', 'BT1 5GS')).toBe(true);

    // EU member-state territories EXCLUDED from EU customs territory
    expect(isEUCustomsTerritory('DE', '27498')).toBe(false); // Heligoland
    expect(isEUCustomsTerritory('DE', 'DE-78266')).toBe(false); // Büsingen
    expect(isEUCustomsTerritory('IT', '23041')).toBe(false); // Livigno
    expect(isEUCustomsTerritory('IT', '22060')).toBe(false); // Campione d'Italia
    expect(isEUCustomsTerritory('ES', '51001')).toBe(false); // Ceuta
    expect(isEUCustomsTerritory('ES', '52002')).toBe(false); // Melilla
    expect(isEUCustomsTerritory('FO')).toBe(false); // Faroe Islands
    expect(isEUCustomsTerritory('GL')).toBe(false); // Greenland
    expect(isEUCustomsTerritory('AW')).toBe(false); // Aruba
    expect(isEUCustomsTerritory('PF')).toBe(false); // French Polynesia

    // Standard non-EU destinations
    expect(isEUCustomsTerritory('GB', 'SW1A 1AA')).toBe(false);
    expect(isEUCustomsTerritory('CH')).toBe(false);
    expect(isEUCustomsTerritory('NO')).toBe(false);
    expect(isEUCustomsTerritory('TR')).toBe(false);
    expect(isEUCustomsTerritory('US')).toBe(false);
  });

  it('selects country flag for domestic, EU flag for another EU-customs country, and destination flag otherwise', () => {
    // Same country as sender -> country flag
    expect(resolveDisplayFlag('DE', 'DE')?.flagCode).toBe('DE');
    expect(resolveDisplayFlag('Germany (DE)', 'DE')?.relation).toBe('domestic');

    // Another country in EU customs territory -> EU flag
    expect(resolveDisplayFlag('FR', 'DE')?.flagCode).toBe('EU');
    expect(resolveDisplayFlag('Monaco (MC)', 'DE')?.flagCode).toBe('EU');
    expect(resolveDisplayFlag('XI', 'DE')?.flagCode).toBe('EU');

    // Outside EU customs territory -> destination flag (even for excluded EU-state territories!)
    expect(resolveDisplayFlag('CH', 'DE')?.flagCode).toBe('CH');
    expect(resolveDisplayFlag('US', 'DE')?.flagCode).toBe('US');
    expect(resolveDisplayFlag('GB', 'DE', 'SW1A 1AA')?.flagCode).toBe('GB');
    expect(resolveDisplayFlag('ES', 'DE', '51001')?.flagCode).toBe('ES'); // Ceuta excluded
    expect(resolveDisplayFlag('IT', 'DE', '23041')?.flagCode).toBe('IT'); // Livigno excluded
    expect(resolveDisplayFlag('FO', 'DE')?.flagCode).toBe('FO'); // Faroe Islands excluded
  });
});
