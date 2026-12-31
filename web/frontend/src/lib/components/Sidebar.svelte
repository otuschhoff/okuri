<script lang="ts">
  import OkuriLogo from './OkuriLogo.svelte';
  import type { Identity } from '../api';
  import type { ThemePreference } from '../theme.svelte';
  import { getLocale, setLocale, t, type Locale, type MessageKey } from '../i18n.svelte';
  import {
    getHiddenCompanies,
    getIncludeHidden,
    hasHiddenCompanies,
    toggleIncludeHidden
  } from '../visibility.svelte';
  import {
    LayoutDashboard,
    Package,
    Building2,
    Cpu,
    Users,
    Boxes,
    Truck,
    Database,
    Route,
    Calculator,
    ArrowLeftRight,
    FileClock,
    Sun,
    Moon,
    Monitor,
    LogOut,
    Search,
    Settings
  } from '@lucide/svelte';

  export type NavTab =
    | 'dashboard'
    | 'consignments'
    | 'customers'
    | 'products'
    | 'agents'
    | 'packing'
    | 'carrier'
    | 'masterdata'
    | 'routing'
    | 'prefcalc'
    | 'migration'
    | 'audit'
    | 'settings';

  interface Props {
    activeTab: NavTab;
    identity: Identity;
    themePref: ThemePreference;
    onSelect: (tab: NavTab) => void;
    onToggleTheme: () => void;
    onOpenPalette: () => void;
    onLogout: () => void;
  }

  let {
    activeTab,
    identity,
    themePref,
    onSelect,
    onToggleTheme,
    onOpenPalette,
    onLogout
  }: Props = $props();

  const items: { id: NavTab; labelKey: MessageKey; icon: typeof LayoutDashboard }[] = [
    { id: 'dashboard', labelKey: 'nav.dashboard', icon: LayoutDashboard },
    { id: 'consignments', labelKey: 'nav.consignments', icon: Package },
    { id: 'customers', labelKey: 'nav.customers', icon: Building2 },
    { id: 'products', labelKey: 'nav.products', icon: Cpu },
    { id: 'agents', labelKey: 'nav.agents', icon: Users },
    { id: 'packing', labelKey: 'nav.packing', icon: Boxes },
    { id: 'carrier', labelKey: 'nav.carrier', icon: Truck },
    { id: 'masterdata', labelKey: 'nav.masterdata', icon: Database },
    { id: 'routing', labelKey: 'nav.routing', icon: Route },
    { id: 'prefcalc', labelKey: 'nav.prefcalc', icon: Calculator },
    { id: 'migration', labelKey: 'nav.migration', icon: ArrowLeftRight },
    { id: 'audit', labelKey: 'nav.audit', icon: FileClock }
  ];

  const locales: { code: Locale; label: string }[] = [
    { code: 'en', label: 'EN' },
    { code: 'de', label: 'DE' },
    { code: 'jp', label: 'JP' }
  ];

  const SIDEBAR_WIDTH_KEY = 'okuri_sidebar_width_v1';
  const DEFAULT_SIDEBAR_W = 240;
  const MIN_SIDEBAR_W = 190;
  const MAX_SIDEBAR_W = 360;

  function loadSidebarWidth(): number {
    if (typeof window === 'undefined') return DEFAULT_SIDEBAR_W;
    try {
      const raw = Number.parseInt(window.localStorage.getItem(SIDEBAR_WIDTH_KEY) ?? '', 10);
      if (Number.isFinite(raw) && raw >= MIN_SIDEBAR_W && raw <= MAX_SIDEBAR_W) return raw;
    } catch {
      // Ignore storage errors.
    }
    return DEFAULT_SIDEBAR_W;
  }

  let sidebarWidth = $state<number>(loadSidebarWidth());
  let resizing = $state(false);

  function saveSidebarWidth(w: number): void {
    try {
      window.localStorage.setItem(SIDEBAR_WIDTH_KEY, String(Math.round(w)));
    } catch {
      // Ignore storage errors.
    }
  }

  function startSidebarResize(e: PointerEvent): void {
    e.preventDefault();
    resizing = true;
    const target = e.currentTarget as HTMLElement;
    target.setPointerCapture(e.pointerId);
    const onMove = (ev: PointerEvent) => {
      sidebarWidth = Math.min(MAX_SIDEBAR_W, Math.max(MIN_SIDEBAR_W, ev.clientX));
    };
    const onUp = (ev: PointerEvent) => {
      resizing = false;
      target.releasePointerCapture(ev.pointerId);
      target.removeEventListener('pointermove', onMove);
      target.removeEventListener('pointerup', onUp);
      target.removeEventListener('pointercancel', onUp);
      saveSidebarWidth(sidebarWidth);
    };
    target.addEventListener('pointermove', onMove);
    target.addEventListener('pointerup', onUp);
    target.addEventListener('pointercancel', onUp);
  }
</script>

<aside
  class="relative flex h-screen shrink-0 flex-col border-r"
  style="width: {sidebarWidth}px; background: var(--bg-main); border-color: var(--border-color);"
>
  <div
    role="separator"
    aria-orientation="vertical"
    aria-label="Resize sidebar"
    title="Drag to resize · Double-click to reset"
    onpointerdown={startSidebarResize}
    ondblclick={() => {
      sidebarWidth = DEFAULT_SIDEBAR_W;
      saveSidebarWidth(DEFAULT_SIDEBAR_W);
    }}
    class="absolute inset-y-0 -right-1 z-30 w-2 cursor-col-resize transition-colors"
    style={resizing ? 'background: var(--accent); opacity: 0.5;' : ''}
  ></div>
  <div
    class="flex items-center justify-between border-b px-4 py-3.5"
    style="border-color: var(--border-color);"
  >
    <div class="flex items-center gap-3">
      <OkuriLogo size={44} />
      <div>
        <div class="text-base font-bold tracking-tight">okuri</div>
        <div class="text-[11px]" style="color: var(--text-muted);">{t('app.tagline')}</div>
      </div>
    </div>
  </div>

  <div class="px-3 pt-3">
    <button
      type="button"
      onclick={onOpenPalette}
      class="flex w-full items-center justify-between rounded-md border px-2.5 py-1.5 text-xs"
      style="border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);"
    >
      <span class="flex items-center gap-1.5"><Search size={14} /> {t('nav.quickJump')}</span>
      <kbd class="rounded px-1 py-0.5 text-[10px]" style="background: var(--bg-hover);">⌘K</kbd>
    </button>
  </div>

  <nav class="mt-3 flex-1 space-y-0.5 overflow-y-auto px-2" aria-label="Primary Navigation">
    {#each items as item}
      <button
        type="button"
        onclick={() => onSelect(item.id)}
        class="flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-left text-sm font-medium transition-colors"
        style={activeTab === item.id
          ? 'background: var(--accent-strong); color: #ffffff;'
          : 'color: var(--text-main);'}
      >
        <item.icon size={16} />
        <span>{t(item.labelKey)}</span>
      </button>
    {/each}
  </nav>

  <div class="border-t p-3 text-xs" style="border-color: var(--border-color);">
    {#if hasHiddenCompanies()}
      <label
        class="mb-2.5 flex cursor-pointer items-center justify-between gap-2 rounded-md border px-2 py-1.5 text-[11px]"
        style={getIncludeHidden()
          ? 'border-color: var(--status-warn-fg); background: var(--status-warn-bg); color: var(--status-warn-fg);'
          : 'border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);'}
        title={`Hidden template/demo companies: ${getHiddenCompanies().join(', ')}`}
      >
        <span class="truncate font-medium">Show demo data ({getHiddenCompanies().join(', ')})</span>
        <input
          type="checkbox"
          checked={getIncludeHidden()}
          onchange={toggleIncludeHidden}
        />
      </label>
    {/if}
    <div class="mb-2 flex items-center justify-between gap-2">
      <div class="truncate">
        <div class="truncate font-semibold">{identity.display_name || identity.username}</div>
        <div class="uppercase tracking-wider" style="color: var(--text-muted);">
          {identity.role} · {identity.provider}
        </div>
      </div>
      <div
        class="inline-flex shrink-0 rounded border p-0.5 text-[10px] font-bold"
        style="border-color: var(--border-color); background: var(--bg-card);"
        role="group"
        aria-label="Language"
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
    </div>
    <div class="flex items-center gap-2">
      <button
        type="button"
        onclick={onToggleTheme}
        class="flex flex-1 items-center justify-center gap-1.5 rounded-md border px-2 py-1.5 text-xs font-medium"
        style="border-color: var(--border-color); background: var(--bg-card);"
        title="Switch theme (Dark / Light / System)"
      >
        {#if themePref === 'dark'}
          <Moon size={13} /> {t('theme.dark')}
        {:else if themePref === 'light'}
          <Sun size={13} /> {t('theme.light')}
        {:else}
          <Monitor size={13} /> {t('theme.system')}
        {/if}
      </button>
      <button
        type="button"
        onclick={() => onSelect('settings')}
        class="flex items-center justify-center rounded-md border px-2.5 py-1.5 text-xs"
        style={activeTab === 'settings'
          ? 'border-color: var(--accent-strong); background: var(--accent-strong); color: #ffffff;'
          : 'border-color: var(--border-color); background: var(--bg-card);'}
        title={t('nav.settings')}
        aria-label={t('nav.settings')}
      >
        <Settings size={13} />
      </button>
      <button
        type="button"
        onclick={onLogout}
        class="flex items-center justify-center rounded-md border px-2.5 py-1.5 text-xs"
        style="border-color: var(--border-color); background: var(--bg-card);"
        title={t('nav.signOut')}
        aria-label={t('nav.signOut')}
      >
        <LogOut size={13} />
      </button>
    </div>
  </div>
</aside>
