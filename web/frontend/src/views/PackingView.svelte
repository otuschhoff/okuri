<script lang="ts">
  import { apiRequest } from '../lib/api';

  let ownerGUID = $state('');
  let packingUnits = $state<Record<string, unknown>[]>([]);
  let error = $state('');
  let loading = $state(false);

  async function loadPacking(): Promise<void> {
    if (!ownerGUID.trim()) {
      error = 'Enter a consignment Owner GUID';
      return;
    }
    loading = true;
    error = '';
    try {
      const resp = await apiRequest<Record<string, unknown>[]>(
        `/api/packing/${encodeURIComponent(ownerGUID.trim())}`
      );
      packingUnits = resp ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load packing units';
      packingUnits = [];
    } finally {
      loading = false;
    }
  }
</script>

<div class="space-y-4">
  <div>
    <h1 class="text-xl font-bold">Packing &amp; Handling Units</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Inspect nested handling unit trees (dPacking) and serial-number assignments by owner GUID.
    </p>
  </div>

  <div class="flex items-center gap-2">
    <input type="text" bind:value={ownerGUID} class="w-80 font-mono" placeholder="Consignment Owner GUID" />
    <button
      type="button"
      onclick={loadPacking}
      class="rounded-md px-3 py-1.5 text-xs font-semibold text-white"
      style="background: var(--accent-strong);"
    >
      Load Packing Tree
    </button>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <div class="okuri-surface rounded-xl p-4 text-xs">
    {#if loading}
      <p style="color: var(--text-muted);">Loading…</p>
    {:else if packingUnits.length === 0}
      <p style="color: var(--text-muted);">Enter a consignment ID and click Load Packing Tree.</p>
    {:else}
      <pre class="overflow-x-auto font-mono text-xs">{JSON.stringify(packingUnits, null, 2)}</pre>
    {/if}
  </div>
</div>
