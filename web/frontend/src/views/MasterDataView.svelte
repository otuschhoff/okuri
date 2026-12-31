<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest } from '../lib/api';
  import type { GUITablePayload } from '../lib/tblx';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    selectedId?: string;
    initialQuery?: string;
    onSelectId?: (id?: string, q?: string) => void;
  }

  let { selectedId, initialQuery, onSelectId }: Props = $props();

  interface BrowseResponse {
    table: GUITablePayload;
    total_rows: number;
    offset: number;
    next_offset: number;
    has_more: boolean;
  }

  type MasterTab = 'overview' | 'browser' | 'addresses' | 'commodities';
  let tab = $state<MasterTab>('overview');
  let query = $state('');
  let table = $state<GUITablePayload | null>(null);
  let error = $state('');

  // Dynamic infinite-scroll state for the live Table Browser.
  let activeTableName = $state('');
  let totalRows = $state<number | undefined>(undefined);
  let nextOffset = $state(0);
  let hasMore = $state(false);
  let loadingMore = $state(false);
  let debounceTimer: ReturnType<typeof setTimeout> | null = null;
  let activeAbort: AbortController | null = null;

  async function load(): Promise<void> {
    error = '';
    totalRows = undefined;
    hasMore = false;
    nextOffset = 0;

    if (tab === 'browser') {
      if (activeTableName) {
        await browseTable(activeTableName, true);
      }
      return;
    }

    const endpoint =
      tab === 'overview'
        ? '/api/tables/overview?format=tblx&limit=200'
        : tab === 'addresses'
          ? `/api/addresses?format=tblx&limit=200&search=${encodeURIComponent(query)}`
          : `/api/commodity-codes/${encodeURIComponent(query.trim() || '8542')}?format=tblx`;
    try {
      table = await apiRequest<GUITablePayload>(endpoint);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load master data';
      table = null;
    }
  }

  async function browseTable(name: string, reset: boolean): Promise<void> {
    if (!name.trim()) return;
    if (reset) {
      activeAbort?.abort();
      activeAbort = new AbortController();
      nextOffset = 0;
      hasMore = false;
      table = null;
    }
    loadingMore = true;
    error = '';
    const offset = reset ? 0 : nextOffset;
    const qs = new URLSearchParams({
      format: 'tblx',
      limit: '100',
      offset: String(offset)
    });
    if (query.trim()) {
      qs.set('q', query.trim());
    }
    try {
      const resp = await apiRequest<BrowseResponse>(
        `/api/tables/${encodeURIComponent(name)}/rows?${qs.toString()}`,
        { signal: activeAbort?.signal }
      );
      totalRows = resp.total_rows;
      nextOffset = resp.next_offset;
      hasMore = resp.has_more;
      if (reset || !table) {
        table = resp.table;
      } else {
        const merged = [...(table.rows ?? []), ...(resp.table.rows ?? [])];
        table = {
          ...table,
          rows: merged,
          stats: { totalRows: merged.length }
        };
      }
    } catch (e) {
      if (e instanceof Error && e.name === 'AbortError') return;
      error = e instanceof Error ? e.message : `Failed to browse table ${name}`;
    } finally {
      loadingMore = false;
    }
  }

  function openTableFromOverview(_rowIdx: number, row: string[]): void {
    const name = row[0]?.trim();
    if (!name) return;
    activeTableName = name;
    query = '';
    tab = 'browser';
    onSelectId?.(name);
    void browseTable(name, true);
  }

  function onSearchInput(): void {
    if (tab !== 'browser' || !activeTableName) return;
    if (debounceTimer) clearTimeout(debounceTimer);
    debounceTimer = setTimeout(() => {
      void browseTable(activeTableName, true);
    }, 250);
  }

  function applyRouteSelection(id: string | undefined, q?: string): void {
    const trimmed = id?.trim();
    if (q !== undefined) query = q;
    if (!trimmed || trimmed === 'overview') {
      tab = 'overview';
      void load();
      return;
    }
    if (trimmed === 'addresses' || trimmed === 'commodities') {
      tab = trimmed;
      void load();
      return;
    }
    activeTableName = trimmed;
    tab = 'browser';
    void browseTable(trimmed, true);
  }

  onMount(() => {
    applyRouteSelection(selectedId, initialQuery);
    return () => {
      if (debounceTimer) clearTimeout(debounceTimer);
      activeAbort?.abort();
    };
  });

  $effect(() => {
    const target = selectedId?.trim();
    const targetQ = initialQuery?.trim() ?? '';
    if (target === 'addresses' && (tab !== 'addresses' || (targetQ && query !== targetQ))) {
      applyRouteSelection(target, targetQ);
    } else if (target === 'commodities' && (tab !== 'commodities' || (targetQ && query !== targetQ))) {
      applyRouteSelection(target, targetQ);
    } else if (
      target &&
      target !== 'overview' &&
      target !== 'addresses' &&
      target !== 'commodities' &&
      (tab !== 'browser' || activeTableName !== target || (targetQ && query !== targetQ))
    ) {
      applyRouteSelection(target, targetQ);
    } else if (!target && tab !== 'overview') {
      applyRouteSelection(undefined, '');
    }
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="shrink-0">
    <h1 class="text-xl font-bold">Master Data &amp; Database Explorer</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Click any table in DB Content Overview to browse it live with virtual scrolling &amp; dynamic scroll hydration.
    </p>
  </div>

  <div class="flex flex-wrap items-center gap-2">
    {#each (['overview', 'addresses', 'commodities'] as MasterTab[]) as t}
      <button
        type="button"
        onclick={() => {
          tab = t;
          onSelectId?.(t === 'overview' ? undefined : t);
          void load();
        }}
        class="rounded-md border px-3 py-1.5 text-xs font-semibold capitalize"
        style={tab === t
          ? 'background: var(--accent-strong); border-color: var(--accent-strong); color: #ffffff;'
          : 'background: var(--bg-card); border-color: var(--border-color);'}
      >
        {t === 'overview' ? 'DB Content Overview' : t}
      </button>
    {/each}
    {#if activeTableName}
      <button
        type="button"
        onclick={() => {
          tab = 'browser';
          onSelectId?.(activeTableName);
          void browseTable(activeTableName, true);
        }}
        class="rounded-md border px-3 py-1.5 text-xs font-semibold font-mono"
        style={tab === 'browser'
          ? 'background: var(--accent-strong); border-color: var(--accent-strong); color: #ffffff;'
          : 'background: var(--bg-card); border-color: var(--border-color);'}
      >
        Table: {activeTableName}
      </button>
    {/if}
    <input
      type="search"
      bind:value={query}
      oninput={onSearchInput}
      placeholder={tab === 'browser'
        ? `Server-side search ${activeTableName}…`
        : tab === 'addresses'
          ? 'Search address…'
          : 'Commodity code prefix…'}
      class="ml-auto w-64"
      onkeydown={(e) => e.key === 'Enter' && load()}
    />
    <button
      type="button"
      onclick={load}
      class="rounded-md border px-3 py-1.5 text-xs font-semibold"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      Search
    </button>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  {#if table}
    <TblxTable
      payload={table}
      totalEstimate={tab === 'browser' ? totalRows : undefined}
      hasMore={tab === 'browser' ? hasMore : false}
      loadingMore={loadingMore}
      onLoadMore={tab === 'browser' ? () => void browseTable(activeTableName, false) : undefined}
      onRowClick={tab === 'overview' ? openTableFromOverview : undefined}
    />
  {/if}
</div>
