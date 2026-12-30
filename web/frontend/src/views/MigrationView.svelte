<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type VerifyReport } from '../lib/api';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  let status = $state<Record<string, unknown> | null>(null);
  let verifyReport = $state<VerifyReport | null>(null);
  let exportTable = $state('');
  let message = $state('');
  let error = $state('');
  let busy = $state(false);

  async function loadStatus(): Promise<void> {
    error = '';
    try {
      status = await apiRequest<Record<string, unknown>>('/api/migrate/status');
    } catch (e) {
      error = e instanceof Error ? e.message : 'Migration engine unavailable';
    }
  }

  async function runAction(path: string, label: string): Promise<void> {
    busy = true;
    error = '';
    message = '';
    try {
      const resp = await apiRequest<Record<string, unknown>>(path, { method: 'POST' });
      if (path.endsWith('/verify')) {
        verifyReport = resp as unknown as VerifyReport;
      }
      message = `${label} completed.`;
      await loadStatus();
    } catch (e) {
      error = e instanceof Error ? e.message : `${label} failed`;
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    void loadStatus();
  });
</script>

<div class="space-y-5">
  <div>
    <h1 class="text-xl font-bold">Database Migration (MSSQL → SQLite)</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Online lossless replication of active and dormant tables, SHA-256 verification, controlled cutover, and CSV archive export.
    </p>
  </div>

  <div class="flex flex-wrap gap-2">
    <button
      type="button"
      disabled={busy}
      onclick={() => runAction('/api/migrate/sync', 'Incremental sync')}
      class="rounded-md px-3 py-1.5 text-xs font-semibold text-white disabled:opacity-50"
      style="background: var(--accent-strong);"
    >
      Run Incremental Sync
    </button>
    <button
      type="button"
      disabled={busy}
      onclick={() => runAction('/api/migrate/verify', 'SHA-256 verify')}
      class="rounded-md border px-3 py-1.5 text-xs font-semibold disabled:opacity-50"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      Verify Checksums
    </button>
    <button
      type="button"
      disabled={busy}
      onclick={() => runAction('/api/migrate/cutover', 'Cutover')}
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
        href={`/api/migrate/tables/${encodeURIComponent(exportTable.trim())}/export.csv`}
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

  {#if status}
    <div class="okuri-surface rounded-xl p-4">
      <h2 class="mb-2 text-sm font-bold">Sync State</h2>
      <pre class="max-h-72 overflow-auto font-mono text-xs">{JSON.stringify(status, null, 2)}</pre>
    </div>
  {/if}

  {#if verifyReport}
    <div class="okuri-surface rounded-xl p-4">
      <div class="mb-3 flex items-center justify-between">
        <h2 class="text-sm font-bold">Verification Report</h2>
        <StatusBadge
          label={verifyReport.all_matched ? 'ALL MATCHED' : 'MISMATCH'}
          tone={verifyReport.all_matched ? 'ok' : 'err'}
        />
      </div>
      <table class="w-full border-collapse text-left text-xs">
        <thead>
          <tr style="border-bottom: 1px solid var(--border-color);">
            <th class="py-1.5">Table</th>
            <th class="py-1.5">Source Rows</th>
            <th class="py-1.5">Target Rows</th>
            <th class="py-1.5">Status</th>
          </tr>
        </thead>
        <tbody>
          {#each verifyReport.tables as t}
            <tr style="border-bottom: 1px solid var(--border-color);">
              <td class="py-1.5 font-mono">{t.table_name}</td>
              <td class="py-1.5">{t.source_rows}</td>
              <td class="py-1.5">{t.target_rows}</td>
              <td class="py-1.5">
                <StatusBadge label={t.matched ? 'OK' : t.mismatch_reason || 'MISMATCH'} tone={t.matched ? 'ok' : 'err'} />
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>
