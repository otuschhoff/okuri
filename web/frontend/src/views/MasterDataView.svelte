<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest } from '../lib/api';
  import type { GUITablePayload } from '../lib/tblx';
  import TblxTable from '../lib/components/TblxTable.svelte';

  type MasterTab = 'overview' | 'addresses' | 'commodities';
  let tab = $state<MasterTab>('overview');
  let query = $state('');
  let table = $state<GUITablePayload | null>(null);
  let error = $state('');

  async function load(): Promise<void> {
    error = '';
    const endpoint =
      tab === 'overview'
        ? '/api/tables/overview?format=tblx&limit=100'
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

  onMount(() => {
    void load();
  });
</script>

<div class="space-y-4">
  <div>
    <h1 class="text-xl font-bold">Master Data</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Browse bAddress and bCommodityCodeSOVA projections rendered via tblx.
    </p>
  </div>

  <div class="flex flex-wrap items-center gap-2">
    {#each (['overview', 'addresses', 'commodities'] as MasterTab[]) as t}
      <button
        type="button"
        onclick={() => {
          tab = t;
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
    <input
      type="search"
      bind:value={query}
      placeholder={tab === 'addresses' ? 'Search address…' : 'Commodity code prefix…'}
      class="ml-auto w-56"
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
    <TblxTable payload={table} />
  {/if}
</div>
