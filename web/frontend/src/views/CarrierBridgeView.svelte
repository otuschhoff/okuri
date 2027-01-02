<script lang="ts">
  import { onMount } from 'svelte';
  import { ArrowRight, CheckSquare, Info, Lock, Search } from '@lucide/svelte';
  import { apiRequest, type CarrierEvent, type Consignment } from '../lib/api';
  import { formatCountry, formatState } from '../lib/labels';
  import { withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload, GUITone } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import ShipmentDispatchPanel from '../lib/components/ShipmentDispatchPanel.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface ArchivedClosing {
    closing_id: string;
    closing_date: string;
    carrier: string;
    mandant: string;
    shipment_count: number;
    document_count: number;
  }

  interface Props {
    readOnly?: boolean;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { readOnly = false, onNavigate }: Props = $props();

  let shipmentQuery = $state('');
  let shipmentMatches = $state<Consignment[]>([]);
  let searchingShipments = $state(false);
  let pickedShipment = $state<Consignment | null>(null);

  let closingCarrier = $state('DHL');
  let closingFull = $state(true);
  let closingBusy = $state(false);

  let events = $state<CarrierEvent[]>([]);
  let closings = $state<ArchivedClosing[]>([]);
  let statusMsg = $state('');
  let error = $state('');

  function statusTone(st: string): GUITone {
    if (st === 'succeeded') return 'success';
    if (st === 'failed') return 'critical';
    return 'warning';
  }

  const eventsTable = $derived<GUITablePayload>({
    version: 1,
    title: 'Live Outbound Dispatch Events',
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

  const closingsTable = $derived<GUITablePayload>({
    version: 1,
    title: 'Archived End-of-Day Closings',
    columns: [
      { key: 'date', header: 'Closing Date', align: 'right', kind: 'date' },
      { key: 'carrier', header: 'Carrier', align: 'left', kind: 'carrier' },
      { key: 'shipments', header: 'Shipments', align: 'right', kind: 'number' },
      { key: 'docs', header: 'Manifest Docs', align: 'right', kind: 'number' },
      { key: 'closing_id', header: 'Closing ID', align: 'left', kind: 'text' }
    ],
    rows: closings.map((cl) => [
      (cl.closing_date ?? '').slice(0, 10) || '—',
      cl.carrier || '—',
      String(cl.shipment_count),
      String(cl.document_count),
      cl.closing_id
    ]),
    stats: { totalRows: closings.length }
  });

  let searchTimer: ReturnType<typeof setTimeout> | null = null;
  function onShipmentSearchInput(): void {
    if (searchTimer) clearTimeout(searchTimer);
    const q = shipmentQuery.trim();
    if (!q) {
      shipmentMatches = [];
      return;
    }
    searchTimer = setTimeout(() => {
      void searchShipments(q);
    }, 200);
  }

  async function searchShipments(q: string): Promise<void> {
    searchingShipments = true;
    try {
      const url = withVisibilityQuery(`/api/consignments?q=${encodeURIComponent(q)}&limit=8&sort_by=date&sort_dir=desc`);
      shipmentMatches = (await apiRequest<Consignment[]>(url)) ?? [];
    } catch {
      shipmentMatches = [];
    } finally {
      searchingShipments = false;
    }
  }

  function selectShipment(c: Consignment): void {
    pickedShipment = c;
    shipmentMatches = [];
    shipmentQuery = `#${c.consignment_number}${c.recipient_name ? ` — ${c.recipient_name}` : ''}`;
  }

  async function loadAll(): Promise<void> {
    try {
      const [evResp, clResp] = await Promise.all([
        apiRequest<CarrierEvent[]>('/api/carrier/events?limit=50').catch(() => []),
        apiRequest<ArchivedClosing[]>('/api/archive/closings?limit=50').catch(() => [])
      ]);
      events = evResp ?? [];
      closings = clResp ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load carrier dispatch data';
    }
  }

  async function runDailyClosing(): Promise<void> {
    if (readOnly || closingBusy) return;
    closingBusy = true;
    error = '';
    statusMsg = '';
    try {
      const resp = await apiRequest<{ job_id: string }>('/api/carrier/daily-closing', {
        method: 'POST',
        body: JSON.stringify({
          carrier: closingCarrier,
          full: closingFull
        })
      });
      statusMsg = `Queued ${closingFull ? 'full' : 'flag'} daily closing for ${closingCarrier} (Job ${resp.job_id}).`;
      await loadAll();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Daily closing failed';
    } finally {
      closingBusy = false;
    }
  }

  onMount(() => {
    void loadAll();
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="shrink-0">
    <h1 class="text-xl font-bold">Carrier Dispatch</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Book shipping labels, compare carrier options, and run end-of-day closings for DHL Express, FedEx, and UPS.
    </p>
  </div>

  <!-- Workflow explanation (transport mode is abstracted away; admins configure it in Settings) -->
  <div class="okuri-surface shrink-0 rounded-xl p-4 text-xs">
    <div class="mb-2.5 flex items-center gap-1.5 text-[11px] font-bold uppercase tracking-wide" style="color: var(--text-muted);">
      <Info class="h-3.5 w-3.5" style="color: var(--accent);" />
      <span>Outbound Dispatch Workflow</span>
    </div>
    <div class="grid grid-cols-1 gap-2.5 md:grid-cols-3">
      <div class="rounded-lg border p-2.5" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="font-semibold" style="color: var(--text-main);">1. Pack &amp; Rate-Shop</div>
        <p class="mt-1 text-[11px] leading-relaxed" style="color: var(--text-muted);">
          Pick a packed shipment below (or directly from <strong>Shipments</strong>) to inspect billable vs. volumetric weight, customs requirements, and recommended carrier services.
        </p>
      </div>
      <div class="rounded-lg border p-2.5" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="font-semibold" style="color: var(--text-main);">2. Book &amp; Print Label</div>
        <p class="mt-1 text-[11px] leading-relaxed" style="color: var(--text-muted);">
          okuri routes the booking asynchronously through the configured carrier transport, attaches the tracking ID and PDF label to the shipment, and archives it permanently.
        </p>
      </div>
      <div class="rounded-lg border p-2.5" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="font-semibold" style="color: var(--text-main);">3. Daily Closing &amp; Auto-Tracking</div>
        <p class="mt-1 text-[11px] leading-relaxed" style="color: var(--text-muted);">
          Run end-of-day closing per carrier at pickup to generate handover manifests. Subsequent transit and delivery milestones advance shipment status automatically.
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
            <strong>Read-only preparation mode is active</strong> — you can preview billable weights and carrier benchmarks below, while live label bookings and closings are safely disabled.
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

  <!-- Quick Shipment Rate-Shop & Booking + End-of-Day Daily Closing -->
  <div class="grid shrink-0 grid-cols-1 gap-4 lg:grid-cols-3">
    <div class="okuri-surface space-y-3 rounded-xl p-4 lg:col-span-2">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h2 class="text-xs font-bold uppercase tracking-wide" style="color: var(--text-muted);">
          Inspect Shipment &amp; Book Label
        </h2>
        {#if pickedShipment}
          <a
            href={`/shipments/${pickedShipment.id}`}
            onclick={(e) => {
              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate && pickedShipment) {
                e.preventDefault();
                onNavigate('consignments', String(pickedShipment.id));
              }
            }}
            class="text-xs font-semibold underline-offset-2 hover:underline"
            style="color: var(--accent);"
          >
            Open Shipment #{pickedShipment.consignment_number} →
          </a>
        {/if}
      </div>

      <div class="relative">
        <Search class="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2" style="color: var(--text-muted);" />
        <input
          type="search"
          bind:value={shipmentQuery}
          oninput={onShipmentSearchInput}
          placeholder="Search shipment # (e.g. 893) or recipient name…"
          class="w-full pl-8 text-xs"
        />
        {#if shipmentMatches.length > 0}
          <div
            class="absolute left-0 right-0 top-full z-20 mt-1 max-h-60 overflow-y-auto rounded-lg border p-1 shadow-xl"
            style="background: var(--bg-main); border-color: var(--border-color);"
          >
            {#each shipmentMatches as c (c.id)}
              <button
                type="button"
                onclick={() => selectShipment(c)}
                class="flex w-full items-center justify-between gap-2 rounded px-2.5 py-1.5 text-left text-xs hover:opacity-85"
                style="background: var(--bg-card);"
              >
                <span class="truncate">
                  <strong class="font-mono">#{c.consignment_number}</strong>
                  {#if c.recipient_name}
                    <span class="ml-1.5">{c.recipient_name}</span>
                  {/if}
                  <span class="ml-1.5" style="color: var(--text-muted);">
                    · {formatCountry(c.destination_country)} · {formatState(c.effective_state || c.state)}
                  </span>
                </span>
                <span class="shrink-0 font-mono text-[10px]" style="color: var(--text-muted);">
                  {(c.consignment_date ?? '').slice(0, 10)}
                </span>
              </button>
            {/each}
          </div>
        {:else if searchingShipments}
          <div class="mt-1 text-[11px]" style="color: var(--text-muted);">Searching shipments…</div>
        {/if}
      </div>

      {#if pickedShipment}
        <ShipmentDispatchPanel
          consignmentId={pickedShipment.id}
          isFinalized={false}
          {readOnly}
          recipientName={pickedShipment.recipient_name}
          country={pickedShipment.destination_country}
          {onNavigate}
          onBooked={(jobId) => {
            statusMsg = `Queued carrier booking (Job ${jobId}).`;
            void loadAll();
          }}
        />
      {:else}
        <p class="text-[11px]" style="color: var(--text-muted);">
          Select a shipment to compute per-parcel billable weight, check customs requirements, compare carrier options, and dispatch labels.
        </p>
      {/if}
    </div>

    <!-- End-of-Day Daily Closing -->
    <div class="okuri-surface flex flex-col justify-between gap-3 rounded-xl p-4 text-xs">
      <div class="space-y-2.5">
        <div class="flex items-center gap-1.5 text-xs font-bold uppercase tracking-wide" style="color: var(--text-muted);">
          <CheckSquare class="h-3.5 w-3.5" style="color: var(--accent);" />
          <span>End-of-Day Daily Closing</span>
        </div>
        <p class="text-[11px] leading-relaxed" style="color: var(--text-muted);">
          Transmit staged parcels for pickup, generate the carrier handover manifest, and mark the batch dispatched.
        </p>
        <div>
          <label class="mb-1 block text-[11px] font-medium" for="dc-carrier">Carrier</label>
          <select id="dc-carrier" bind:value={closingCarrier} disabled={readOnly} class="w-full text-xs">
            <option value="DHL">DHL Express</option>
            <option value="FEDEX">FedEx</option>
            <option value="UPS">UPS</option>
          </select>
        </div>
        <label class="inline-flex items-center gap-2 text-[11px]" style="color: var(--text-muted);">
          <input type="checkbox" bind:checked={closingFull} disabled={readOnly} />
          <span>Full closing (transmit EDI &amp; archive handover manifest)</span>
        </label>
      </div>
      <button
        type="button"
        disabled={readOnly || closingBusy}
        onclick={() => void runDailyClosing()}
        title={readOnly ? 'Disabled while read-only mode is active' : 'Run carrier end-of-day closing'}
        class="w-full rounded-md px-3 py-2 text-xs font-semibold text-white disabled:cursor-not-allowed disabled:opacity-50"
        style="background: var(--accent-strong);"
      >
        {closingBusy ? 'Submitting Closing…' : `Run ${closingCarrier} Daily Closing`}
      </button>
    </div>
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

  {#if closings.length > 0}
    <TblxTable
      payload={closingsTable}
      searchPlaceholder="Filter closing date, carrier, closing ID…"
      emptyMessage="No archived daily closings."
      {onNavigate}
    />
  {/if}
</div>
