<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type Identity } from '../lib/api';
  import type { ThemePreference } from '../lib/theme.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  interface SettingsResponse {
    read_only: boolean;
    storage_mode: string;
    carrier_mode: string;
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
    <h1 class="text-xl font-bold">Settings</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Operational safety controls, display preferences, and runtime session details.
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
          <h2 class="text-sm font-bold">Read-Only Mode</h2>
          <StatusBadge
            label={readOnly ? 'READ-ONLY ACTIVE' : 'WRITES ENABLED'}
            tone={readOnly ? 'warn' : 'ok'}
          />
        </div>
        <p class="text-xs" style="color: var(--text-muted);">
          When enabled, all destructive and modifying API requests (creating consignments, state transitions,
          packing edits, master data updates, and carrier label submissions) are blocked server-side with HTTP 503.
        </p>
        {#if !isAdmin}
          <p class="text-xs font-medium" style="color: var(--status-warn-fg);">
            Only users with the <code>admin</code> role can change this setting.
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
        {saving ? 'Updating…' : readOnly ? 'Disable Read-Only' : 'Enable Read-Only'}
      </button>
    </div>
  </section>

  <section class="okuri-surface rounded-xl p-5">
    <div class="flex items-center justify-between gap-4">
      <div>
        <h2 class="text-sm font-bold">Appearance</h2>
        <p class="text-xs" style="color: var(--text-muted);">
          Switch between Dark, Light, and System color themes.
        </p>
      </div>
      <button
        type="button"
        onclick={onToggleTheme}
        class="rounded-md border px-3 py-1.5 text-xs font-semibold capitalize"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        Theme: {themePref}
      </button>
    </div>
  </section>

  <section class="okuri-surface rounded-xl p-5 text-xs">
    <h2 class="mb-3 text-sm font-bold">Runtime &amp; Session</h2>
    <dl class="grid grid-cols-1 gap-2 sm:grid-cols-2">
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">Signed-in User</dt>
        <dd class="mt-0.5 font-mono font-semibold">{identity.display_name || identity.username}</dd>
      </div>
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">Role &amp; Provider</dt>
        <dd class="mt-0.5 font-mono font-semibold uppercase">{identity.role} · {identity.provider}</dd>
      </div>
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">Storage Mode</dt>
        <dd class="mt-0.5 font-mono font-semibold">{storageMode || '…'}</dd>
      </div>
      <div class="rounded-md p-2.5" style="background: var(--bg-card);">
        <dt style="color: var(--text-muted);">Carrier Bridge</dt>
        <dd class="mt-0.5 font-mono font-semibold">{carrierMode || '…'}</dd>
      </div>
    </dl>
  </section>
</div>
