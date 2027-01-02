<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type CarrierEvent } from '../lib/api';
  import type { GUITablePayload, GUITone } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { onNavigate }: Props = $props();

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
      { key: 'carrier', header: 'Carrier', align: 'left', kind: 'text' },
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
    <h1 class="text-xl font-bold">Carrier Bridge</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Dispatch labels via Mode A (SOAP bridge) or Mode B (native DHL, FedEx, UPS REST).
    </p>
  </div>

  <div class="okuri-surface flex shrink-0 flex-wrap items-end gap-3 rounded-xl p-4">
    <div>
      <label class="mb-1 block text-xs font-medium" for="cb-carrier">Carrier</label>
      <select id="cb-carrier" bind:value={carrier}>
        <option value="DHL">DHL</option>
        <option value="FEDEX">FedEx</option>
        <option value="UPS">UPS</option>
      </select>
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="cb-cid">Consignment ID</label>
      <input id="cb-cid" type="number" min="1" bind:value={consignmentId} class="w-32" />
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="cb-svc">Service Code</label>
      <input id="cb-svc" type="text" bind:value={serviceCode} class="w-36" />
    </div>
    <button
      type="button"
      onclick={dispatchShipment}
      class="rounded-md px-4 py-1.5 text-xs font-semibold text-white"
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

  <TblxTable payload={eventsTable} emptyMessage="No carrier events recorded." {onNavigate} />
</div>
