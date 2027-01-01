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
    { key: 'agent', label: 'Agents', icon: Users },
    { key: 'carrier_order', label: 'Carrier Orders', icon: Send },
    { key: 'consignment', label: 'Consignments', icon: Package },
    { key: 'customer_order', label: 'Customer Orders', icon: ClipboardList },
    { key: 'customer', label: 'Customers', icon: Building2 },
    { key: 'item', label: 'Line Items', icon: List },
    { key: 'part', label: 'Products', icon: Cpu },
    { key: 'serial', label: 'Serials', icon: Hash },
    { key: 'tracking', label: 'Tracking IDs', icon: ScanBarcode },
    { key: 'view', label: 'Views', icon: Compass }
  ];

  const TYPE_LABELS: Record<string, string> = Object.fromEntries(TYPE_ORDER.map((m) => [m.key, m.label]));

  interface TextSegment {
    text: string;
    hit: boolean;
  }

  function highlightSegments(text: string, rawQuery: string): TextSegment[] {
    if (!text) return [];
    const tokens = Array.from(
      new Set(
        rawQuery
          .trim()
          .replace(/["'*():]/g, ' ')
          .split(/\s+/)
          .filter((tok) => tok.length >= 2)
      )
    ).sort((a, b) => b.length - a.length);
    if (tokens.length === 0) return [{ text, hit: false }];

    const escaped = tokens.map((tok) => tok.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
    const re = new RegExp(`(${escaped.join('|')})`, 'gi');
    const out: TextSegment[] = [];
    let lastIndex = 0;
    for (const m of text.matchAll(re)) {
      const idx = m.index ?? 0;
      if (idx > lastIndex) {
        out.push({ text: text.slice(lastIndex, idx), hit: false });
      }
      out.push({ text: m[0], hit: true });
      lastIndex = idx + m[0].length;
    }
    if (lastIndex < text.length) {
      out.push({ text: text.slice(lastIndex), hit: false });
    }
    return out.length > 0 ? out : [{ text, hit: false }];
  }

  let { open, onClose, onSelect }: Props = $props();
  let query = $state('');
  let hits = $state<SearchHit[]>([]);
  let indexedDocs = $state(0);
  let searching = $state(false);
  // Empty array = All results; non-empty = multi-select filter of entity_type keys.
  let selectedTypes = $state<string[]>([]);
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

  const maxSpecificTypeCount = $derived.by(() => {
    let m = 1;
    for (const [k, v] of Object.entries(typeCounts)) {
      if (k !== 'all' && v > m) m = v;
    }
    return m;
  });

  const navCategories = $derived(
    TYPE_ORDER.filter((meta) => meta.key === 'all' || (typeCounts[meta.key] ?? 0) > 0)
      .sort((a, b) => {
        if (a.key === 'all') return -1;
        if (b.key === 'all') return 1;
        return a.label.localeCompare(b.label, undefined, { numeric: true, sensitivity: 'base' });
      })
      .map((meta) => {
        const count = typeCounts[meta.key] ?? 0;
        const isSelected =
          meta.key === 'all' ? selectedTypes.length === 0 : selectedTypes.includes(meta.key);
        const barPct =
          meta.key === 'all'
            ? count > 0
              ? 100
              : 0
            : Math.max(4, Math.round((count / maxSpecificTypeCount) * 100));
        return { ...meta, count, isSelected, barPct };
      })
  );

  // Prune any selected types that no longer have hits after the query changes.
  $effect(() => {
    if (selectedTypes.length === 0) return;
    const valid = selectedTypes.filter((k) => (typeCounts[k] ?? 0) > 0);
    if (valid.length !== selectedTypes.length) {
      selectedTypes = valid;
    }
  });

  const visibleItems = $derived(
    selectedTypes.length === 0
      ? combinedItems
      : combinedItems.filter((item) => selectedTypes.includes(item.entity_type))
  );

  const activeFilterHeading = $derived(
    selectedTypes.length === 0
      ? 'All results'
      : selectedTypes.map((k) => TYPE_LABELS[k] ?? k).join(' + ')
  );

  function toggleType(key: string): void {
    activeIndex = 0;
    if (key === 'all') {
      selectedTypes = [];
      return;
    }
    if (selectedTypes.includes(key)) {
      selectedTypes = selectedTypes.filter((k) => k !== key);
    } else {
      selectedTypes = [...selectedTypes, key];
    }
  }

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
    selectedTypes = [];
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
      const curKey = selectedTypes.length === 1 ? selectedTypes[0] : 'all';
      const idx = navCategories.findIndex((c) => c.key === curKey);
      const nextIdx = e.shiftKey
        ? (idx - 1 + navCategories.length) % navCategories.length
        : (idx + 1) % navCategories.length;
      const nextKey = navCategories[nextIdx].key;
      selectedTypes = nextKey === 'all' ? [] : [nextKey];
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
          class="w-52 shrink-0 overflow-y-auto border-r p-2"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          <div class="mb-1.5 flex items-center justify-between px-2 text-[10px] font-bold uppercase tracking-wider" style="color: var(--text-muted);">
            <span>Object Types</span>
            {#if selectedTypes.length > 0}
              <button
                type="button"
                onclick={() => toggleType('all')}
                class="text-[10px] font-semibold normal-case underline"
                style="color: var(--accent);"
              >
                Clear
              </button>
            {/if}
          </div>
          <ul class="space-y-1">
            {#each navCategories as cat}
              <li>
                <button
                  type="button"
                  aria-pressed={cat.isSelected}
                  onclick={() => toggleType(cat.key)}
                  class="flex w-full flex-col gap-1 rounded-md px-2 py-1.5 text-left text-xs font-medium transition-colors"
                  style={cat.isSelected
                    ? 'background: var(--accent-strong); color: #ffffff;'
                    : 'color: var(--text-main);'}
                  title={cat.key === 'all' ? 'Show all object types' : `Toggle ${cat.label} (${cat.count}) — click multiple to combine`}
                >
                  <span class="flex w-full items-center justify-between gap-2">
                    <span class="flex min-w-0 items-center gap-1.5">
                      <cat.icon class="h-3.5 w-3.5 shrink-0 opacity-85" />
                      <span class="truncate">{cat.label}</span>
                    </span>
                    <span
                      class="shrink-0 font-mono text-[10px] font-semibold tabular-nums"
                      style={cat.isSelected ? 'color: rgba(255,255,255,0.92);' : 'color: var(--text-muted);'}
                    >
                      {cat.count}
                    </span>
                  </span>
                  <span
                    class="block h-1 w-full overflow-hidden rounded-full"
                    style={cat.isSelected ? 'background: rgba(255,255,255,0.22);' : 'background: var(--bg-hover);'}
                  >
                    <span
                      class="block h-full rounded-full transition-all"
                      style={`width: ${cat.barPct}%; background: ${cat.isSelected ? '#ffffff' : 'var(--accent)'};`}
                    ></span>
                  </span>
                </button>
              </li>
            {/each}
          </ul>
        </nav>

        <!-- Right search results pane -->
        <div class="flex min-w-0 flex-1 flex-col overflow-y-auto p-2.5">
          <div class="mb-1.5 flex items-center justify-between px-1 text-[10px] font-bold uppercase tracking-wider" style="color: var(--text-muted);">
            <span class="truncate">
              {activeFilterHeading} ({searching ? '…' : visibleItems.length})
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
                      <div class="truncate text-xs font-semibold">
                        {#each highlightSegments(item.title, query) as seg}
                          {#if seg.hit}
                            <mark
                              class="rounded-sm px-0.5"
                              style="background: rgba(56, 189, 248, 0.22); color: inherit;"
                            >{seg.text}</mark>
                          {:else}
                            {seg.text}
                          {/if}
                        {/each}
                      </div>
                      {#if item.subtitle}
                        <div class="truncate text-[11px]" style="color: var(--text-muted);">
                          {#each highlightSegments(item.subtitle, query) as seg}
                            {#if seg.hit}
                              <mark
                                class="rounded-sm px-0.5 font-medium"
                                style="background: rgba(56, 189, 248, 0.18); color: var(--text-main);"
                              >{seg.text}</mark>
                            {:else}
                              {seg.text}
                            {/if}
                          {/each}
                        </div>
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
