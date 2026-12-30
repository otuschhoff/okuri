<script lang="ts">
  import { apiRequest } from '../lib/api';
  import type { GUITablePayload } from '../lib/tblx';
  import TblxTable from '../lib/components/TblxTable.svelte';

  let verifyTable = $state<GUITablePayload | null>(null);
  let exportTable = $state('');
  let message = $state('');
  let error = $state('');
  let busy = $state(false);

  async function runSync(): Promise<void> {
    busy = true;
    error = '';
    message = '';
    try {
      await apiRequest('/api/migrate/sync', { method: 'POST' });
      message = 'Incremental sync completed.';
    } catch (e) {
      error = e instanceof Error ? e.message : 'Incremental sync failed';
    } finally {
      busy = false;
    }
  }

  async function runVerify(): Promise<void> {
    busy = true;
    error = '';
    message = '';
    try {
      verifyTable = await apiRequest<GUITablePayload>('/api/migrate/verify?format=tblx');
      message = 'SHA-256 verification completed.';
    } catch (e) {
      error = e instanceof Error ? e.message : 'Verification failed';
    } finally {
      busy = false;
    }
  }

  async function runCutover(): Promise<void> {
    busy = true;
    error = '';
    message = '';
    try {
      await apiRequest('/api/migrate/cutover', {
        method: 'POST',
        body: JSON.stringify({})
      });
      message = 'Cutover verified and completed.';
    } catch (e) {
      error = e instanceof Error ? e.message : 'Cutover failed';
    } finally {
      busy = false;
    }
  }
</script>

<div class="space-y-5">
  <div>
    <h1 class="text-xl font-bold">Database Migration (MSSQL → SQLite)</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Online lossless replication of active and dormant tables, SHA-256 verification, controlled cutover, and formula-safe CSV archive export.
    </p>
  </div>

  <div class="flex flex-wrap gap-2">
    <button
      type="button"
      disabled={busy}
      onclick={runSync}
      class="rounded-md px-3 py-1.5 text-xs font-semibold text-white disabled:opacity-50"
      style="background: var(--accent-strong);"
    >
      Run Incremental Sync
    </button>
    <button
      type="button"
      disabled={busy}
      onclick={runVerify}
      class="rounded-md border px-3 py-1.5 text-xs font-semibold disabled:opacity-50"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      Verify Checksums
    </button>
    <button
      type="button"
      disabled={busy}
      onclick={runCutover}
      class="rounded-md border px-3 py-1.5 text-xs font-semibold disabled:opacity-50"
      style="border-color: var(--status-warn-fg); background: var(--status-warn-bg); color: var(--status-warn-fg);"
    >
      Execute Cutover (Admin)
    </button>
  </div>

  <div class="okuri-surface flex flex-wrap items-center gap-2 rounded-xl p-4">
    <input
      type="text"
      bind:value={exportTable}
      placeholder="Dormant or active table name (e.g. zLegacyArchive)"
      class="w-72"
    />
    {#if exportTable.trim()}
      <a
        href={`/api/migrate/archive/${encodeURIComponent(exportTable.trim())}.csv`}
        class="rounded-md border px-3 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        Export Table CSV
      </a>
    {/if}
  </div>

  {#if message}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-ok-bg); color: var(--status-ok-fg);">
      {message}
    </div>
  {/if}
  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  {#if verifyTable}
    <TblxTable payload={verifyTable} />
  {/if}
</div>
