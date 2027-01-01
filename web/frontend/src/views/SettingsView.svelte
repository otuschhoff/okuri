<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type Identity } from '../lib/api';
  import type { ThemePreference } from '../lib/theme.svelte';
  import {
    detectBrowserLocale,
    getLocalePreference,
    setLocalePreference,
    t,
    type LocalePreference
  } from '../lib/i18n.svelte';
  import {
    getHiddenCompanies,
    getIncludeHidden,
    hasHiddenCompanies,
    setIncludeHidden
  } from '../lib/visibility.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  interface SettingsResponse {
    read_only: boolean;
    storage_mode: string;
    carrier_mode: string;
    allowed_hosts?: string[];
    allowed_cidrs?: string[];
    dev_mode?: boolean;
    syslog_enabled?: boolean;
    oidc_enabled?: boolean;
    spnego_enabled?: boolean;
  }

  interface Props {
    identity: Identity;
    themePref: ThemePreference;
    readOnly: boolean;
    onToggleTheme: () => void;
    onReadOnlyChange: (enabled: boolean) => void;
  }

  let { identity, themePref, readOnly, onToggleTheme, onReadOnlyChange }: Props = $props();

  let storageMode = $state('');
  let carrierMode = $state('');
  let allowedHosts = $state<string[]>([]);
  let allowedCIDRs = $state<string[]>([]);
  let devMode = $state(false);
  let syslogEnabled = $state(false);
  let oidcEnabled = $state(false);
  let spnegoEnabled = $state(false);
  let saving = $state(false);
  let statusMsg = $state('');
  let error = $state('');

  const isAdmin = $derived(identity.role === 'admin');

  async function load(): Promise<void> {
    error = '';
    try {
      const resp = await apiRequest<SettingsResponse>('/api/settings');
      storageMode = resp.storage_mode;
      carrierMode = resp.carrier_mode || 'disabled';
      allowedHosts = resp.allowed_hosts ?? [];
      allowedCIDRs = resp.allowed_cidrs ?? [];
      devMode = Boolean(resp.dev_mode);
      syslogEnabled = Boolean(resp.syslog_enabled);
      oidcEnabled = Boolean(resp.oidc_enabled);
      spnegoEnabled = Boolean(resp.spnego_enabled);
      onReadOnlyChange(resp.read_only);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load settings';
    }
  }

  async function toggleReadOnly(): Promise<void> {
    if (!isAdmin || saving) return;
    saving = true;
    error = '';
    statusMsg = '';
    const next = !readOnly;
    try {
      const resp = await apiRequest<SettingsResponse>('/api/settings/read-only', {
        method: 'PUT',
        body: JSON.stringify({ read_only: next })
      });
      onReadOnlyChange(resp.read_only);
      statusMsg = resp.read_only
        ? 'Read-only mode enabled — all modifying/destructive API actions are now blocked.'
        : 'Read-only mode disabled — modifying actions are re-enabled.';
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to update read-only setting';
    } finally {
      saving = false;
    }
  }

  onMount(() => {
    void load();
  });
</script>

<div class="max-w-3xl space-y-6">
  <div>
    <h1 class="text-xl font-bold">{t('settings.title')}</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      {t('settings.subtitle')}
    </p>
  </div>

  {#if statusMsg}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-ok-bg); color: var(--status-ok-fg);">
      {statusMsg}
    </div>
  {/if}
  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <section class="okuri-surface rounded-xl p-5">
    <div class="flex flex-wrap items-start justify-between gap-4">
      <div class="space-y-1">
        <div class="flex items-center gap-2">
          <h2 class="text-sm font-bold">{t('settings.readOnlyTitle')}</h2>
          <StatusBadge
            label={readOnly ? t('settings.readOnlyActive') : t('settings.writesEnabled')}
            tone={readOnly ? 'warn' : 'ok'}
          />
        </div>
        <p class="text-xs" style="color: var(--text-muted);">
          {t('settings.readOnlyDesc')}
        </p>
        {#if !isAdmin}
          <p class="text-xs font-medium" style="color: var(--status-warn-fg);">
            {t('settings.adminOnly')}
          </p>
        {/if}
      </div>

      <button
        type="button"
        role="switch"
        aria-checked={readOnly}
        disabled={!isAdmin || saving}
        onclick={toggleReadOnly}
        class="rounded-lg px-4 py-2 text-xs font-semibold transition-colors disabled:opacity-50"
        style={readOnly
          ? 'background: var(--status-warn-bg); color: var(--status-warn-fg); border: 1px solid var(--status-warn-fg);'
          : 'background: var(--accent-strong); color: #ffffff;'}
      >
        {saving ? '…' : readOnly ? t('settings.disableReadOnly') : t('settings.enableReadOnly')}
      </button>
    </div>
  </section>

  <section class="okuri-surface rounded-xl p-5">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div>
        <h2 class="text-sm font-bold">{t('settings.languageTitle')}</h2>
        <p class="text-xs" style="color: var(--text-muted);">
          {t('settings.languageDesc')}
        </p>
      </div>
      <div
        class="inline-flex rounded-md border p-0.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
        role="group"
        aria-label={t('settings.languageTitle')}
      >
        {#each ([
          { code: 'auto', label: `Auto (${detectBrowserLocale().toUpperCase()})` },
          { code: 'en', label: 'English (EN)' },
          { code: 'de', label: 'Deutsch (DE)' },
          { code: 'jp', label: '日本語 (JP)' }
        ] as { code: LocalePreference; label: string }[]) as opt}
          <button
            type="button"
            onclick={() => setLocalePreference(opt.code)}
            class="rounded px-3 py-1 transition-colors"
            style={getLocalePreference() === opt.code ? 'background: var(--accent-strong); color: #ffffff;' : 'color: var(--text-muted);'}
          >
            {opt.label}
          </button>
        {/each}
      </div>
    </div>
  </section>

  {#if hasHiddenCompanies()}
    <section class="okuri-surface rounded-xl p-5">
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h2 class="text-sm font-bold">Demo / Template Data</h2>
          <p class="text-xs" style="color: var(--text-muted);">
            Include records from hidden legacy/template companies ({getHiddenCompanies().join(', ')}) in Dashboard, Consignments, Customers, Products, and Agents.
          </p>
        </div>
        <div
          class="inline-flex rounded-md border p-0.5 text-xs font-semibold"
          style="border-color: var(--border-color); background: var(--bg-card);"
          role="group"
          aria-label="Show demo or template data"
        >
          <button
            type="button"
            onclick={() => setIncludeHidden(false)}
            class="rounded px-3 py-1 transition-colors"
            style={!getIncludeHidden() ? 'background: var(--accent-strong); color: #ffffff;' : 'color: var(--text-muted);'}
          >
            No
          </button>
          <button
            type="button"
            onclick={() => setIncludeHidden(true)}
            class="rounded px-3 py-1 transition-colors"
            style={getIncludeHidden() ? 'background: var(--status-warn-bg); color: var(--status-warn-fg);' : 'color: var(--text-muted);'}
          >
            Yes
          </button>
        </div>
      </div>
    </section>
  {/if}

  <section class="okuri-surface rounded-xl p-5">
    <div class="flex items-center justify-between gap-4">
      <div>
        <h2 class="text-sm font-bold">{t('settings.appearanceTitle')}</h2>
        <p class="text-xs" style="color: var(--text-muted);">
          {t('settings.appearanceDesc')}
        </p>
      </div>
      <button
        type="button"
        onclick={onToggleTheme}
        class="rounded-md border px-3 py-1.5 text-xs font-semibold capitalize"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        {themePref === 'dark' ? t('theme.dark') : themePref === 'light' ? t('theme.light') : t('theme.system')}
      </button>
    </div>
  </section>

  <section class="okuri-surface rounded-xl p-5 text-xs">
    <h2 class="mb-3 text-sm font-bold">{t('settings.runtimeTitle')}</h2>
    <dl class="grid grid-cols-1 gap-2 sm:grid-cols-2">
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">{t('settings.signedInUser')}</dt>
        <dd class="mt-0.5 font-mono font-semibold">{identity.display_name || identity.username}</dd>
      </div>
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">{t('settings.roleProvider')}</dt>
        <dd class="mt-0.5 font-mono font-semibold uppercase">{identity.role} · {identity.provider}</dd>
      </div>
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">{t('settings.storageMode')}</dt>
        <dd class="mt-0.5 font-mono font-semibold">{storageMode || '…'}</dd>
      </div>
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">{t('settings.carrierBridge')}</dt>
        <dd class="mt-0.5 font-mono font-semibold">{carrierMode || '…'}</dd>
      </div>
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">Security Mode / SIEM Syslog</dt>
        <dd class="mt-0.5 font-mono font-semibold">
          {devMode ? 'dev_mode (relaxed)' : 'production (strict)'} · syslog {syslogEnabled ? 'on' : 'off'}
        </dd>
      </div>
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">Auth Providers</dt>
        <dd class="mt-0.5 font-mono font-semibold">
          {[spnegoEnabled ? 'Kerberos SPNEGO' : '', oidcEnabled ? 'Entra ID OIDC' : ''].filter(Boolean).join(' + ') || 'none'}
        </dd>
      </div>
      <div class="rounded-md p-2.5 sm:col-span-2" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">Allowed Hosts (Host Header)</dt>
        <dd class="mt-0.5 select-text font-mono font-semibold">
          {allowedHosts.length > 0 ? allowedHosts.join(', ') : 'unrestricted (all hosts)'}
        </dd>
      </div>
      <div class="rounded-md p-2.5 sm:col-span-2" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">Allowed Client Subnets (CIDRs)</dt>
        <dd class="mt-0.5 select-text font-mono font-semibold">
          {allowedCIDRs.length > 0 ? allowedCIDRs.join(', ') : 'unrestricted (all client IPs)'}
        </dd>
      </div>
    </dl>
  </section>
</div>
