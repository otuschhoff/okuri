<script lang="ts">
  import { apiRequest } from '../lib/api';
  import type { GUITablePayload } from '../lib/tblx';
  import TblxTable from '../lib/components/TblxTable.svelte';

  let partId = $state('1');
  let company = $state('01');
  let table = $state<GUITablePayload | null>(null);
  let error = $state('');

  async function loadRollup(): Promise<void> {
    error = '';
    table = null;
    try {
      const qs = new URLSearchParams({ format: 'tblx', company });
      table = await apiRequest<GUITablePayload>(
        `/api/prefcalc/parts/${encodeURIComponent(partId)}/rollup?${qs.toString()}`
      );
    } catch (e) {
      error = e instanceof Error ? e.message : 'Preference rollup failed';
    }
  }
</script>

<div class="space-y-4">
  <div>
    <h1 class="text-xl font-bold">Preference Calculation</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Fixed-point BOM origin rollup across pPart and pBOM with tblx projection, XLSX, and PDF export.
    </p>
  </div>

  <div class="okuri-surface flex flex-wrap items-end gap-3 rounded-xl p-4">
    <div>
      <label class="mb-1 block text-xs font-medium" for="pc-id">Part ID</label>
      <input id="pc-id" type="number" min="1" bind:value={partId} class="w-28" />
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="pc-co">Company</label>
      <input id="pc-co" type="text" bind:value={company} class="w-24" />
    </div>
    <button
      type="button"
      onclick={loadRollup}
      class="rounded-md px-4 py-1.5 text-xs font-semibold text-white"
      style="background: var(--accent-strong);"
    >
      Compute Rollup
    </button>
    <a
      href={`/api/prefcalc/parts/${encodeURIComponent(partId)}/rollup.xlsx?company=${encodeURIComponent(company)}`}
      class="rounded-md border px-3 py-1.5 text-xs font-semibold"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      Export XLSX
    </a>
    <a
      href={`/api/prefcalc/parts/${encodeURIComponent(partId)}/rollup.pdf?company=${encodeURIComponent(company)}`}
      target="_blank"
      rel="noreferrer"
      class="rounded-md border px-3 py-1.5 text-xs font-semibold"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      Export PDF
    </a>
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
