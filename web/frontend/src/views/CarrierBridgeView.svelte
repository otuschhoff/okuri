<script lang="ts">
  import { onMount } from 'svelte';
  import { Check, CheckSquare, CircleHelp, ExternalLink, Lock, Search } from '@lucide/svelte';
  import { apiRequest, type CarrierEvent, type Consignment } from '../lib/api';
  import { formatCompany, formatCountry, formatDate, formatState, stateTone } from '../lib/labels';
  import { getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload, GUITone } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import ShipmentDispatchPanel from '../lib/components/ShipmentDispatchPanel.svelte';
  import CountryFlag from '../lib/components/CountryFlag.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface ArchivedClosing {
    closing_id: string;
    closing_date: string;
    carrier: string;
    mandant: string;
    shipment_count: number;
    document_count: number;
  }

  type DispatchTab = 'book' | 'closing' | 'events';

  interface Props {
    readOnly?: boolean;
    selectedId?: string;
    onSelectId?: (id?: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
    onOpenHelp?: () => void;
  }

  let { readOnly = false, selectedId, onSelectId, onNavigate, onOpenHelp }: Props = $props();

  let subTab = $state<DispatchTab>('book');

  const SENDER_FILTER_KEY = 'okuri.dispatch.senders';

  function loadStoredSenders(): string[] {
    if (typeof window === 'undefined') return [];
    try {
      const raw = window.sessionStorage.getItem(SENDER_FILTER_KEY);
      if (!raw) return [];
      const parsed = JSON.parse(raw);
      return Array.isArray(parsed) ? parsed.filter((v): v is string => typeof v === 'string' && v.trim() !== '') : [];
    } catch {
      return [];
    }
  }

  function saveStoredSenders(codes: string[]): void {
    if (typeof window === 'undefined') return;
    try {
      if (codes.length === 0) {
        window.sessionStorage.removeItem(SENDER_FILTER_KEY);
      } else {
        window.sessionStorage.setItem(SENDER_FILTER_KEY, JSON.stringify(codes));
      }
    } catch {
      // Ignore storage failures.
    }
  }

  // Ready-to-book queue & optional global shipment search
  let readyQueue = $state<Consignment[]>([]);
  let loadingQueue = $state(false);
  let shipmentQuery = $state('');
  let searchResults = $state<Consignment[]>([]);
  let searchingShipments = $state(false);
  let selectedShipment = $state<Consignment | null>(null);
  let companyNames = $state<Record<string, string>>({});
  let selectedSenders = $state<string[]>(loadStoredSenders());

  // Secondary tabs (End-of-Day Closing & Dispatch Log)
  let closingCarrier = $state('DHL');
  let closingFull = $state(true);
  let closingBusy = $state(false);
  let events = $state<CarrierEvent[]>([]);
  let closings = $state<ArchivedClosing[]>([]);
  let loadedSecondary = $state(false);

  let statusMsg = $state('');
  let error = $state('');

  const senderOptions = $derived.by(() => {
    const codes = new Set<string>(Object.keys(companyNames));
    for (const c of readyQueue) {
      if (c.company?.trim()) codes.add(c.company.trim());
    }
    for (const c of searchResults) {
      if (c.company?.trim()) codes.add(c.company.trim());
    }
    for (const s of selectedSenders) {
      if (s.trim()) codes.add(s.trim());
    }
    return [...codes].sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));
  });

  const displayedList = $derived.by(() => {
    const base = shipmentQuery.trim() ? searchResults : readyQueue;
    if (selectedSenders.length === 0) return base;
    const allowed = new Set(selectedSenders);
    return base.filter((c) => allowed.has((c.company || '').trim()));
  });
  const selectedIsFinalized = $derived.by(() => {
    if (!selectedShipment) return false;
    const st = (selectedShipment.effective_state || selectedShipment.state || '').trim().toUpperCase();
    return st === 'D' || st === 'E' || st === 'V' || st === 'S' || st === 'C' || st === 'X';
  });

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
      formatDate(cl.closing_date),
      cl.carrier || '—',
      String(cl.shipment_count),
      String(cl.document_count),
      cl.closing_id
    ]),
    stats: { totalRows: closings.length }
  });

  function selectShipmentItem(c: Consignment, updateURL = true): void {
    selectedShipment = c;
    subTab = 'book';
    if (updateURL) {
      onSelectId?.(String(c.id));
    }
  }

  async function selectByRef(ref: string): Promise<void> {
    const num = Number.parseInt(ref, 10);
    if (!Number.isFinite(num) || num <= 0) return;
    const local =
      readyQueue.find((c) => c.id === num || c.consignment_number === num) ??
      searchResults.find((c) => c.id === num || c.consignment_number === num);
    if (local) {
      selectShipmentItem(local, false);
      return;
    }
    try {
      const detail = await apiRequest<{ consignment: Consignment }>(`/api/consignments/${num}`);
      if (detail?.consignment) {
        selectShipmentItem(detail.consignment, false);
        return;
      }
    } catch {
      // Fallback to consignment_number lookup.
    }
    try {
      const matches = await apiRequest<Consignment[]>(
        withVisibilityQuery(`/api/consignments?number=${num}&limit=1`)
      );
      if (matches && matches.length > 0) {
        selectShipmentItem(matches[0], false);
      }
    } catch {
      // Ignore missing deep-link ID.
    }
  }

  function buildCompanyQueryParam(): string {
    if (selectedSenders.length === 0) return '';
    return `&company=${encodeURIComponent(selectedSenders.join(','))}`;
  }

  function toggleSender(code: string): void {
    const next = selectedSenders.includes(code)
      ? selectedSenders.filter((s) => s !== code)
      : [...selectedSenders, code];
    selectedSenders = next;
    saveStoredSenders(next);
    void refreshForSenderFilter();
  }

  function clearSenderFilter(): void {
    if (selectedSenders.length === 0) return;
    selectedSenders = [];
    saveStoredSenders([]);
    void refreshForSenderFilter();
  }

  async function refreshForSenderFilter(): Promise<void> {
    await loadReadyQueue(false);
    const q = shipmentQuery.trim();
    if (q) {
      await searchShipments(q);
    }
    const list = displayedList;
    if (selectedShipment && !list.some((c) => c.id === selectedShipment?.id)) {
      if (list.length > 0) {
        selectShipmentItem(list[0], false);
      } else {
        selectedShipment = null;
      }
    } else if (!selectedShipment && list.length > 0) {
      selectShipmentItem(list[0], false);
    }
  }

  async function loadReadyQueue(loadCompanies = true): Promise<void> {
    loadingQueue = true;
    error = '';
    try {
      const url = withVisibilityQuery(
        `/api/consignments?state=O,F,R&limit=100&sort_by=date&sort_dir=desc${buildCompanyQueryParam()}`
      );
      const [list, names] = await Promise.all([
        apiRequest<Consignment[]>(url),
        loadCompanies
          ? apiRequest<Record<string, string>>(withVisibilityQuery('/api/companies')).catch(() => null)
          : Promise.resolve(null)
      ]);
      if (names) {
        companyNames = names;
      }
      readyQueue = list ?? [];
      const target = selectedId?.trim();
      if (target) {
        await selectByRef(target);
      } else if (!selectedShipment && readyQueue.length > 0) {
        selectShipmentItem(readyQueue[0], false);
      }
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load shipments ready for dispatch';
    } finally {
      loadingQueue = false;
    }
  }

  async function loadSecondary(): Promise<void> {
    try {
      const [evResp, clResp] = await Promise.all([
        apiRequest<CarrierEvent[]>('/api/carrier/events?limit=50').catch(() => []),
        apiRequest<ArchivedClosing[]>('/api/archive/closings?limit=50').catch(() => [])
      ]);
      events = evResp ?? [];
      closings = clResp ?? [];
      loadedSecondary = true;
    } catch {
      // Ignore secondary load errors.
    }
  }

  function switchTab(next: DispatchTab): void {
    subTab = next;
    if (next !== 'book' && !loadedSecondary) {
      void loadSecondary();
    }
  }

  let searchTimer: ReturnType<typeof setTimeout> | null = null;
  function onShipmentSearchInput(): void {
    if (searchTimer) clearTimeout(searchTimer);
    const q = shipmentQuery.trim();
    if (!q) {
      searchResults = [];
      searchingShipments = false;
      return;
    }
    searchTimer = setTimeout(() => {
      void searchShipments(q);
    }, 200);
  }

  async function searchShipments(q: string): Promise<void> {
    searchingShipments = true;
    try {
      const url = withVisibilityQuery(
        `/api/consignments?q=${encodeURIComponent(q)}&limit=30&sort_by=date&sort_dir=desc${buildCompanyQueryParam()}`
      );
      searchResults = (await apiRequest<Consignment[]>(url)) ?? [];
    } catch {
      searchResults = [];
    } finally {
      searchingShipments = false;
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
      await loadSecondary();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Daily closing failed';
    } finally {
      closingBusy = false;
    }
  }

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      selectedShipment = null;
      void loadReadyQueue();
    }
    lastIncludeHidden = cur;
  });

  $effect(() => {
    const target = selectedId?.trim();
    if (!target) {
      return;
    }
    if (
      selectedShipment &&
      (String(selectedShipment.id) === target || String(selectedShipment.consignment_number) === target)
    ) {
      return;
    }
    void selectByRef(target);
  });

  onMount(() => {
    void loadReadyQueue();
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <!-- Compact header + focused sub-navigation -->
  <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">Carrier Dispatch</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        Select a shipment awaiting dispatch to compare carrier options and book shipping labels.
      </p>
    </div>

    <div class="flex flex-wrap items-center gap-2">
      <div
        class="inline-flex rounded-lg border p-0.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
        role="tablist"
        aria-label="Carrier Dispatch Views"
      >
        <button
          type="button"
          role="tab"
          aria-selected={subTab === 'book'}
          onclick={() => switchTab('book')}
          class="rounded-md px-3 py-1 transition-colors"
          style={subTab === 'book'
            ? 'background: var(--accent-strong); color: #ffffff;'
            : 'color: var(--text-muted);'}
        >
          Ready to Book ({readyQueue.length})
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={subTab === 'closing'}
          onclick={() => switchTab('closing')}
          class="rounded-md px-3 py-1 transition-colors"
          style={subTab === 'closing'
            ? 'background: var(--accent-strong); color: #ffffff;'
            : 'color: var(--text-muted);'}
        >
          End-of-Day Closing
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={subTab === 'events'}
          onclick={() => switchTab('events')}
          class="rounded-md px-3 py-1 transition-colors"
          style={subTab === 'events'
            ? 'background: var(--accent-strong); color: #ffffff;'
            : 'color: var(--text-muted);'}
        >
          Dispatch Log{events.length > 0 ? ` (${events.length})` : ''}
        </button>
      </div>

      {#if onOpenHelp}
        <button
          type="button"
          onclick={onOpenHelp}
          class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1.5 text-xs font-medium"
          style="border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);"
          title="Open Shipping & Carrier Dispatch User Guide"
        >
          <CircleHelp class="h-3.5 w-3.5" style="color: var(--accent);" />
          <span>Workflow Guide</span>
        </button>
      {/if}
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

  {#if subTab === 'book'}
    <!-- Focused 2-column Ready-to-Book Workbench -->
    <div class="grid min-h-0 flex-1 grid-cols-1 gap-4 lg:grid-cols-12">
      <!-- Left: Clickable Queue + Search -->
      <section class="okuri-surface flex min-h-0 flex-col rounded-xl lg:col-span-5">
        <div class="shrink-0 border-b p-3" style="border-color: var(--border-color);">
          <div class="relative">
            <Search class="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2" style="color: var(--text-muted);" />
            <input
              type="search"
              bind:value={shipmentQuery}
              oninput={onShipmentSearchInput}
              placeholder="Search any shipment # or recipient…"
              class="w-full pl-8 text-xs"
            />
          </div>
          {#if senderOptions.length > 1 || selectedSenders.length > 0}
            <div class="mt-2 flex flex-wrap items-center gap-1" role="group" aria-label="Filter by sender">
              <span class="mr-0.5 text-[10px] font-semibold uppercase tracking-wide" style="color: var(--text-muted);">
                Sender
              </span>
              <button
                type="button"
                aria-pressed={selectedSenders.length === 0}
                onclick={clearSenderFilter}
                class="inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[10.5px] font-semibold transition-colors"
                style={selectedSenders.length === 0
                  ? 'border-color: var(--accent-strong); background: var(--accent-strong); color: #ffffff;'
                  : 'border-color: var(--border-color); background: var(--bg-main); color: var(--text-muted);'}
              >
                All
              </button>
              {#each senderOptions as code (code)}
                <button
                  type="button"
                  aria-pressed={selectedSenders.includes(code)}
                  onclick={() => toggleSender(code)}
                  class="inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[10.5px] font-medium transition-colors"
                  style={selectedSenders.includes(code)
                    ? 'border-color: var(--accent-strong); background: var(--accent-strong); color: #ffffff;'
                    : 'border-color: var(--border-color); background: var(--bg-main); color: var(--text-main);'}
                  title={`Toggle sender ${formatCompany(code, companyNames)}`}
                >
                  {#if selectedSenders.includes(code)}
                    <Check class="h-2.5 w-2.5 shrink-0" />
                  {/if}
                  <span class="max-w-[140px] truncate">{formatCompany(code, companyNames)}</span>
                </button>
              {/each}
            </div>
          {/if}
          <div class="mt-1.5 flex items-center justify-between text-[11px]" style="color: var(--text-muted);">
            <span>
              {#if shipmentQuery.trim()}
                {searchingShipments ? 'Searching…' : `${displayedList.length} matching shipments`}
              {:else}
                {loadingQueue ? 'Loading queue…' : `${displayedList.length} shipments awaiting label / dispatch`}
              {/if}
            </span>
            {#if shipmentQuery.trim()}
              <button
                type="button"
                onclick={() => {
                  shipmentQuery = '';
                  searchResults = [];
                }}
                class="underline"
                style="color: var(--accent);"
              >
                Back to queue
              </button>
            {/if}
          </div>
        </div>

        <div class="min-h-0 flex-1 overflow-y-auto divide-y" style="border-color: var(--border-color);">
          {#if displayedList.length === 0 && !loadingQueue && !searchingShipments}
            <div class="p-6 text-center text-xs" style="color: var(--text-muted);">
              {#if shipmentQuery.trim()}
                No shipments matched "{shipmentQuery.trim()}"{selectedSenders.length > 0 ? ' for the selected sender(s)' : ''}.
              {:else if selectedSenders.length > 0}
                No open or unbooked shipments for the selected sender(s).
              {:else}
                No open or unbooked shipments in the dispatch queue.
              {/if}
            </div>
          {:else}
            {#each displayedList as c (c.id)}
              <button
                type="button"
                onclick={() => selectShipmentItem(c)}
                class="flex w-full flex-col gap-1 px-3.5 py-2.5 text-left text-xs transition-colors"
                style={selectedShipment?.id === c.id
                  ? 'background: var(--bg-hover); border-left: 3px solid var(--accent-strong);'
                  : 'border-left: 3px solid transparent;'}
              >
                <div class="flex items-center justify-between gap-2">
                  <div class="flex items-center gap-2">
                    <span class="font-mono font-bold tabular-nums">#{c.consignment_number}</span>
                    <StatusBadge
                      label={formatState(c.effective_state || c.state)}
                      tone={stateTone(c.effective_state || c.state)}
                    />
                  </div>
                  <span class="font-mono text-[10.5px] tabular-nums" style="color: var(--text-muted);">
                    {formatDate(c.consignment_date)}
                  </span>
                </div>
                <div class="flex items-center justify-between gap-2 text-[11px]" style="color: var(--text-muted);">
                  <span class="truncate">{c.recipient_name || 'No recipient recorded'}</span>
                  <span class="inline-flex shrink-0 items-center gap-1 font-mono text-[10px]">
                    {#if c.company}
                      <span class="opacity-75">{c.company}</span>
                      <span class="opacity-45">→</span>
                    {/if}
                    <CountryFlag country={c.destination_country} senderCompany={c.company} width={15} />
                    <span>{formatCountry(c.destination_country)}</span>
                  </span>
                </div>
              </button>
            {/each}
          {/if}
        </div>
      </section>

      <!-- Right: Selected Shipment Rate-Shop & Label Booking Workspace -->
      <section class="okuri-surface flex min-h-0 flex-col overflow-y-auto rounded-xl p-4 lg:col-span-7">
        {#if selectedShipment}
          <div class="space-y-4">
            <div class="flex flex-wrap items-start justify-between gap-3 border-b pb-3" style="border-color: var(--border-color);">
              <div class="space-y-1">
                <div class="flex items-center gap-2">
                  <h2 class="font-mono text-base font-bold">Shipment #{selectedShipment.consignment_number}</h2>
                  <StatusBadge
                    label={formatState(selectedShipment.effective_state || selectedShipment.state)}
                    tone={stateTone(selectedShipment.effective_state || selectedShipment.state)}
                  />
                </div>
                <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs" style="color: var(--text-muted);">
                  {#if selectedShipment.company}
                    <span>From <strong style="color: var(--text-main);">{formatCompany(selectedShipment.company, companyNames)}</strong></span>
                    <span>·</span>
                  {/if}
                  {#if selectedShipment.recipient_name}
                    <a
                      href={`/recipients/${encodeURIComponent(selectedShipment.recipient_id ? String(selectedShipment.recipient_id) : selectedShipment.recipient_name)}`}
                      onclick={(e) => {
                        if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate && selectedShipment) {
                          e.preventDefault();
                          onNavigate(
                            'customers',
                            selectedShipment.recipient_id ? String(selectedShipment.recipient_id) : selectedShipment.recipient_name
                          );
                        }
                      }}
                      class="font-medium underline-offset-2 hover:underline"
                      style="color: var(--accent);"
                    >
                      {selectedShipment.recipient_name}
                    </a>
                    <span>·</span>
                  {/if}
                  <span class="inline-flex items-center gap-1.5">
                    <CountryFlag
                      country={selectedShipment.destination_country}
                      senderCompany={selectedShipment.company}
                      width={16}
                    />
                    <span>{formatCountry(selectedShipment.destination_country)}</span>
                  </span>
                  <span>·</span>
                  <span class="font-mono tabular-nums">{formatDate(selectedShipment.consignment_date)}</span>
                </div>
              </div>
              <a
                href={`/shipments/${selectedShipment.id}`}
                onclick={(e) => {
                  if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate && selectedShipment) {
                    e.preventDefault();
                    onNavigate('consignments', String(selectedShipment.id));
                  }
                }}
                class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1.5 text-xs font-semibold"
                style="border-color: var(--border-color); background: var(--bg-card); color: var(--accent);"
              >
                <span>Open Shipment</span>
                <ExternalLink class="h-3 w-3" />
              </a>
            </div>

            {#if readOnly}
              <div
                class="flex items-center gap-2 rounded-lg border px-3 py-2 text-[11px]"
                style="border-color: var(--border-color); background: var(--bg-subtle); color: var(--text-muted);"
              >
                <Lock class="h-3.5 w-3.5 shrink-0" style="color: var(--accent);" />
                <span>Read-only preparation mode active — compare billable weights &amp; carrier options below; live booking is disabled.</span>
              </div>
            {/if}

            {#key selectedShipment.id}
              <ShipmentDispatchPanel
                consignmentId={selectedShipment.id}
                isFinalized={selectedIsFinalized}
                defaultExpanded={true}
                {readOnly}
                recipientName={selectedShipment.recipient_name}
                country={selectedShipment.destination_country}
                {onNavigate}
                onBooked={(jobId) => {
                  statusMsg = `Queued carrier booking (Job ${jobId}).`;
                  void loadReadyQueue();
                  void loadSecondary();
                }}
              />
            {/key}
          </div>
        {:else}
          <div class="flex flex-1 items-center justify-center p-8 text-center text-xs" style="color: var(--text-muted);">
            Select a shipment on the left to inspect billable weight, customs notes, and carrier booking options.
          </div>
        {/if}
      </section>
    </div>
  {:else if subTab === 'closing'}
    <!-- Secondary Tab: End-of-Day Daily Closing & Historical Archive -->
    <div class="space-y-4">
      <div class="okuri-surface flex flex-wrap items-end justify-between gap-4 rounded-xl p-4 text-xs">
        <div class="space-y-1">
          <div class="flex items-center gap-1.5 text-xs font-bold uppercase tracking-wide" style="color: var(--text-muted);">
            <CheckSquare class="h-3.5 w-3.5" style="color: var(--accent);" />
            <span>End-of-Day Daily Closing</span>
          </div>
          <p class="max-w-xl text-[11px]" style="color: var(--text-muted);">
            Run at carrier pickup to transmit staged parcels, generate the handover manifest, and mark the batch dispatched.
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-3">
          <select id="dc-carrier" aria-label="Closing Carrier" bind:value={closingCarrier} disabled={readOnly} class="text-xs">
            <option value="DHL">DHL Express</option>
            <option value="FEDEX">FedEx</option>
            <option value="UPS">UPS</option>
          </select>
          <label class="inline-flex items-center gap-1.5 text-[11px]" style="color: var(--text-muted);">
            <input type="checkbox" bind:checked={closingFull} disabled={readOnly} />
            <span>Full closing</span>
          </label>
          <button
            type="button"
            disabled={readOnly || closingBusy}
            onclick={() => void runDailyClosing()}
            title={readOnly ? 'Disabled while read-only mode is active' : 'Run carrier end-of-day closing'}
            class="rounded-md px-3.5 py-1.5 text-xs font-semibold text-white disabled:cursor-not-allowed disabled:opacity-50"
            style="background: var(--accent-strong);"
          >
            {closingBusy ? 'Submitting…' : `Run ${closingCarrier} Closing`}
          </button>
        </div>
      </div>

      <TblxTable
        payload={closingsTable}
        searchPlaceholder="Filter closing date, carrier, closing ID…"
        emptyMessage="No archived end-of-day closings recorded."
        {onNavigate}
      />
    </div>
  {:else}
    <!-- Secondary Tab: Live Outbound Dispatch Events -->
    <TblxTable
      payload={eventsTable}
      emptyMessage={readOnly
        ? 'No outbound jobs dispatched in this session (read-only mode active).'
        : 'No carrier dispatch events recorded in this session.'}
      {onNavigate}
    />
  {/if}
</div>
