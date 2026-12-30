<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest } from '../lib/api';
  import type { GUITablePayload } from '../lib/tblx';
  import TblxTable from '../lib/components/TblxTable.svelte';

  let health = $state<Record<string, unknown> | null>(null);
  let ready = $state<Record<string, unknown> | null>(null);
  let jobsTable = $state<GUITablePayload | null>(null);
  let error = $state('');

  async function load(): Promise<void> {
    error = '';
    try {
      const [h, r, j] = await Promise.all([
        apiRequest<Record<string, unknown>>('/healthz'),
        apiRequest<Record<string, unknown>>('/readyz'),
        apiRequest<GUITablePayload>('/api/jobs?format=tblx')
      ]);
      health = h;
      ready = r;
      jobsTable = j;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to query runtime health';
    }
  }

  onMount(() => {
    void load();
  });
</script>

<div class="space-y-4">
  <div class="flex items-center justify-between">
    <div>
      <h1 class="text-xl font-bold">Audit &amp; Background Jobs</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        Runtime liveness, readiness, SQLite WAL maintenance, and tblx job status projection.
      </p>
    </div>
    <button
      type="button"
      onclick={load}
      class="rounded-md border px-3 py-1.5 text-xs font-semibold"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      Refresh
    </button>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
    <div class="okuri-surface rounded-xl p-4">
      <h2 class="mb-2 text-sm font-bold">Liveness (/healthz)</h2>
      <pre class="font-mono text-xs">{JSON.stringify(health, null, 2)}</pre>
    </div>
    <div class="okuri-surface rounded-xl p-4">
      <h2 class="mb-2 text-sm font-bold">Readiness (/readyz)</h2>
      <pre class="font-mono text-xs">{JSON.stringify(ready, null, 2)}</pre>
    </div>
  </div>

  {#if jobsTable}
    <TblxTable payload={jobsTable} emptyMessage="No background jobs registered." />
  {/if}
</div>
