<script lang="ts">
  import { onMount } from 'svelte';
  import { AlertTriangle, CheckCircle2, RefreshCw, X } from '@lucide/svelte';
  import {
    apiRequest,
    attemptAutoRelogin,
    configureAuthRecovery,
    setAuthSessionActive,
    setCSRFToken,
    type AuthRecoveryFailure,
    type Identity
  } from './lib/api';
  import {
    applyTheme,
    loadThemePreference,
    nextThemePreference,
    type ThemePreference
  } from './lib/theme.svelte';
  import { t } from './lib/i18n.svelte';
  import { parseRoute, sanitizeReturnTo, syncBrowserURL } from './lib/router';
  import { setGlobalDateFormat } from './lib/dateformat.svelte';
  import { setCompanyOrigins } from './lib/companyOrigins.svelte';
  import { setHiddenCompanies } from './lib/visibility.svelte';
  import Sidebar, { type NavTab } from './lib/components/Sidebar.svelte';
  import CommandPalette from './lib/components/CommandPalette.svelte';
  import HelpModal from './lib/components/HelpModal.svelte';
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
  let pendingReturnTo = $state<string | null>(
    typeof window !== 'undefined'
      ? sanitizeReturnTo(new URLSearchParams(window.location.search).get('next'))
      : null
  );
  let paletteOpen = $state(false);
  let helpOpen = $state(false);
  let readOnly = $state(false);
  let themePref = $state<ThemePreference>(loadThemePreference());
  let authWarning = $state<AuthRecoveryFailure | null>(null);
  let retryingSSO = $state(false);
  let sessionRestoredMsg = $state('');
  let loginErrorMessage = $state('');
  let restoredTimer: ReturnType<typeof setTimeout> | null = null;

  const oidcReloginHref = $derived.by(() => {
    if (typeof window === 'undefined') return '/auth/login';
    const path = `${window.location.pathname || '/'}${window.location.search || ''}`;
    if (!path || path === '/' || path.startsWith('/auth/')) {
      return '/auth/login';
    }
    return `/auth/login?next=${encodeURIComponent(path)}`;
  });

  function showRestoredNotice(msg: string): void {
    sessionRestoredMsg = msg;
    if (restoredTimer) clearTimeout(restoredTimer);
    restoredTimer = setTimeout(() => {
      sessionRestoredMsg = '';
    }, 5000);
  }

  async function retrySSORecovery(): Promise<void> {
    if (retryingSSO) return;
    retryingSSO = true;
    try {
      const recovered = await attemptAutoRelogin();
      if (recovered) {
        authWarning = null;
        identity = recovered;
        showRestoredNotice(`Session restored as ${recovered.display_name || recovered.username}.`);
      }
    } finally {
      retryingSSO = false;
    }
  }

  function openLoginScreen(): void {
    loginErrorMessage = authWarning?.reason ?? '';
    authWarning = null;
    setAuthSessionActive(false);
    setCSRFToken('');
    identity = null;
  }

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

  function consumePendingReturnTo(): boolean {
    const target = pendingReturnTo;
    if (!target || typeof window === 'undefined') return false;
    pendingReturnTo = null;
    if (target.startsWith('/api/')) {
      window.location.replace(target);
      return true;
    }
    const [pathname, searchPart] = target.split('?');
    const parsed = parseRoute(pathname, searchPart ? `?${searchPart}` : '');
    activeTab = parsed.tab;
    routeObjectId = parsed.objectId;
    routeQuery = parsed.query;
    syncBrowserURL(activeTab, routeObjectId, routeQuery, true);
    return false;
  }

  async function loadMe(): Promise<void> {
    checkingAuth = true;
    try {
      const me = await apiRequest<Identity>('/api/me', { skipAuthRecovery: true });
      identity = me;
      authWarning = null;
      loginErrorMessage = '';
      setCSRFToken(me.csrf_token);
      setAuthSessionActive(true, me.provider);
      if (consumePendingReturnTo()) return;
      try {
        const settings = await apiRequest<{
          read_only: boolean;
          hidden_companies?: string[];
          company_origins?: Record<string, string>;
          date_format?: string;
        }>('/api/settings');
        readOnly = Boolean(settings.read_only);
        setHiddenCompanies(settings.hidden_companies);
        setCompanyOrigins(settings.company_origins);
        setGlobalDateFormat(settings.date_format);
      } catch {
        // Ignore settings preload error.
      }
    } catch {
      identity = null;
      setCSRFToken('');
      setAuthSessionActive(false);
    } finally {
      checkingAuth = false;
    }
  }

  async function handleAuthenticated(me: Identity): Promise<void> {
    identity = me;
    authWarning = null;
    loginErrorMessage = '';
    setCSRFToken(me.csrf_token);
    setAuthSessionActive(true, me.provider);
    if (consumePendingReturnTo()) return;
    if (typeof window !== 'undefined') {
      const parsed = parseRoute(window.location.pathname, window.location.search);
      activeTab = parsed.tab;
      routeObjectId = parsed.objectId;
      routeQuery = parsed.query;
      syncBrowserURL(activeTab, routeObjectId, routeQuery, true);
    }
    try {
      const settings = await apiRequest<{
        read_only: boolean;
        hidden_companies?: string[];
        company_origins?: Record<string, string>;
        date_format?: string;
      }>('/api/settings');
      readOnly = Boolean(settings.read_only);
      setHiddenCompanies(settings.hidden_companies);
      setCompanyOrigins(settings.company_origins);
      setGlobalDateFormat(settings.date_format);
    } catch {
      // Ignore settings preload error.
    }
  }

  async function logout(): Promise<void> {
    setAuthSessionActive(false);
    authWarning = null;
    loginErrorMessage = '';
    try {
      await apiRequest('/auth/logout', { method: 'POST', skipAuthRecovery: true });
    } catch {
      // Ignore errors on sign-out and clear local identity.
    }
    identity = null;
    setCSRFToken('');
  }

  onMount(() => {
    applyTheme(themePref);
    configureAuthRecovery({
      onRecovered: (me) => {
        identity = me;
        authWarning = null;
        showRestoredNotice(`Session renewed automatically for ${me.display_name || me.username}.`);
      },
      onFailed: (failure) => {
        authWarning = failure;
      }
    });
    // Normalize bare "/" and legacy URL aliases (e.g. /consignments -> /shipments)
    // to their canonical GUI path via replaceState without clobbering ?next=... post-login targets.
    if (!pendingReturnTo) {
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
      configureAuthRecovery({});
      if (restoredTimer) clearTimeout(restoredTimer);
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
  <LoginView
    {themePref}
    errorMessage={loginErrorMessage}
    onToggleTheme={toggleTheme}
    onAuthenticated={(id) => void handleAuthenticated(id)}
  />
{:else}
  <div class="flex h-screen overflow-hidden" style="background: var(--bg-canvas);">
    <Sidebar
      {activeTab}
      {identity}
      {themePref}
      onSelect={(tab) => navigate(tab)}
      onToggleTheme={toggleTheme}
      onOpenPalette={() => (paletteOpen = true)}
      onOpenHelp={() => (helpOpen = true)}
      onLogout={logout}
    />
    <main class="flex min-h-0 flex-1 flex-col overflow-y-auto px-4 pt-4 pb-3">
      {#if authWarning}
        <div
          role="alert"
          class="mb-4 rounded-lg border px-3.5 py-3 text-xs shadow-sm"
          style="background: var(--status-warn-bg); color: var(--status-warn-fg); border-color: var(--status-warn-fg);"
        >
          <div class="flex items-start justify-between gap-3">
            <div class="flex min-w-0 items-start gap-2.5">
              <AlertTriangle class="mt-0.5 h-4 w-4 shrink-0" />
              <div class="space-y-1.5">
                <div class="font-bold">Session expired — automatic re-login failed</div>
                <p class="leading-relaxed opacity-90">{authWarning.reason}</p>
                <div class="flex flex-wrap items-center gap-2 pt-1">
                  <a
                    href={oidcReloginHref}
                    class="rounded-md px-2.5 py-1 text-[11px] font-semibold text-white transition-opacity hover:opacity-90"
                    style="background: var(--accent-strong); text-decoration: none;"
                  >
                    Sign in with Microsoft Entra ID
                  </a>
                  <button
                    type="button"
                    disabled={retryingSSO}
                    onclick={() => void retrySSORecovery()}
                    class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-[11px] font-semibold disabled:opacity-50"
                    style="border-color: currentColor; background: var(--bg-main); color: var(--text-main);"
                  >
                    <RefreshCw class="h-3 w-3 {retryingSSO ? 'animate-spin' : ''}" />
                    <span>{retryingSSO ? 'Retrying SSO…' : 'Retry Windows / Kerberos SSO'}</span>
                  </button>
                  <button
                    type="button"
                    onclick={() => window.location.reload()}
                    class="rounded-md border px-2.5 py-1 text-[11px] font-semibold"
                    style="border-color: currentColor; background: transparent;"
                  >
                    Reload Page
                  </button>
                  <button
                    type="button"
                    onclick={openLoginScreen}
                    class="px-1.5 py-1 text-[11px] font-semibold underline underline-offset-2"
                  >
                    Open Sign-In Screen
                  </button>
                </div>
              </div>
            </div>
            <button
              type="button"
              onclick={() => (authWarning = null)}
              class="shrink-0 rounded p-1 opacity-75 hover:opacity-100"
              aria-label="Dismiss session warning"
              title="Dismiss"
            >
              <X class="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      {:else if sessionRestoredMsg}
        <div
          role="status"
          class="mb-4 flex items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs font-medium"
          style="background: var(--status-ok-bg); color: var(--status-ok-fg); border-color: var(--status-ok-fg);"
        >
          <span class="inline-flex items-center gap-2">
            <CheckCircle2 class="h-3.5 w-3.5 shrink-0" />
            <span>{sessionRestoredMsg}</span>
          </span>
          <button
            type="button"
            onclick={() => (sessionRestoredMsg = '')}
            class="rounded p-0.5 opacity-75 hover:opacity-100"
            aria-label="Dismiss notice"
          >
            <X class="h-3.5 w-3.5" />
          </button>
        </div>
      {/if}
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
        <DashboardView onNavigate={navigate} />
      {:else if activeTab === 'consignments'}
        <ConsignmentsView
          isAdmin={identity.role === 'admin'}
          {readOnly}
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
        <CarrierBridgeView
          {readOnly}
          selectedId={routeObjectId}
          onSelectId={(id) => navigate('carrier', id)}
          onNavigate={navigate}
          onOpenHelp={() => (helpOpen = true)}
        />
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

  <HelpModal open={helpOpen} onClose={() => (helpOpen = false)} />
{/if}
