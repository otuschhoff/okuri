<script lang="ts">
  import OkuriLogo from '../lib/components/OkuriLogo.svelte';
  import type { ThemePreference } from '../lib/theme.svelte';
  import { getLocale, setLocale, t, type Locale } from '../lib/i18n.svelte';

  interface Props {
    themePref: ThemePreference;
    onToggleTheme: () => void;
    errorMessage?: string;
  }

  let { themePref, onToggleTheme, errorMessage = '' }: Props = $props();
  const locales: { code: Locale; label: string }[] = [
    { code: 'en', label: 'EN' },
    { code: 'de', label: 'DE' },
    { code: 'jp', label: 'JP' }
  ];
</script>

<main class="flex min-h-screen items-center justify-center p-6" style="background: var(--bg-canvas);">
  <div
    class="w-full max-w-md rounded-2xl border p-8 shadow-xl"
    style="background: var(--bg-main); border-color: var(--border-color);"
  >
    <div class="mb-6 flex items-center justify-between gap-2">
      <div class="flex items-center gap-3.5">
        <OkuriLogo size={56} />
        <div>
          <h1 class="text-2xl font-bold tracking-tight">okuri</h1>
          <p class="text-xs" style="color: var(--text-muted);">{t('app.taglineFull')}</p>
        </div>
      </div>
      <div class="flex flex-col items-end gap-1.5">
        <div
          class="inline-flex rounded border p-0.5 text-[10px] font-bold"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          {#each locales as loc}
            <button
              type="button"
              onclick={() => setLocale(loc.code)}
              class="rounded px-1.5 py-0.5"
              style={getLocale() === loc.code ? 'background: var(--accent-strong); color: #ffffff;' : 'color: var(--text-muted);'}
            >
              {loc.label}
            </button>
          {/each}
        </div>
        <button
          type="button"
          onclick={onToggleTheme}
          class="rounded-md border px-2 py-0.5 text-[11px] font-medium"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          {themePref}
        </button>
      </div>
    </div>

    {#if errorMessage}
      <div
        class="mb-4 rounded-lg px-3 py-2 text-xs font-medium"
        style="background: var(--status-err-bg); color: var(--status-err-fg);"
      >
        {errorMessage}
      </div>
    {/if}

    <p class="mb-5 text-sm" style="color: var(--text-muted);">
      {t('login.policy')}
    </p>

    <div class="space-y-3">
      <a
        href="/auth/login"
        class="block w-full rounded-lg px-4 py-2.5 text-center text-sm font-semibold text-white"
        style="background: var(--accent-strong);"
      >
        {t('login.oidc')}
      </a>
      <a
        href="/auth/negotiate"
        class="block w-full rounded-lg border px-4 py-2.5 text-center text-sm font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card); color: var(--text-main);"
      >
        {t('login.spnego')}
      </a>
    </div>
  </div>
</main>
