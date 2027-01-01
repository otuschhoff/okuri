<script lang="ts">
  import {
    Layers,
    Package,
    Building2,
    Cpu,
    ClipboardList,
    Send,
    ScanBarcode,
    List,
    Hash,
    Users,
    Compass
  } from '@lucide/svelte';
  import { apiRequest } from '../api';
  import { t } from '../i18n.svelte';
  import { withVisibilityQuery } from '../visibility.svelte';
  import type { NavTab } from './Sidebar.svelte';

  interface SearchHit {
    entity_type: string;
    entity_id: string;
    title: string;
    subtitle: string;
    snippet: string;
  }

  interface SearchResponse {
    query: string;
    hits: SearchHit[];
    indexed_docs: number;
    last_indexed_at?: string;
  }

  interface Props {
    open: boolean;
    onClose: () => void;
    onSelect: (tab: NavTab, objectId?: string, query?: string) => void;
  }

  interface TypeMeta {
    key: string;
    label: string;
    icon: typeof Layers;
  }

  const TYPE_ORDER: TypeMeta[] = [
    { key: 'all', label: 'All results', icon: Layers },
    { key: 'consignment', label: 'Consignments', icon: Package },
    { key: 'customer', label: 'Customers', icon: Building2 },
    { key: 'part', label: 'Products', icon: Cpu },
    { key: 'customer_order', label: 'Customer Orders', icon: ClipboardList },
    { key: 'carrier_order', label: 'Carrier Orders', icon: Send },
    { key: 'tracking', label: 'Tracking IDs', icon: ScanBarcode },
    { key: 'item', label: 'Line Items', icon: List },
    { key: 'serial', label: 'Serials', icon: Hash },
    { key: 'agent', label: 'Agents', icon: Users },
    { key: 'view', label: 'Views', icon: Compass }
  ];

  const TYPE_LABELS: Record<string, string> = Object.fromEntries(TYPE_ORDER.map((m) => [m.key, m.label]));

  let { open, onClose, onSelect }: Props = $props();
  let query = $state('');
  let hits = $state<SearchHit[]>([]);
  let indexedDocs = $state(0);
  let searching = $state(false);
  let activeType = $state<string>('all');
  let activeIndex = $state(0);
  let inputEl = $state<HTMLInputElement | null>(null);
  let debounceTimer: ReturnType<typeof setTimeout> | null = null;
  let activeAbort: AbortController | null = null;

  $effect(() => {
    if (open && inputEl) {
      queueMicrotask(() => {
        inputEl?.focus();
        inputEl?.select();
      });
    }
  });

  const actions: { id: NavTab; title: string; subtitle: string }[] = [
    { id: 'dashboard', title: 'Dashboard', subtitle: 'KPI overview, stacked timeline, and live SSE stream' },
    { id: 'consignments', title: 'Consignments', subtitle: 'Search, create, transition, and export shipping documents' },
    { id: 'customers', title: 'Customers', subtitle: 'Browse customer companies, addresses, variants, and orders' },
    { id: 'customer-orders', title: 'Customer Orders', subtitle: 'Purchase order references linked across consignments' },
    { id: 'products', title: 'Products', subtitle: 'Part catalog, commodity codes, and shipment references' },
    { id: 'carrier-orders', title: 'Carrier Orders', subtitle: 'Carrier booking orders and linked dispatches' },
    { id: 'tracking-ids', title: 'Tracking IDs', subtitle: 'Waybills, live carrier milestones, and archived labels' },
    { id: 'agents', title: 'Agents', subtitle: 'Operators matched with AD / Entra directory identities' },
    { id: 'packing', title: 'Packing & HU', subtitle: 'Handling unit trees, packages, and serial items' },
    { id: 'carrier', title: 'Carrier Bridge', subtitle: 'Dispatch DHL/FedEx/UPS labels, archive, and queue' },
    { id: 'masterdata', title: 'Master Data', subtitle: 'Database explorer, addresses, and commodity codes' },
    { id: 'routing', title: 'Forwarder Routing', subtitle: 'Country/ZIP routing matrix and zone costs' },
    { id: 'prefcalc', title: 'Preference Calculation', subtitle: 'BOM origin rollup and customs preference rules' },
    { id: 'migration', title: 'Database Migration', subtitle: 'MSSQL -> SQLite sync, SHA-256 verify, cutover, CSV archive' },
    { id: 'audit', title: 'Audit & Compliance', subtitle: 'GoBD hash chain, WORM archive, GDPR retention, jobs' },
    { id: 'settings', title: 'Settings', subtitle: 'Read-only safety mode, language, demo data, security posture' }
  ];

  const filteredViews = $derived(
    actions.filter((a) => {
      const q = query.trim().toLowerCase();
      if (!q) return true;
      return a.title.toLowerCase().includes(q) || a.subtitle.toLowerCase().includes(q);
    })
  );

  const hasSearchQuery = $derived(query.trim().length >= 2);

  // Unified result entries (search hits + matching navigation views) for left-rail counts & keyboard nav.
  const combinedItems = $derived.by(() => {
    const list: (SearchHit & { viewTab?: NavTab })[] = hasSearchQuery ? [...hits] : [];
    for (const v of filteredViews) {
      list.push({
        entity_type: 'view',
        entity_id: v.id,
        title: v.title,
        subtitle: v.subtitle,
        snippet: '',
        viewTab: v.id
      });
    }
    return list;
  });

  const typeCounts = $derived.by(() => {
    const counts: Record<string, number> = { all: combinedItems.length };
    for (const item of combinedItems) {
      counts[item.entity_type] = (counts[item.entity_type] ?? 0) + 1;
    }
    return counts;
  });

  const navCategories = $derived(
    TYPE_ORDER.filter((meta) => meta.key === 'all' || (typeCounts[meta.key] ?? 0) > 0).map((meta) => ({
      ...meta,
      count: typeCounts[meta.key] ?? 0,
      isSelected: activeType === meta.key
    }))
  );

  // If the active category disappears on a new query, snap back to "all".
  $effect(() => {
    if (activeType !== 'all' && !(typeCounts[activeType] > 0)) {
      activeType = 'all';
    }
  });

  const visibleItems = $derived(
    activeType === 'all'
      ? combinedItems
      : combinedItems.filter((item) => item.entity_type === activeType)
  );

  $effect(() => {
    if (activeIndex >= visibleItems.length) {
      activeIndex = Math.max(0, visibleItems.length - 1);
    }
  });

  function triggerSearch(raw: string): void {
    if (debounceTimer) clearTimeout(debounceTimer);
    activeIndex = 0;
    const trimmed = raw.trim();
    if (trimmed.length < 2) {
      activeAbort?.abort();
      hits = [];
      searching = false;
      return;
    }
    debounceTimer = setTimeout(() => {
      void runSearch(trimmed);
    }, 150);
  }

  async function runSearch(q: string): Promise<void> {
    activeAbort?.abort();
    activeAbort = new AbortController();
    searching = true;
    try {
      const url = withVisibilityQuery(`/api/search?q=${encodeURIComponent(q)}&limit=100`);
      const resp = await apiRequest<SearchResponse>(url, { signal: activeAbort.signal });
      hits = resp.hits ?? [];
      indexedDocs = resp.indexed_docs ?? 0;
      activeIndex = 0;
    } catch (e) {
      if (e instanceof Error && e.name === 'AbortError') return;
      hits = [];
    } finally {
      searching = false;
    }
  }

  function choose(tab: NavTab, objectId?: string, q?: string): void {
    onSelect(tab, objectId, q);
    query = '';
    hits = [];
    activeType = 'all';
    activeIndex = 0;
    onClose();
  }

  function openHit(hit: SearchHit & { viewTab?: NavTab }): void {
    if (hit.viewTab) {
      choose(hit.viewTab);
      return;
    }
    if (hit.entity_type === 'consignment' || hit.entity_type === 'item') {
      choose('consignments', hit.entity_id);
      return;
    }
    if (hit.entity_type === 'customer') {
      choose('customers', hit.entity_id);
      return;
    }
    if (hit.entity_type === 'part') {
      choose('products', hit.title);
      return;
    }
    if (hit.entity_type === 'customer_order') {
      choose('customer-orders', hit.entity_id);
      return;
    }
    if (hit.entity_type === 'carrier_order') {
      choose('carrier-orders', hit.entity_id);
      return;
    }
    if (hit.entity_type === 'tracking') {
      choose('tracking-ids', hit.entity_id);
      return;
    }
    if (hit.entity_type === 'agent') {
      choose('agents', hit.entity_id);
      return;
    }
    if (hit.entity_type === 'serial') {
      choose('masterdata', 'dDocumentItemSerialNumber', hit.entity_id);
      return;
    }
    choose('masterdata');
  }

  function handleKeydown(e: KeyboardEvent): void {
    if (e.key === 'Escape') {
      onClose();
      return;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (visibleItems.length > 0) activeIndex = (activeIndex + 1) % visibleItems.length;
      return;
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (visibleItems.length > 0) activeIndex = (activeIndex - 1 + visibleItems.length) % visibleItems.length;
      return;
    }
    if (e.key === 'Tab' && navCategories.length > 1) {
      e.preventDefault();
      const idx = navCategories.findIndex((c) => c.key === activeType);
      const nextIdx = e.shiftKey
        ? (idx - 1 + navCategories.length) % navCategories.length
        : (idx + 1) % navCategories.length;
      activeType = navCategories[nextIdx].key;
      activeIndex = 0;
      return;
    }
    if (e.key === 'Enter' && visibleItems.length > 0) {
      e.preventDefault();
      openHit(visibleItems[activeIndex] ?? visibleItems[0]);
    }
  }
</script>

{#if open}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
  <div
    class="fixed inset-0 z-50 flex items-start justify-center bg-black/60 p-4 pt-16"
    role="dialog"
    aria-modal="true"
    aria-label="Global search and command palette"
    tabindex="-1"
    onclick={(e) => {
      if (e.target === e.currentTarget) onClose();
    }}
  >
    <div
      class="flex w-full max-w-3xl flex-col overflow-hidden rounded-xl border shadow-2xl"
      style="background: var(--bg-main); border-color: var(--border-color);"
    >
      <div class="border-b p-3" style="border-color: var(--border-color);">
        <input
          bind:this={inputEl}
          type="search"
          bind:value={query}
          oninput={() => triggerSearch(query)}
          placeholder={t('palette.placeholder')}
          class="w-full"
          onkeydown={handleKeydown}
        />
      </div>

      <div class="flex max-h-[28rem] min-h-[18rem] overflow-hidden">
        <!-- Left object-type filter nav bar (opsctl style) -->
        <nav
          aria-label="Filter search results by object type"
          class="w-48 shrink-0 overflow-y-auto border-r p-2"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          <div class="mb-1.5 px-2 text-[10px] font-bold uppercase tracking-wider" style="color: var(--text-muted);">
            Object Types
          </div>
          <ul class="space-y-0.5">
            {#each navCategories as cat}
              <li>
                <button
                  type="button"
                  onclick={() => {
                    activeType = cat.key;
                    activeIndex = 0;
                  }}
                  class="flex w-full items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-xs font-medium transition-colors"
                  style={cat.isSelected
                    ? 'background: var(--accent-strong); color: #ffffff;'
                    : 'color: var(--text-main);'}
                >
                  <span class="flex min-w-0 items-center gap-2">
                    <cat.icon class="h-3.5 w-3.5 shrink-0 opacity-85" />
                    <span class="truncate">{cat.label}</span>
                  </span>
                  <span
                    class="shrink-0 rounded-full px-1.5 py-0.5 font-mono text-[10px] font-semibold"
                    style={cat.isSelected
                      ? 'background: rgba(255,255,255,0.22); color: #ffffff;'
                      : 'background: var(--bg-hover); color: var(--text-muted);'}
                  >
                    {cat.count}
                  </span>
                </button>
              </li>
            {/each}
          </ul>
        </nav>

        <!-- Right search results pane -->
        <div class="flex min-w-0 flex-1 flex-col overflow-y-auto p-2.5">
          <div class="mb-1.5 flex items-center justify-between px-1 text-[10px] font-bold uppercase tracking-wider" style="color: var(--text-muted);">
            <span>
              {TYPE_LABELS[activeType] ?? activeType} ({searching ? '…' : visibleItems.length})
            </span>
            {#if hasSearchQuery && indexedDocs > 0}
              <span>{indexedDocs.toLocaleString()} indexed records (FTS5)</span>
            {/if}
          </div>

          {#if visibleItems.length > 0}
            <ul class="divide-y overflow-hidden rounded-lg border" style="border-color: var(--border-color); background: var(--bg-card);">
              {#each visibleItems as item, idx}
                <li style="border-color: var(--border-color);">
                  <button
                    type="button"
                    onmouseenter={() => (activeIndex = idx)}
                    onclick={() => openHit(item)}
                    class="flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left transition-colors"
                    style={activeIndex === idx ? 'background: var(--bg-hover);' : ''}
                  >
                    <div class="min-w-0">
                      <div class="truncate text-xs font-semibold">{item.title}</div>
                      {#if item.subtitle}
                        <div class="truncate text-[11px]" style="color: var(--text-muted);">{item.subtitle}</div>
                      {/if}
                    </div>
                    <span
                      class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-semibold uppercase"
                      style="background: var(--bg-main); color: var(--accent);"
                    >
                      {TYPE_LABELS[item.entity_type] ?? item.entity_type}
                    </span>
                  </button>
                </li>
              {/each}
            </ul>
          {:else if !searching}
            <div class="px-2 py-6 text-center text-xs" style="color: var(--text-muted);">
              No matches for "{query.trim()}".
            </div>
          {/if}
        </div>
      </div>

      <div
        class="flex items-center justify-between border-t px-3 py-2 text-[11px]"
        style="border-color: var(--border-color); color: var(--text-muted);"
      >
        <span>↑↓ navigate · Tab switch type · Enter open · Esc close</span>
        <button
          type="button"
          onclick={onClose}
          class="rounded px-2.5 py-1 text-xs font-medium"
          style="background: var(--bg-hover); color: var(--text-main);"
        >
          Close (Esc)
        </button>
      </div>
    </div>
  </div>
{/if}
