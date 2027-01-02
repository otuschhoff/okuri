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
  import { parseRoute, syncBrowserURL } from './lib/router';
  import { setHiddenCompanies } from './lib/visibility.svelte';
  import Sidebar, { type NavTab } from './lib/components/Sidebar.svelte';
  import CommandPalette from './lib/components/CommandPalette.svelte';
  import LoginView from './views/LoginView.svelte';
  import DashboardView from './views/DashboardView.svelte';
  import ConsignmentsView from './views/ConsignmentsView.svelte';
  import CustomersView from './views/CustomersView.svelte';
  import CustomerOrdersView from './views/CustomerOrdersView.svelte';
  import ProductsView from './views/ProductsView.svelte';
  import CarrierOrdersView from './views/CarrierOrdersView.svelte';
  import TrackingIDsView from './views/TrackingIDsView.svelte';
  import AgentsView from './views/AgentsView.svelte';
  import PackingView from './views/PackingView.svelte';
  import CarrierBridgeView from './views/CarrierBridgeView.svelte';
  import MasterDataView from './views/MasterDataView.svelte';
  import RoutingView from './views/RoutingView.svelte';
  import PrefCalcView from './views/PrefCalcView.svelte';
  import MigrationView from './views/MigrationView.svelte';
  import AuditView from './views/AuditView.svelte';
  import SettingsView from './views/SettingsView.svelte';

  const initialRoute =
    typeof window !== 'undefined'
      ? parseRoute(window.location.pathname, window.location.search)
      : { tab: 'dashboard' as NavTab };

  let identity = $state<Identity | null>(null);
  let checkingAuth = $state(true);
  let activeTab = $state<NavTab>(initialRoute.tab);
  let routeObjectId = $state<string | undefined>(initialRoute.objectId);
  let routeQuery = $state<string | undefined>(initialRoute.query);
  let paletteOpen = $state(false);
  let readOnly = $state(false);
  let themePref = $state<ThemePreference>(loadThemePreference());

  function navigate(tab: NavTab, objectId?: string, query?: string, replace = false): void {
    activeTab = tab;
    routeObjectId = objectId?.trim() || undefined;
    routeQuery = query?.trim() || undefined;
    syncBrowserURL(tab, routeObjectId, routeQuery, replace);
  }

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
        const settings = await apiRequest<{ read_only: boolean; hidden_companies?: string[] }>('/api/settings');
        readOnly = Boolean(settings.read_only);
        setHiddenCompanies(settings.hidden_companies);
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
    if (typeof window !== 'undefined') {
      const parsed = parseRoute(window.location.pathname, window.location.search);
      activeTab = parsed.tab;
      routeObjectId = parsed.objectId;
      routeQuery = parsed.query;
    }
    identity = me;
    setCSRFToken(me.csrf_token);
    try {
      const settings = await apiRequest<{ read_only: boolean; hidden_companies?: string[] }>('/api/settings');
      readOnly = Boolean(settings.read_only);
      setHiddenCompanies(settings.hidden_companies);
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
    // Normalize bare "/" to "/dashboard" via replaceState without adding history noise.
    if (window.location.pathname === '/') {
      syncBrowserURL(activeTab, routeObjectId, routeQuery, true);
    }
    void loadMe();

    const onPopState = () => {
      const parsed = parseRoute(window.location.pathname, window.location.search);
      activeTab = parsed.tab;
      routeObjectId = parsed.objectId;
      routeQuery = parsed.query;
    };
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        paletteOpen = !paletteOpen;
      }
    };
    window.addEventListener('popstate', onPopState);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('popstate', onPopState);
      window.removeEventListener('keydown', onKey);
    };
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
      onSelect={(tab) => navigate(tab)}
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
            onclick={() => navigate('settings')}
            class="underline font-semibold"
          >
            {t('nav.settings')}
          </button>
        </div>
      {/if}
      {#if activeTab === 'dashboard'}
        <DashboardView />
      {:else if activeTab === 'consignments'}
        <ConsignmentsView
          isAdmin={identity.role === 'admin'}
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('consignments', id)}
          onNavigate={navigate}
        />
      {:else if activeTab === 'customers'}
        <CustomersView
          {readOnly}
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('customers', id)}
          onNavigate={navigate}
        />
      {:else if activeTab === 'customer-orders'}
        <CustomerOrdersView
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('customer-orders', id)}
          onNavigate={navigate}
        />
      {:else if activeTab === 'products'}
        <ProductsView
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('products', id)}
          onNavigate={navigate}
        />
      {:else if activeTab === 'carrier-orders'}
        <CarrierOrdersView
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('carrier-orders', id)}
          onNavigate={navigate}
        />
      {:else if activeTab === 'tracking-ids'}
        <TrackingIDsView
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('tracking-ids', id)}
          onNavigate={navigate}
        />
      {:else if activeTab === 'agents'}
        <AgentsView
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('agents', id)}
          onNavigate={navigate}
        />
      {:else if activeTab === 'packing'}
        <PackingView
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('packing', id)}
          onNavigate={navigate}
        />
      {:else if activeTab === 'carrier'}
        <CarrierBridgeView onNavigate={navigate} />
      {:else if activeTab === 'masterdata'}
        <MasterDataView
          selectedId={routeObjectId}
          initialQuery={routeQuery}
          onSelectId={(id, q) => navigate('masterdata', id, q)}
        />
      {:else if activeTab === 'routing'}
        <RoutingView
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('routing', id)}
          onNavigate={navigate}
        />
      {:else if activeTab === 'prefcalc'}
        <PrefCalcView />
      {:else if activeTab === 'migration'}
        <MigrationView />
      {:else if activeTab === 'audit'}
        <AuditView onNavigate={navigate} />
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
    onSelect={(tab, objectId, q) => navigate(tab, objectId, q)}
  />
{/if}
