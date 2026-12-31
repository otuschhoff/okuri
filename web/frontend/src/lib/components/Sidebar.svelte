<script lang="ts">
  import OkuriLogo from './OkuriLogo.svelte';
  import type { Identity } from '../api';
  import type { ThemePreference } from '../theme.svelte';
  import {
    LayoutDashboard,
    Package,
    Building2,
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

  const items: { id: NavTab; label: string; icon: typeof LayoutDashboard }[] = [
    { id: 'dashboard', label: 'Dashboard', icon: LayoutDashboard },
    { id: 'consignments', label: 'Consignments', icon: Package },
    { id: 'customers', label: 'Customers', icon: Building2 },
    { id: 'packing', label: 'Packing & HU', icon: Boxes },
    { id: 'carrier', label: 'Carrier Bridge', icon: Truck },
    { id: 'masterdata', label: 'Master Data', icon: Database },
    { id: 'routing', label: 'Routing & Costs', icon: Route },
    { id: 'prefcalc', label: 'Preference Calc', icon: Calculator },
    { id: 'migration', label: 'DB Migration', icon: ArrowLeftRight },
    { id: 'audit', label: 'Audit & Logs', icon: FileClock }
  ];
</script>

<aside
  class="flex h-screen w-60 shrink-0 flex-col border-r"
  style="background: var(--bg-main); border-color: var(--border-color);"
>
  <div
    class="flex items-center justify-between border-b px-4 py-3.5"
    style="border-color: var(--border-color);"
  >
    <div class="flex items-center gap-3">
      <OkuriLogo size={44} />
      <div>
        <div class="text-base font-bold tracking-tight">okuri</div>
        <div class="text-[11px]" style="color: var(--text-muted);">送り · Dispatch &amp; Shipping</div>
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
      <span class="flex items-center gap-1.5"><Search size={14} /> Quick jump…</span>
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
        <span>{item.label}</span>
      </button>
    {/each}
  </nav>

  <div class="border-t p-3 text-xs" style="border-color: var(--border-color);">
    <div class="mb-2 flex items-center justify-between">
      <div class="truncate">
        <div class="truncate font-semibold">{identity.display_name || identity.username}</div>
        <div class="uppercase tracking-wider" style="color: var(--text-muted);">
          {identity.role} · {identity.provider}
        </div>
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
          <Moon size={13} /> Dark
        {:else if themePref === 'light'}
          <Sun size={13} /> Light
        {:else}
          <Monitor size={13} /> System
        {/if}
      </button>
      <button
        type="button"
        onclick={() => onSelect('settings')}
        class="flex items-center justify-center rounded-md border px-2.5 py-1.5 text-xs"
        style={activeTab === 'settings'
          ? 'border-color: var(--accent-strong); background: var(--accent-strong); color: #ffffff;'
          : 'border-color: var(--border-color); background: var(--bg-card);'}
        title="Settings"
        aria-label="Settings"
      >
        <Settings size={13} />
      </button>
      <button
        type="button"
        onclick={onLogout}
        class="flex items-center justify-center rounded-md border px-2.5 py-1.5 text-xs"
        style="border-color: var(--border-color); background: var(--bg-card);"
        title="Sign out"
        aria-label="Sign out"
      >
        <LogOut size={13} />
      </button>
    </div>
  </div>
</aside>
