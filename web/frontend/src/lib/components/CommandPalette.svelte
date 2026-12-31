<script lang="ts">
  import { apiRequest } from '../api';
  import { t } from '../i18n.svelte';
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

  let { open, onClose, onSelect }: Props = $props();
  let query = $state('');
  let hits = $state<SearchHit[]>([]);
  let indexedDocs = $state(0);
  let searching = $state(false);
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
    { id: 'customers', title: 'Customers', subtitle: 'Browse customer companies, addresses, and their orders' },
    { id: 'packing', title: 'Packing & HU', subtitle: 'Handling unit trees, packages, and serial items' },
    { id: 'carrier', title: 'Carrier Bridge', subtitle: 'Dispatch DHL/FedEx/UPS labels, archive, and queue' },
    { id: 'masterdata', title: 'Master Data', subtitle: 'Database explorer, addresses, and commodity codes' },
    { id: 'routing', title: 'Forwarder Routing', subtitle: 'Country/ZIP routing matrix and zone costs' },
    { id: 'prefcalc', title: 'Preference Calculation', subtitle: 'BOM origin rollup and customs preference rules' },
    { id: 'migration', title: 'Database Migration', subtitle: 'MSSQL -> SQLite sync, SHA-256 verify, cutover, CSV archive' },
    { id: 'audit', title: 'Audit & Scheduler', subtitle: 'Background jobs and security audit status' },
    { id: 'settings', title: 'Settings', subtitle: 'Toggle read-only safety mode and display preferences' }
  ];

  const filtered = $derived(
    actions.filter((a) => {
      const q = query.trim().toLowerCase();
      if (!q) return true;
      return a.title.toLowerCase().includes(q) || a.subtitle.toLowerCase().includes(q);
    })
  );

  function triggerSearch(raw: string): void {
    if (debounceTimer) clearTimeout(debounceTimer);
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
      const resp = await apiRequest<SearchResponse>(
        `/api/search?q=${encodeURIComponent(q)}&limit=20`,
        { signal: activeAbort.signal }
      );
      hits = resp.hits ?? [];
      indexedDocs = resp.indexed_docs ?? 0;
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
    onClose();
  }

  function openHit(hit: SearchHit): void {
    if (hit.entity_type === 'consignment' || hit.entity_type === 'item') {
      choose('consignments', hit.entity_id);
      return;
    }
    if (hit.entity_type === 'customer') {
      choose('customers', hit.entity_id);
      return;
    }
    if (hit.entity_type === 'part') {
      choose('masterdata', 'bPart', hit.title);
      return;
    }
    if (hit.entity_type === 'tracking') {
      choose('masterdata', 'dPackingData', hit.entity_id);
      return;
    }
    if (hit.entity_type === 'serial') {
      choose('masterdata', 'dDocumentItemSerialNumber', hit.entity_id);
      return;
    }
    choose('masterdata');
  }
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 flex items-start justify-center bg-black/60 pt-20"
    role="dialog"
    aria-modal="true"
    aria-label="Global search and command palette"
  >
    <div
      class="w-full max-w-xl rounded-xl border p-3 shadow-2xl"
      style="background: var(--bg-main); border-color: var(--border-color);"
    >
      <input
        bind:this={inputEl}
        type="search"
        bind:value={query}
        oninput={() => triggerSearch(query)}
        placeholder={t('palette.placeholder')}
        class="mb-2 w-full"
        onkeydown={(e) => {
          if (e.key === 'Escape') onClose();
          if (e.key === 'Enter' && hits.length > 0) openHit(hits[0]);
          else if (e.key === 'Enter' && filtered.length > 0) choose(filtered[0].id);
        }}
      />

      <div class="max-h-96 space-y-2 overflow-y-auto">
        {#if query.trim().length >= 2}
          <div>
            <div class="mb-1 flex items-center justify-between px-1 text-[10px] font-bold uppercase tracking-wider" style="color: var(--text-muted);">
              <span>Full-Text Search Results ({searching ? '…' : hits.length})</span>
              {#if indexedDocs > 0}
                <span>{indexedDocs.toLocaleString()} indexed records (FTS5)</span>
              {/if}
            </div>
            {#if hits.length > 0}
              <div class="space-y-1">
                {#each hits as hit}
                  <button
                    type="button"
                    onclick={() => openHit(hit)}
                    class="flex w-full items-center justify-between gap-2 rounded-md px-3 py-2 text-left hover:opacity-90"
                    style="background: var(--bg-card);"
                  >
                    <div class="min-w-0">
                      <div class="truncate text-xs font-semibold">{hit.title}</div>
                      <div class="truncate text-[11px]" style="color: var(--text-muted);">{hit.subtitle}</div>
                    </div>
                    <span
                      class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-semibold uppercase"
                      style="background: var(--bg-hover); color: var(--accent);"
                    >
                      {hit.entity_type}
                    </span>
                  </button>
                {/each}
              </div>
            {:else if !searching}
              <div class="px-2 py-3 text-xs" style="color: var(--text-muted);">
                No full-text matches for "{query.trim()}".
              </div>
            {/if}
          </div>
        {/if}

        <div>
          <div class="mb-1 px-1 text-[10px] font-bold uppercase tracking-wider" style="color: var(--text-muted);">
            Views
          </div>
          <div class="space-y-1">
            {#each filtered as action}
              <button
                type="button"
                onclick={() => choose(action.id)}
                class="flex w-full flex-col rounded-md px-3 py-2 text-left hover:opacity-90"
                style="background: var(--bg-card);"
              >
                <span class="text-sm font-semibold">{action.title}</span>
                <span class="text-xs" style="color: var(--text-muted);">{action.subtitle}</span>
              </button>
            {/each}
          </div>
        </div>
      </div>

      <div class="mt-2 flex justify-end">
        <button
          type="button"
          onclick={onClose}
          class="rounded px-2.5 py-1 text-xs"
          style="background: var(--bg-hover);"
        >
          Close (Esc)
        </button>
      </div>
    </div>
  </div>
{/if}
