import { describe, expect, it } from 'vitest';
import { applyTheme, nextThemePreference, resolveTheme } from './theme.svelte';

describe('theme management', () => {
  it('resolves explicit dark and light preferences', () => {
    expect(resolveTheme('dark', false)).toBe('dark');
    expect(resolveTheme('light', true)).toBe('light');
  });

  it('resolves system preference from OS media query', () => {
    expect(resolveTheme('system', true)).toBe('dark');
    expect(resolveTheme('system', false)).toBe('light');
  });

  it('cycles dark -> light -> system -> dark', () => {
    expect(nextThemePreference('dark')).toBe('light');
    expect(nextThemePreference('light')).toBe('system');
    expect(nextThemePreference('system')).toBe('dark');
  });

  it('applies data-theme attribute to documentElement', () => {
    const resolved = applyTheme('light');
    expect(resolved).toBe('light');
    expect(document.documentElement.getAttribute('data-theme')).toBe('light');
  });
});
