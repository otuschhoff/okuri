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
  import {
    dateFormatPresetLabel,
    formatDate,
    formatDateTime,
    getGlobalDateFormat,
    getUserDateFormatPref,
    setGlobalDateFormat,
    setUserDateFormatPref,
    type DateFormatPreset,
    type UserDateFormatPref
  } from '../lib/dateformat.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  interface KeytabRotationStatus {
    enabled: boolean;
    configured?: boolean;
    background?: boolean;
    principal?: string;
    realm?: string;
    current_kvno?: number;
    interval?: string;
    key_timestamp?: string;
    last_rotated_at?: string;
    next_rotation_at?: string;
    last_error?: string;
    additional_spns?: string[];
  }

  interface EInvoiceStatus {
    enabled: boolean;
    profile: string;
    guideline_id?: string;
    attachment_filename?: string;
    default_currency?: string;
    default_vat_rate?: number;
    default_payment_days?: number;
  }

  interface SettingsResponse {
    read_only: boolean;
    storage_mode: string;
    date_format?: string;
    carrier_mode: string;
    carrier_mode_label?: string;
    carrier_providers?: {
      native_ready?: boolean;
      legacy_ready?: boolean;
    };
    keytab_rotation?: KeytabRotationStatus;
    einvoice?: EInvoiceStatus;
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
  let carrierMode = $state('disabled');
  let carrierModeLabel = $state('Disabled');
  let nativeReady = $state(false);
  let legacyReady = $state(false);
  let keytabRotation = $state<KeytabRotationStatus | null>(null);
  let einvoice = $state<EInvoiceStatus | null>(null);
  let allowedHosts = $state<string[]>([]);
  let allowedCIDRs = $state<string[]>([]);
  let devMode = $state(false);
  let syslogEnabled = $state(false);
  let oidcEnabled = $state(false);
  let spnegoEnabled = $state(false);
  let saving = $state(false);
  let savingCarrierMode = $state(false);
  let savingDateFormat = $state(false);
  let rotatingKeytab = $state(false);
  let statusMsg = $state('');
  let error = $state('');

  const isAdmin = $derived(identity.role === 'admin');

  function applySettingsResp(resp: SettingsResponse): void {
    storageMode = resp.storage_mode;
    if (resp.date_format) {
      setGlobalDateFormat(resp.date_format);
    }
    carrierMode = resp.carrier_mode || 'disabled';
    carrierModeLabel =
      resp.carrier_mode_label ||
      (carrierMode === 'native'
        ? 'Normal (Direct Carrier APIs)'
        : carrierMode === 'soap'
          ? 'Legacy (SOAP Middleware)'
          : 'Disabled');
    nativeReady = Boolean(resp.carrier_providers?.native_ready);
    legacyReady = Boolean(resp.carrier_providers?.legacy_ready);
    keytabRotation = resp.keytab_rotation ?? null;
    einvoice = resp.einvoice ?? null;
    allowedHosts = resp.allowed_hosts ?? [];
    allowedCIDRs = resp.allowed_cidrs ?? [];
    devMode = Boolean(resp.dev_mode);
    syslogEnabled = Boolean(resp.syslog_enabled);
    oidcEnabled = Boolean(resp.oidc_enabled);
    spnegoEnabled = Boolean(resp.spnego_enabled);
    onReadOnlyChange(resp.read_only);
  }

  async function load(): Promise<void> {
    error = '';
    try {
      const resp = await apiRequest<SettingsResponse>('/api/settings');
      applySettingsResp(resp);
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
      applySettingsResp(resp);
      statusMsg = resp.read_only
        ? 'Read-only mode enabled — all modifying/destructive API actions are now blocked.'
        : 'Read-only mode disabled — modifying actions are re-enabled.';
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to update read-only setting';
    } finally {
      saving = false;
    }
  }

  async function updateCarrierMode(nextMode: 'native' | 'soap' | 'disabled'): Promise<void> {
    if (!isAdmin || savingCarrierMode || carrierMode === nextMode) return;
    savingCarrierMode = true;
    error = '';
    statusMsg = '';
    try {
      const resp = await apiRequest<SettingsResponse>('/api/settings/carrier-mode', {
        method: 'PUT',
        body: JSON.stringify({ carrier_mode: nextMode })
      });
      applySettingsResp(resp);
      statusMsg = `Carrier dispatch mode set to ${carrierModeLabel}.`;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to update carrier dispatch mode';
    } finally {
      savingCarrierMode = false;
    }
  }

  async function updateGlobalDateFormat(next: DateFormatPreset): Promise<void> {
    if (!isAdmin || savingDateFormat || getGlobalDateFormat() === next) return;
    savingDateFormat = true;
    error = '';
    statusMsg = '';
    try {
      const resp = await apiRequest<SettingsResponse>('/api/settings/date-format', {
        method: 'PUT',
        body: JSON.stringify({ date_format: next })
      });
      applySettingsResp(resp);
      statusMsg = `Global WebGUI date format set to ${dateFormatPresetLabel(next)}.`;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to update global date format';
    } finally {
      savingDateFormat = false;
    }
  }

  async function rotateKeytabNow(): Promise<void> {
    if (!isAdmin || rotatingKeytab || !keytabRotation?.enabled) return;
    rotatingKeytab = true;
    error = '';
    statusMsg = '';
    try {
      const resp = await apiRequest<{
        principal: string;
        realm?: string;
        previous_kvno: number;
        new_kvno: number;
        kpasswd_server?: string;
        reload_warning?: string;
        keytab_rotation?: KeytabRotationStatus;
      }>('/api/settings/keytab-rotate', { method: 'POST' });
      if (resp.keytab_rotation) {
        keytabRotation = resp.keytab_rotation;
      }
      statusMsg = `Rotated Kerberos keytab for ${resp.principal}${resp.realm ? `@${resp.realm}` : ''} (KVNO ${resp.previous_kvno} → ${resp.new_kvno}).${resp.reload_warning ? ` Warning: ${resp.reload_warning}` : ''}`;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Kerberos keytab rotation failed';
    } finally {
      rotatingKeytab = false;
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
    <div class="flex flex-wrap items-start justify-between gap-4">
      <div class="space-y-1">
        <div class="flex items-center gap-2">
          <h2 class="text-sm font-bold">Carrier Dispatch Mode</h2>
          <StatusBadge
            label={carrierMode === 'native' ? 'Normal' : carrierMode === 'soap' ? 'Legacy' : 'Disabled'}
            tone={carrierMode === 'native' ? 'ok' : carrierMode === 'soap' ? 'warn' : 'neutral'}
          />
        </div>
        <p class="text-xs" style="color: var(--text-muted);">
          Select how outbound carrier bookings are routed: <strong>Normal</strong> uses direct DHL Express, FedEx, and UPS REST APIs; <strong>Legacy</strong> proxies bookings through the legacy SOAP carrier middleware.
        </p>
        {#if carrierMode === 'native' && !nativeReady}
          <p class="text-[11px]" style="color: var(--status-warn-fg);">
            Note: no native REST carrier providers are currently enabled in server configuration.
          </p>
        {:else if carrierMode === 'soap' && !legacyReady}
          <p class="text-[11px]" style="color: var(--status-warn-fg);">
            Note: no legacy SOAP endpoint is currently configured in server configuration.
          </p>
        {/if}
        {#if !isAdmin}
          <p class="text-xs font-medium" style="color: var(--status-warn-fg);">
            {t('settings.adminOnly')}
          </p>
        {/if}
      </div>

      <div
        class="inline-flex rounded-md border p-0.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
        role="group"
        aria-label="Carrier Dispatch Mode"
      >
        {#each ([
          { value: 'native', label: 'Normal' },
          { value: 'soap', label: 'Legacy' },
          { value: 'disabled', label: 'Disabled' }
        ] as { value: 'native' | 'soap' | 'disabled'; label: string }[]) as opt}
          <button
            type="button"
            disabled={!isAdmin || savingCarrierMode}
            onclick={() => void updateCarrierMode(opt.value)}
            class="rounded px-3 py-1 transition-colors disabled:cursor-not-allowed disabled:opacity-50"
            style={carrierMode === opt.value
              ? opt.value === 'soap'
                ? 'background: var(--status-warn-bg); color: var(--status-warn-fg);'
                : 'background: var(--accent-strong); color: #ffffff;'
              : 'color: var(--text-muted);'}
          >
            {opt.label}
          </button>
        {/each}
      </div>
    </div>
  </section>

  {#if einvoice}
    <section class="okuri-surface rounded-xl p-5">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="space-y-1">
          <div class="flex items-center gap-2">
            <h2 class="text-sm font-bold">E-Invoicing (ZUGFeRD / Factur-X)</h2>
            <StatusBadge
              label={einvoice.enabled ? `PDF/A-3 · ${einvoice.profile}` : 'Disabled'}
              tone={einvoice.enabled ? 'ok' : 'neutral'}
            />
          </div>
          <p class="text-xs" style="color: var(--text-muted);">
            Commercial Invoice PDFs embed structured CrossIndustryInvoice XML (<code>{einvoice.attachment_filename || 'factur-x.xml'}</code>) inside ISO 19005-3 PDF/A-3 documents.
          </p>
          <div class="flex flex-wrap gap-x-4 gap-y-1 pt-1 font-mono text-[11px]" style="color: var(--text-muted);">
            <span>Profile: <strong style="color: var(--text-main);">{einvoice.profile}</strong></span>
            <span>Currency: <strong style="color: var(--text-main);">{einvoice.default_currency || 'EUR'}</strong></span>
            <span>Domestic VAT: <strong style="color: var(--text-main);">{einvoice.default_vat_rate ?? 19}%</strong></span>
            <span>Terms: <strong style="color: var(--text-main);">{einvoice.default_payment_days ?? 30}d</strong></span>
          </div>
        </div>
      </div>
    </section>
  {/if}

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

  <section class="okuri-surface space-y-4 rounded-xl p-5">
    <div class="flex flex-wrap items-start justify-between gap-4">
      <div class="space-y-1">
        <h2 class="text-sm font-bold">Date &amp; Time Format (WebGUI)</h2>
        <p class="text-xs" style="color: var(--text-muted);">
          Choose how dates and timestamps render in the browser interface. Generated shipping PDFs always keep a fixed ISO format.
        </p>
        <p class="font-mono text-[11px] tabular-nums" style="color: var(--text-muted);">
          Preview: <strong style="color: var(--text-main);">{formatDate('2026-12-15')}</strong> ·
          <strong style="color: var(--text-main);">{formatDateTime('2026-12-15T13:24:00')}</strong>
        </p>
      </div>
      <div
        class="inline-flex flex-wrap rounded-md border p-0.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
        role="group"
        aria-label="Personal date format"
      >
        {#each ([
          { value: 'default', label: `Default (${getGlobalDateFormat().toUpperCase()})` },
          { value: 'iso', label: 'ISO' },
          { value: 'de', label: 'DD.MM.YYYY' },
          { value: 'us', label: 'MM/DD/YYYY' },
          { value: 'locale', label: 'Locale' }
        ] as { value: UserDateFormatPref; label: string }[]) as opt}
          <button
            type="button"
            onclick={() => setUserDateFormatPref(opt.value)}
            class="rounded px-2.5 py-1 transition-colors"
            style={getUserDateFormatPref() === opt.value
              ? 'background: var(--accent-strong); color: #ffffff;'
              : 'color: var(--text-muted);'}
          >
            {opt.label}
          </button>
        {/each}
      </div>
    </div>

    <div class="flex flex-wrap items-center justify-between gap-4 border-t pt-3.5" style="border-color: var(--border-color);">
      <div>
        <div class="text-xs font-semibold">Global Default (All Users)</div>
        <p class="text-[11px]" style="color: var(--text-muted);">
          Applies to every user whose personal preference is set to <em>Default</em>.
          {#if !isAdmin}
            <span style="color: var(--status-warn-fg);"> ({t('settings.adminOnly')})</span>
          {/if}
        </p>
      </div>
      <div
        class="inline-flex flex-wrap rounded-md border p-0.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
        role="group"
        aria-label="Global default date format"
      >
        {#each ([
          { value: 'iso', label: 'ISO' },
          { value: 'de', label: 'DD.MM.YYYY' },
          { value: 'us', label: 'MM/DD/YYYY' },
          { value: 'locale', label: 'Locale' }
        ] as { value: DateFormatPreset; label: string }[]) as opt}
          <button
            type="button"
            disabled={!isAdmin || savingDateFormat}
            onclick={() => void updateGlobalDateFormat(opt.value)}
            class="rounded px-2.5 py-1 transition-colors disabled:cursor-not-allowed disabled:opacity-50"
            style={getGlobalDateFormat() === opt.value
              ? 'background: var(--accent-strong); color: #ffffff;'
              : 'color: var(--text-muted);'}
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
            Include records from hidden legacy/template senders ({getHiddenCompanies().join(', ')}) in Dashboard, Shipments, Recipients, Products, and Agents.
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

  {#if keytabRotation}
    <section class="okuri-surface rounded-xl p-5 text-xs">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="space-y-1">
          <div class="flex items-center gap-2">
            <h2 class="text-sm font-bold">Kerberos Keytab &amp; Principal Rotation</h2>
            <StatusBadge
              label={keytabRotation.enabled ? 'Auto-Rotation Active' : 'Disabled'}
              tone={keytabRotation.enabled ? 'ok' : 'neutral'}
            />
          </div>
          <p class="text-xs" style="color: var(--text-muted);">
            Rotates the service principal password over RFC 3244 (kpasswd) via adkit, updates all configured SPNs atomically, retains the prior KVNO, and hot-reloads the SPNEGO acceptor without restart.
          </p>
          {#if keytabRotation.enabled}
            <div class="mt-2 flex flex-wrap gap-x-4 gap-y-1 font-mono text-[11px]" style="color: var(--text-muted);">
              {#if keytabRotation.principal}
                <span>Principal: <strong style="color: var(--text-main);">{keytabRotation.principal}{keytabRotation.realm ? `@${keytabRotation.realm}` : ''}</strong></span>
              {/if}
              {#if keytabRotation.current_kvno}
                <span>KVNO: <strong style="color: var(--text-main);">{keytabRotation.current_kvno}</strong></span>
              {/if}
              {#if keytabRotation.interval}
                <span>Interval: <strong style="color: var(--text-main);">{keytabRotation.interval}</strong></span>
              {/if}
              {#if keytabRotation.last_rotated_at}
                <span>Last rotated: <strong style="color: var(--text-main);">{formatDateTime(keytabRotation.last_rotated_at)}</strong></span>
              {/if}
              {#if keytabRotation.next_rotation_at}
                <span>Next due: <strong style="color: var(--text-main);">{formatDateTime(keytabRotation.next_rotation_at)}</strong></span>
              {/if}
            </div>
            {#if keytabRotation.last_error}
              <p class="mt-1 text-[11px]" style="color: var(--status-err-fg);">
                Last rotation error: {keytabRotation.last_error}
              </p>
            {/if}
          {/if}
          {#if !isAdmin}
            <p class="text-xs font-medium" style="color: var(--status-warn-fg);">
              {t('settings.adminOnly')}
            </p>
          {/if}
        </div>

        {#if keytabRotation.enabled}
          <button
            type="button"
            disabled={!isAdmin || rotatingKeytab}
            onclick={() => void rotateKeytabNow()}
            class="rounded-lg border px-3.5 py-2 text-xs font-semibold transition-colors disabled:cursor-not-allowed disabled:opacity-50"
            style="border-color: var(--border-color); background: var(--bg-card); color: var(--text-main);"
          >
            {rotatingKeytab ? 'Rotating…' : 'Rotate Keytab Now'}
          </button>
        {/if}
      </div>
    </section>
  {/if}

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
        <dd class="mt-0.5 font-mono font-semibold">{carrierModeLabel || '…'}</dd>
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
