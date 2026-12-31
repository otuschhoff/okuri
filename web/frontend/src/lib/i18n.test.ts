import { describe, expect, it } from 'vitest';
import { getLocale, intlLocale, normalizeLocale, setLocale, t } from './i18n.svelte';

describe('i18n locale switching (en, de, jp)', () => {
  it('normalizes language codes cleanly', () => {
    expect(normalizeLocale('de-DE')).toBe('de');
    expect(normalizeLocale('ja-JP')).toBe('jp');
    expect(normalizeLocale('jp')).toBe('jp');
    expect(normalizeLocale('en-US')).toBe('en');
    expect(normalizeLocale('unknown')).toBe('en');
  });

  it('translates UI strings and states across en, de, and jp', () => {
    setLocale('en');
    expect(getLocale()).toBe('en');
    expect(intlLocale()).toBe('en');
    expect(t('nav.consignments')).toBe('Consignments');
    expect(t('state.O')).toBe('Open');

    setLocale('de');
    expect(getLocale()).toBe('de');
    expect(intlLocale()).toBe('de');
    expect(t('nav.consignments')).toBe('Sendungen');
    expect(t('state.O')).toBe('Offen');

    setLocale('jp');
    expect(getLocale()).toBe('jp');
    expect(intlLocale()).toBe('ja');
    expect(t('nav.consignments')).toBe('出荷一覧');
    expect(t('state.O')).toBe('未処理');

    setLocale('en');
  });
});
