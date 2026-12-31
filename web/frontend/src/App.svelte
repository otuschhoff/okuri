<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, setCSRFToken, type Identity } from './lib/api';
  import {
    applyTheme,
    loadThemePreference,
    nextThemePreference,
    type ThemePreference
  } from './lib/theme.svelte';
  import { t } from './lib/i18n.svelte';
  import Sidebar, { type NavTab } from './lib/components/Sidebar.svelte';
  import CommandPalette from './lib/components/CommandPalette.svelte';
  import LoginView from './views/LoginView.svelte';
  import DashboardView from './views/DashboardView.svelte';
  import ConsignmentsView from './views/ConsignmentsView.svelte';
  import CustomersView from './views/CustomersView.svelte';
  import PackingView from './views/PackingView.svelte';
  import CarrierBridgeView from './views/CarrierBridgeView.svelte';
  import MasterDataView from './views/MasterDataView.svelte';
  import RoutingView from './views/RoutingView.svelte';
  import PrefCalcView from './views/PrefCalcView.svelte';
  import MigrationView from './views/MigrationView.svelte';
  import AuditView from './views/AuditView.svelte';
  import SettingsView from './views/SettingsView.svelte';

  let identity = $state<Identity | null>(null);
  let checkingAuth = $state(true);
  let activeTab = $state<NavTab>('dashboard');
  let paletteOpen = $state(false);
  let readOnly = $state(false);
  let themePref = $state<ThemePreference>(loadThemePreference());

  function toggleTheme(): void {
    themePref = nextThemePreference(themePref);
    applyTheme(themePref);
  }

  async function loadMe(): Promise<void> {
    checkingAuth = true;
    try {
      const me = await apiRequest<Identity>('/api/me');
      identity = me;
      setCSRFToken(me.csrf_token);
      try {
        const settings = await apiRequest<{ read_only: boolean }>('/api/settings');
        readOnly = Boolean(settings.read_only);
      } catch {
        // Ignore settings preload error.
      }
    } catch {
      identity = null;
      setCSRFToken('');
    } finally {
      checkingAuth = false;
    }
  }

  async function handleAuthenticated(me: Identity): Promise<void> {
    identity = me;
    setCSRFToken(me.csrf_token);
    try {
      const settings = await apiRequest<{ read_only: boolean }>('/api/settings');
      readOnly = Boolean(settings.read_only);
    } catch {
      // Ignore settings preload error.
    }
  }

  async function logout(): Promise<void> {
    try {
      await apiRequest('/auth/logout', { method: 'POST' });
    } catch {
      // Ignore errors on sign-out and clear local identity.
    }
    identity = null;
    setCSRFToken('');
  }

  onMount(() => {
    applyTheme(themePref);
    void loadMe();

    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        paletteOpen = !paletteOpen;
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  });
</script>

{#if checkingAuth}
  <main class="flex h-screen items-center justify-center text-sm" style="color: var(--text-muted);">
    {t('app.loading')}
  </main>
{:else if !identity}
  <LoginView {themePref} onToggleTheme={toggleTheme} onAuthenticated={(id) => void handleAuthenticated(id)} />
{:else}
  <div class="flex h-screen overflow-hidden" style="background: var(--bg-canvas);">
    <Sidebar
      {activeTab}
      {identity}
      {themePref}
      onSelect={(tab) => (activeTab = tab)}
      onToggleTheme={toggleTheme}
      onOpenPalette={() => (paletteOpen = true)}
      onLogout={logout}
    />
    <main class="flex min-h-0 flex-1 flex-col overflow-y-auto px-4 pt-4 pb-3">
      {#if readOnly}
        <div
          class="mb-4 flex items-center justify-between rounded-lg border px-3 py-2 text-xs font-medium"
          style="background: var(--status-warn-bg); color: var(--status-warn-fg); border-color: var(--status-warn-fg);"
        >
          <span>{t('app.readonlyBanner')}</span>
          <button
            type="button"
            onclick={() => (activeTab = 'settings')}
            class="underline font-semibold"
          >
            {t('nav.settings')}
          </button>
        </div>
      {/if}
      {#if activeTab === 'dashboard'}
        <DashboardView />
      {:else if activeTab === 'consignments'}
        <ConsignmentsView />
      {:else if activeTab === 'customers'}
        <CustomersView {readOnly} />
      {:else if activeTab === 'packing'}
        <PackingView />
      {:else if activeTab === 'carrier'}
        <CarrierBridgeView />
      {:else if activeTab === 'masterdata'}
        <MasterDataView />
      {:else if activeTab === 'routing'}
        <RoutingView />
      {:else if activeTab === 'prefcalc'}
        <PrefCalcView />
      {:else if activeTab === 'migration'}
        <MigrationView />
      {:else if activeTab === 'audit'}
        <AuditView />
      {:else if activeTab === 'settings'}
        <SettingsView
          {identity}
          {themePref}
          {readOnly}
          onToggleTheme={toggleTheme}
          onReadOnlyChange={(enabled) => (readOnly = enabled)}
        />
      {/if}
    </main>
  </div>

  <CommandPalette
    open={paletteOpen}
    onClose={() => (paletteOpen = false)}
    onSelect={(tab) => (activeTab = tab)}
  />
{/if}
