<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest } from '../lib/api';

  type MasterTab = 'addresses' | 'parts' | 'commodities';
  let tab = $state<MasterTab>('addresses');
  let query = $state('');
  let rows = $state<Record<string, unknown>[]>([]);
  let error = $state('');

  async function load(): Promise<void> {
    error = '';
    const endpoint =
      tab === 'addresses'
        ? `/api/addresses?q=${encodeURIComponent(query)}`
        : tab === 'parts'
          ? `/api/parts?q=${encodeURIComponent(query)}`
          : `/api/commodity-codes?q=${encodeURIComponent(query)}`;
    try {
      const resp = await apiRequest<{ items: Record<string, unknown>[] }>(endpoint);
      rows = resp.items ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load master data';
      rows = [];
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
      Browse bAddress, bPart, and bCommodityCodeSOVA records.
    </p>
  </div>

  <div class="flex flex-wrap items-center gap-2">
    {#each (['addresses', 'parts', 'commodities'] as MasterTab[]) as t}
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
        {t}
      </button>
    {/each}
    <input
      type="search"
      bind:value={query}
      placeholder="Search…"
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

  <div class="okuri-surface rounded-xl p-4 text-xs">
    {#if rows.length === 0}
      <p style="color: var(--text-muted);">No records returned.</p>
    {:else}
      <pre class="max-h-96 overflow-auto font-mono text-xs">{JSON.stringify(rows, null, 2)}</pre>
    {/if}
  </div>
</div>
