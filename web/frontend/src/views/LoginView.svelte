<script lang="ts">
  import { LoaderCircle } from '@lucide/svelte';
  import OkuriLogo from '../lib/components/OkuriLogo.svelte';
  import type { Identity } from '../lib/api';
  import { sanitizeReturnTo } from '../lib/router';
  import type { ThemePreference } from '../lib/theme.svelte';
  import { getLocale, setLocale, t, type Locale } from '../lib/i18n.svelte';

  interface Props {
    themePref: ThemePreference;
    onToggleTheme: () => void;
    onAuthenticated: (identity: Identity) => void;
    errorMessage?: string;
  }

  let { themePref, onToggleTheme, onAuthenticated, errorMessage = '' }: Props = $props();

  let spnegoBusy = $state(false);
  let spnegoFailed = $state(false);
  let localError = $state('');

  const displayError = $derived(localError || errorMessage);

  const oidcLoginHref = $derived.by(() => {
    if (typeof window === 'undefined') return '/auth/login';
    const explicitNext = sanitizeReturnTo(new URLSearchParams(window.location.search).get('next'));
    if (explicitNext) {
      return `/auth/login?next=${encodeURIComponent(explicitNext)}`;
    }
    const path = `${window.location.pathname || '/'}${window.location.search || ''}`;
    if (!path || path === '/' || path.startsWith('/auth/')) {
      return '/auth/login';
    }
    return `/auth/login?next=${encodeURIComponent(path)}`;
  });

  const locales: { code: Locale; label: string }[] = [
    { code: 'en', label: 'EN' },
    { code: 'de', label: 'DE' },
    { code: 'jp', label: 'JP' }
  ];

  async function loginWithSPNEGO(): Promise<void> {
    if (spnegoBusy) return;
    spnegoBusy = true;
    spnegoFailed = false;
    localError = '';
    try {
      const resp = await fetch('/auth/negotiate', {
        method: 'GET',
        headers: { Accept: 'application/json' },
        credentials: 'include'
      });
      if (resp.ok) {
        const id = (await resp.json()) as Identity;
        onAuthenticated(id);
        return;
      }
      spnegoFailed = true;
      const bodyText = (await resp.text()).trim().toLowerCase();
      if (resp.status === 401) {
        if (bodyText.includes('invalid') || bodyText.includes('expired')) {
          localError = t('login.errInvalidTicket');
        } else {
          localError = t('login.errNoTicket');
        }
      } else if (resp.status === 403) {
        localError = t('login.errForbidden');
      } else if (resp.status === 503) {
        localError = t('login.errUnavailable');
      } else {
        localError = `SPNEGO HTTP ${resp.status}${bodyText ? `: ${bodyText}` : ''}`;
      }
    } catch {
      spnegoFailed = true;
      localError = t('login.errNetwork');
    } finally {
      spnegoBusy = false;
    }
  }
</script>

<main class="flex min-h-screen items-center justify-center p-6" style="background: var(--bg-canvas);">
  <div
    class="w-full max-w-md rounded-2xl border p-8 shadow-xl"
    style="background: var(--bg-main); border-color: var(--border-color);"
  >
    <div class="mb-6 flex items-center justify-between gap-2">
      <a
        href="/"
        class="flex items-center gap-3.5 rounded-md transition-opacity hover:opacity-85 focus:outline-none focus-visible:ring-2"
        style="color: inherit; text-decoration: none;"
        title="okuri — Home"
      >
        <OkuriLogo size={56} />
        <div>
          <h1 class="text-2xl font-bold tracking-tight">okuri</h1>
          <p class="text-xs" style="color: var(--text-muted);">{t('app.taglineFull')}</p>
        </div>
      </a>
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

    {#if displayError}
      <div
        class="mb-4 rounded-lg border px-3 py-2.5 text-xs font-medium leading-relaxed"
        style="background: var(--status-err-bg); color: var(--status-err-fg); border-color: var(--status-err-fg);"
        role="alert"
      >
        {displayError}
      </div>
    {/if}

    <p class="mb-5 text-sm" style="color: var(--text-muted);">
      {t('login.policy')}
    </p>

    <div class="space-y-3">
      <a
        href={oidcLoginHref}
        class="block w-full rounded-lg px-4 py-2.5 text-center text-sm font-semibold text-white"
        style="background: var(--accent-strong);"
      >
        {t('login.oidc')}
      </a>
      <button
        type="button"
        disabled={spnegoBusy}
        onclick={loginWithSPNEGO}
        class="flex w-full items-center justify-center gap-2 rounded-lg border px-4 py-2.5 text-sm font-semibold transition-colors disabled:opacity-70"
        style={spnegoFailed
          ? 'border-color: var(--status-err-fg); background: var(--status-err-bg); color: var(--status-err-fg);'
          : 'border-color: var(--border-color); background: var(--bg-card); color: var(--text-main);'}
      >
        {#if spnegoBusy}
          <LoaderCircle size={16} class="animate-spin" />
          <span>{t('login.spnegoBusy')}</span>
        {:else}
          <span>{t('login.spnego')}</span>
        {/if}
      </button>
    </div>
  </div>
</main>
