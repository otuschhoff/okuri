<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest } from '../lib/api';
  import { formatDateTime } from '../lib/labels';
  import type { GUITablePayload } from '../lib/tblx';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface AuditChainReport {
    valid: boolean;
    checked_events: number;
    head_hash: string;
    broken_at_id?: number;
    reason?: string;
    verified_at: string;
  }

  interface RetentionReport {
    cutoff_date: string;
    retention_years: number;
    total_consignments: number;
    expired_consignments: number;
    total_customers: number;
    anonymizable_customers: number;
    already_anonymized_count: number;
    generated_at: string;
  }

  interface AuditLedgerEntry {
    id: number;
    timestamp_utc: string;
    actor: string;
    role: string;
    action: string;
    resource: string;
    resource_id: string;
    outcome: string;
    detail: string;
    entry_hash: string;
  }

  let health = $state<Record<string, unknown> | null>(null);
  let ready = $state<Record<string, unknown> | null>(null);
  let jobsTable = $state<GUITablePayload | null>(null);
  let chainReport = $state<AuditChainReport | null>(null);
  let retentionReport = $state<RetentionReport | null>(null);
  let ledgerEvents = $state<AuditLedgerEntry[]>([]);
  let error = $state('');

  async function load(): Promise<void> {
    error = '';
    try {
      const [h, r, j, ch, ret, evs] = await Promise.all([
        apiRequest<Record<string, unknown>>('/healthz'),
        apiRequest<Record<string, unknown>>('/readyz'),
        apiRequest<GUITablePayload>('/api/jobs?format=tblx'),
        apiRequest<AuditChainReport>('/api/audit/chain/verify').catch(() => null),
        apiRequest<RetentionReport>('/api/gdpr/retention-report').catch(() => null),
        apiRequest<AuditLedgerEntry[]>('/api/audit/events?limit=100').catch(() => [])
      ]);
      health = h;
      ready = r;
      jobsTable = j;
      chainReport = ch;
      retentionReport = ret;
      ledgerEvents = evs ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to query runtime health';
    }
  }

  const ledgerTable = $derived<GUITablePayload>({
    version: 1,
    title: 'GoBD Hash-Chained Audit Ledger (Append-Only)',
    columns: [
      { key: 'id', header: 'ID', align: 'right', kind: 'number' },
      { key: 'ts', header: 'Timestamp', align: 'left', kind: 'date' },
      { key: 'actor', header: 'Actor', align: 'left', kind: 'text' },
      { key: 'action', header: 'Action', align: 'left', kind: 'text' },
      { key: 'resource', header: 'Resource', align: 'left', kind: 'text' },
      { key: 'outcome', header: 'Outcome', align: 'left', kind: 'text' },
      { key: 'detail', header: 'Detail', align: 'left', kind: 'text' },
      { key: 'hash', header: 'SHA-256 (prefix)', align: 'left', kind: 'text' }
    ],
    rows: ledgerEvents.map((e) => [
      String(e.id),
      formatDateTime(e.timestamp_utc),
      e.actor,
      e.action,
      e.resource_id ? `${e.resource}/${e.resource_id}` : e.resource,
      e.outcome,
      e.detail || '—',
      e.entry_hash.slice(0, 12)
    ]),
    stats: { totalRows: ledgerEvents.length }
  });

  onMount(() => {
    void load();
  });
</script>

<div class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-2">
    <div>
      <h1 class="text-xl font-bold">Audit, Compliance &amp; Background Jobs</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        GoBD append-only hash chain, Z3 tax archive export, GDPR 10-year retention posture, and runtime health.
      </p>
    </div>
    <div class="flex items-center gap-2">
      {#if chainReport}
        <a
          href="/api/audit/gobd-export.zip"
          class="rounded-md px-3 py-1.5 text-xs font-semibold text-white"
          style="background: var(--accent-strong);"
        >
          Download GoBD Z3 ZIP
        </a>
      {/if}
      <button
        type="button"
        onclick={load}
        class="rounded-md border px-3 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        Refresh &amp; Verify
      </button>
    </div>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  {#if chainReport || retentionReport}
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
      {#if chainReport}
        <div class="okuri-surface rounded-xl p-4 text-xs">
          <div class="mb-2 flex items-center justify-between">
            <h2 class="text-sm font-bold">GoBD Audit Hash Chain</h2>
            <StatusBadge
              label={chainReport.valid ? 'VALID (SHA-256)' : 'BROKEN'}
              tone={chainReport.valid ? 'ok' : 'err'}
            />
          </div>
          <div class="space-y-1" style="color: var(--text-muted);">
            <div>Verified Events: <strong class="font-mono" style="color: var(--text-main);">{chainReport.checked_events.toLocaleString()}</strong></div>
            <div class="truncate">Head Hash: <strong class="select-text font-mono" style="color: var(--text-main);">{chainReport.head_hash}</strong></div>
            <div>Last Verified: <strong style="color: var(--text-main);">{formatDateTime(chainReport.verified_at)}</strong></div>
          </div>
        </div>
      {/if}
      {#if retentionReport}
        <div class="okuri-surface rounded-xl p-4 text-xs">
          <div class="mb-2 flex items-center justify-between">
            <h2 class="text-sm font-bold">GDPR / HGB Retention Posture</h2>
            <StatusBadge label={`${retentionReport.retention_years} yr HGB/AO`} tone="neutral" />
          </div>
          <div class="grid grid-cols-2 gap-1.5" style="color: var(--text-muted);">
            <div>Cutoff Date: <strong class="font-mono" style="color: var(--text-main);">{retentionReport.cutoff_date}</strong></div>
            <div>Expired Consignments: <strong class="font-mono" style="color: var(--text-main);">{retentionReport.expired_consignments.toLocaleString()}</strong></div>
            <div>Anonymizable Customers: <strong class="font-mono" style="color: var(--text-main);">{retentionReport.anonymizable_customers.toLocaleString()}</strong></div>
            <div>Already Anonymized: <strong class="font-mono" style="color: var(--text-main);">{retentionReport.already_anonymized_count.toLocaleString()}</strong></div>
          </div>
        </div>
      {/if}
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

  {#if ledgerEvents.length > 0}
    <TblxTable payload={ledgerTable} emptyMessage="No audit ledger events recorded yet." />
  {/if}

  {#if jobsTable}
    <TblxTable payload={jobsTable} emptyMessage="No background jobs registered." />
  {/if}
</div>
