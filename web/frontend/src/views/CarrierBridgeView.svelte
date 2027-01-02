<script lang="ts">
  import { onMount } from 'svelte';
  import { ArrowRight, Info, Lock } from '@lucide/svelte';
  import { apiRequest, type CarrierEvent } from '../lib/api';
  import type { GUITablePayload, GUITone } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    readOnly?: boolean;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { readOnly = false, onNavigate }: Props = $props();

  let carrier = $state('DHL');
  let consignmentId = $state('1');
  let serviceCode = $state('EXPRESS');
  let events = $state<CarrierEvent[]>([]);
  let statusMsg = $state('');
  let error = $state('');

  function statusTone(st: string): GUITone {
    if (st === 'succeeded') return 'success';
    if (st === 'failed') return 'critical';
    return 'warning';
  }

  const eventsTable = $derived<GUITablePayload>({
    version: 1,
    title: 'Carrier Dispatch Events',
    columns: [
      { key: 'job_id', header: 'Job ID', align: 'left', kind: 'text' },
      { key: 'carrier', header: 'Carrier', align: 'left', kind: 'carrier' },
      { key: 'command', header: 'Command', align: 'left', kind: 'text' },
      { key: 'tracking', header: 'Tracking', align: 'left', kind: 'text' },
      { key: 'status', header: 'Status', align: 'left', kind: 'status' }
    ],
    rows: events.map((ev) => [ev.job_id, ev.carrier, ev.command, ev.tracking_number ?? '—', ev.status]),
    cellTones: events.map((ev) => ['', '', '', '', statusTone(ev.status)]),
    cellLinks: events.map((ev) => [
      '',
      '',
      '',
      ev.tracking_number ? `/tracking-ids/${encodeURIComponent(ev.tracking_number)}` : '',
      ''
    ]),
    stats: { totalRows: events.length }
  });

  async function loadEvents(): Promise<void> {
    try {
      const resp = await apiRequest<CarrierEvent[]>('/api/carrier/events?limit=50');
      events = resp ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load carrier events';
    }
  }

  async function dispatchShipment(): Promise<void> {
    if (readOnly) return;
    error = '';
    statusMsg = '';
    try {
      const resp = await apiRequest<{ job_id: string }>('/api/carrier/labels', {
        method: 'POST',
        body: JSON.stringify({
          carrier,
          consignment_id: Number(consignmentId),
          service_code: serviceCode
        })
      });
      statusMsg = `Queued carrier job ${resp.job_id}`;
      await loadEvents();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Carrier dispatch failed';
    }
  }

  onMount(() => {
    void loadEvents();
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="shrink-0">
    <h1 class="text-xl font-bold">Carrier Dispatch</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Book shipping labels and run end-of-day closings in <strong>Normal mode</strong> (direct DHL, FedEx, UPS REST APIs) or <strong>Legacy mode</strong> (SOAP middleware bridge).
    </p>
  </div>

  <!-- Workflow explanation -->
  <div class="okuri-surface shrink-0 rounded-xl p-4 text-xs">
    <div class="mb-2.5 flex items-center gap-1.5 text-[11px] font-bold uppercase tracking-wide" style="color: var(--text-muted);">
      <Info class="h-3.5 w-3.5" style="color: var(--accent);" />
      <span>Outbound Dispatch Workflow</span>
    </div>
    <div class="grid grid-cols-1 gap-2.5 md:grid-cols-3">
      <div class="rounded-lg border p-2.5" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="font-semibold" style="color: var(--text-main);">1. Queue Booking Job</div>
        <p class="mt-1 text-[11px] leading-relaxed" style="color: var(--text-muted);">
          Selecting a shipment, carrier, and service enqueues an asynchronous booking job in okuri's bounded worker queue so UI actions never block on carrier API latency.
        </p>
      </div>
      <div class="rounded-lg border p-2.5" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="font-semibold" style="color: var(--text-main);">2. Normal Mode vs. Legacy Mode</div>
        <p class="mt-1 text-[11px] leading-relaxed" style="color: var(--text-muted);">
          <strong>Normal mode</strong> calls DHL Express, FedEx, or UPS REST APIs directly. <strong>Legacy mode</strong> proxies label &amp; closing commands through an existing SOAP carrier middleware during phased cutover.
        </p>
      </div>
      <div class="rounded-lg border p-2.5" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="font-semibold" style="color: var(--text-main);">3. Label, Tracking &amp; Daily Closing</div>
        <p class="mt-1 text-[11px] leading-relaxed" style="color: var(--text-muted);">
          Returned tracking numbers and PDF labels are recorded on the shipment and archived permanently. End-of-day closings transmit handover manifests and appear live in the feed below.
        </p>
      </div>
    </div>

    {#if readOnly}
      <div
        class="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2 text-[11px]"
        style="border-color: var(--border-color); background: var(--bg-subtle); color: var(--text-muted);"
      >
        <span class="inline-flex items-center gap-1.5">
          <Lock class="h-3.5 w-3.5 shrink-0" style="color: var(--accent);" />
          <span>
            <strong>Read-only preparation mode is active</strong> — outbound label booking is disabled to prevent duplicate live carrier bookings. Historical carrier orders, labels, and tracking timelines are browsable in:
          </span>
        </span>
        <span class="inline-flex items-center gap-2 font-semibold">
          <a
            href="/shipments"
            onclick={(e) => {
              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate) {
                e.preventDefault();
                onNavigate('consignments');
              }
            }}
            class="inline-flex items-center gap-0.5 underline-offset-2 hover:underline"
            style="color: var(--accent);"
          >
            Shipments <ArrowRight class="h-3 w-3" />
          </a>
          <a
            href="/carrier-orders"
            onclick={(e) => {
              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate) {
                e.preventDefault();
                onNavigate('carrier-orders');
              }
            }}
            class="inline-flex items-center gap-0.5 underline-offset-2 hover:underline"
            style="color: var(--accent);"
          >
            Carrier Orders <ArrowRight class="h-3 w-3" />
          </a>
          <a
            href="/tracking-ids"
            onclick={(e) => {
              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate) {
                e.preventDefault();
                onNavigate('tracking-ids');
              }
            }}
            class="inline-flex items-center gap-0.5 underline-offset-2 hover:underline"
            style="color: var(--accent);"
          >
            Tracking IDs <ArrowRight class="h-3 w-3" />
          </a>
        </span>
      </div>
    {/if}
  </div>

  <div class="okuri-surface flex shrink-0 flex-wrap items-end gap-3 rounded-xl p-4">
    <div>
      <label class="mb-1 block text-xs font-medium" for="cb-carrier">Carrier</label>
      <select id="cb-carrier" bind:value={carrier} disabled={readOnly}>
        <option value="DHL">DHL Express</option>
        <option value="FEDEX">FedEx</option>
        <option value="UPS">UPS</option>
      </select>
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="cb-cid">Shipment ID</label>
      <input id="cb-cid" type="number" min="1" bind:value={consignmentId} disabled={readOnly} class="w-32" />
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="cb-svc">Service Code</label>
      <input id="cb-svc" type="text" bind:value={serviceCode} disabled={readOnly} class="w-36" />
    </div>
    <button
      type="button"
      disabled={readOnly}
      onclick={dispatchShipment}
      title={readOnly ? 'Disabled while read-only mode is active' : 'Enqueue outbound carrier label booking'}
      class="rounded-md px-4 py-1.5 text-xs font-semibold text-white disabled:cursor-not-allowed disabled:opacity-50"
      style="background: var(--accent-strong);"
    >
      Dispatch Label
    </button>
  </div>

  {#if statusMsg}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-ok-bg); color: var(--status-ok-fg);">
      {statusMsg}
    </div>
  {/if}
  {#if error}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <TblxTable
    payload={eventsTable}
    emptyMessage={readOnly
      ? 'No outbound jobs dispatched in this session (read-only mode active).'
      : 'No carrier dispatch events recorded in this session.'}
    {onNavigate}
  />
</div>
