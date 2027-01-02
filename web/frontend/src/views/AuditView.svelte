<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest } from '../lib/api';
  import { formatDateTime } from '../lib/labels';
  import type { GUITablePayload } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { onNavigate }: Props = $props();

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

  interface ArchiveSummary {
    shipments: number;
    packages: number;
    closings: number;
    carrier_labels: number;
    closing_docs: number;
    total_blobs: number;
    total_blob_bytes: number;
    linked_shipments: number;
  }

  interface BlobVerifyReport {
    valid: boolean;
    checked: number;
    unique_files: number;
    failures?: string[];
    verified_at: string;
  }

  let health = $state<Record<string, unknown> | null>(null);
  let ready = $state<Record<string, unknown> | null>(null);
  let jobsTable = $state<GUITablePayload | null>(null);
  let chainReport = $state<AuditChainReport | null>(null);
  let retentionReport = $state<RetentionReport | null>(null);
  let archiveSummary = $state<ArchiveSummary | null>(null);
  let blobVerify = $state<BlobVerifyReport | null>(null);
  let verifyingBlobs = $state(false);
  let ledgerEvents = $state<AuditLedgerEntry[]>([]);
  let error = $state('');

  async function verifyBlobs(): Promise<void> {
    verifyingBlobs = true;
    try {
      blobVerify = await apiRequest<BlobVerifyReport>('/api/archive/verify');
    } catch (e) {
      error = e instanceof Error ? e.message : 'WORM blob verification failed';
    } finally {
      verifyingBlobs = false;
    }
  }

  async function load(): Promise<void> {
    error = '';
    try {
      const [h, r, j, ch, ret, evs, arch] = await Promise.all([
        apiRequest<Record<string, unknown>>('/healthz'),
        apiRequest<Record<string, unknown>>('/readyz'),
        apiRequest<GUITablePayload>('/api/jobs?format=tblx'),
        apiRequest<AuditChainReport>('/api/audit/chain/verify').catch(() => null),
        apiRequest<RetentionReport>('/api/gdpr/retention-report').catch(() => null),
        apiRequest<AuditLedgerEntry[]>('/api/audit/events?limit=100').catch(() => []),
        apiRequest<ArchiveSummary>('/api/archive/summary').catch(() => null)
      ]);
      health = h;
      ready = r;
      jobsTable = j;
      chainReport = ch;
      retentionReport = ret;
      ledgerEvents = evs ?? [];
      archiveSummary = arch;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to query runtime health';
    }
  }

  function auditResourceHref(resource: string, resourceID: string): string {
    const id = (resourceID ?? '').trim();
    if (!id) return '';
    const r = (resource ?? '').trim().toLowerCase();
    if (r === 'consignment' || r === 'dconsignment' || r === 'shipment') {
      return `/shipments/${encodeURIComponent(id)}`;
    }
    if (r === 'customer' || r === 'recipient' || r === 'baddress') {
      return `/recipients/${encodeURIComponent(id)}`;
    }
    if (r === 'tracking' || r === 'tracking_id') {
      return `/tracking-ids/${encodeURIComponent(id)}`;
    }
    if (r === 'agent') {
      return `/agents/${encodeURIComponent(id)}`;
    }
    if (r === 'forwarder' || r === 'bforwarder') {
      return `/routing/${encodeURIComponent(id)}`;
    }
    if (r === 'packing' || r === 'dpacking') {
      return `/packing/${encodeURIComponent(id)}`;
    }
    return '';
  }

  function auditActorHref(actor: string): string {
    const a = (actor ?? '').trim();
    if (!a || a === '—') return '';
    const lower = a.toLowerCase();
    if (lower === 'system' || lower === 'anonymous' || lower === 'scheduler') return '';
    return `/agents/${encodeURIComponent(a)}`;
  }

  const ledgerTable = $derived<GUITablePayload>({
    version: 1,
    title: 'GoBD Hash-Chained Audit Ledger (Append-Only)',
    columns: [
      { key: 'id', header: 'ID', align: 'right', kind: 'number' },
      { key: 'ts', header: 'Timestamp', align: 'right', kind: 'date' },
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
    cellLinks: ledgerEvents.map((e) => [
      '',
      '',
      auditActorHref(e.actor),
      '',
      auditResourceHref(e.resource, e.resource_id),
      '',
      '',
      ''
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
      <h1 class="text-xl font-bold">Compliance, Audit &amp; Background Jobs</h1>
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
            <div>Anonymizable Recipients: <strong class="font-mono" style="color: var(--text-main);">{retentionReport.anonymizable_customers.toLocaleString()}</strong></div>
            <div>Already Anonymized: <strong class="font-mono" style="color: var(--text-main);">{retentionReport.already_anonymized_count.toLocaleString()}</strong></div>
          </div>
        </div>
      {/if}
    </div>
  {/if}

  {#if archiveSummary}
    <div class="okuri-surface rounded-xl p-4 text-xs">
      <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <h2 class="text-sm font-bold">WORM Shipping Proof Archive (HGB / Customs)</h2>
          {#if blobVerify}
            <StatusBadge
              label={blobVerify.valid ? `VERIFIED (${blobVerify.unique_files} files)` : `FAILED (${blobVerify.failures?.length ?? 1})`}
              tone={blobVerify.valid ? 'ok' : 'err'}
            />
          {/if}
        </div>
        <button
          type="button"
          disabled={verifyingBlobs}
          onclick={verifyBlobs}
          class="rounded-md border px-2.5 py-1 text-xs font-semibold disabled:opacity-50"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          {verifyingBlobs ? 'Verifying SHA-256…' : 'Verify All WORM Blobs'}
        </button>
      </div>
      <div class="grid grid-cols-2 gap-2 sm:grid-cols-4" style="color: var(--text-muted);">
        <div>Archived Shipments: <strong class="font-mono" style="color: var(--text-main);">{archiveSummary.shipments.toLocaleString()}</strong> ({archiveSummary.linked_shipments.toLocaleString()} linked)</div>
        <div>Carrier PDF Labels: <strong class="font-mono" style="color: var(--text-main);">{archiveSummary.carrier_labels.toLocaleString()}</strong></div>
        <div>Handover Manifests: <strong class="font-mono" style="color: var(--text-main);">{archiveSummary.closing_docs.toLocaleString()}</strong> ({archiveSummary.closings.toLocaleString()} runs)</div>
        <div>WORM Size: <strong class="font-mono" style="color: var(--text-main);">{(archiveSummary.total_blob_bytes / (1024 * 1024)).toFixed(1)} MiB</strong></div>
      </div>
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
    <TblxTable payload={ledgerTable} emptyMessage="No audit ledger events recorded yet." {onNavigate} />
  {/if}

  {#if jobsTable}
    <TblxTable payload={jobsTable} emptyMessage="No background jobs registered." />
  {/if}
</div>
