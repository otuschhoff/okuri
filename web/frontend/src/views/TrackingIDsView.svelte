<script lang="ts">
  import { onMount } from 'svelte';
  import { AlertTriangle, ExternalLink, RefreshCw } from '@lucide/svelte';
  import { apiRequest, apiRequestWithMeta } from '../lib/api';
  import { formatCompany, formatCountry, formatDateTime, stripDateTimePrefix } from '../lib/labels';
  import CountryFlag from '../lib/components/CountryFlag.svelte';
  import { t } from '../lib/i18n.svelte';
  import { appendVisibilityParam, getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import ShipmentContextSection from '../lib/components/ShipmentContextSection.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import CarrierBadge from '../lib/components/CarrierBadge.svelte';
  import FileTypeIcon from '../lib/components/FileTypeIcon.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    selectedId?: string;
    onSelectId?: (id?: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { selectedId, onSelectId, onNavigate }: Props = $props();

  interface TrackingSummary {
    tracking_id: string;
    carrier_guess: string;
    source: string;
    nve?: string;
    consignment_id: number;
    consignment_number: number;
    company_code: string;
    destination_country: string;
    customer_id?: number;
    customer_name?: string;
    agent?: string;
    logged_at: string;
    carrier_order?: string;
    latest_status?: string;
    event_count?: number;
  }

  const PAGE_SIZE = 100;

  let items = $state<TrackingSummary[]>([]);
  let totalItems = $state<number | undefined>(undefined);
  let matchedItems = $state<number | undefined>(undefined);
  let companyNames = $state<Record<string, string>>({});
  let query = $state('');
  let loading = $state(false);
  let loadingMore = $state(false);
  let hasMore = $state(false);
  let nextOffset = $state(0);
  let error = $state('');

  interface TrackingEventRow {
    id: number;
    tracking_id: string;
    carrier: string;
    event_time: string;
    status_code: string;
    description: string;
    location: string;
    source: string;
    fetched_at: string;
  }

  interface VoucherBlob {
    id: number;
    sha256: string;
    entity_type: string;
    entity_id: string;
    doc_type: string;
    file_name: string;
    display_name?: string;
    doc_label?: string;
    carrier?: string;
    event_time?: string;
    size_bytes: number;
    created_at: string;
  }

  let selected = $state<TrackingSummary | null>(null);
  let carrierEvents = $state<TrackingEventRow[]>([]);
  let archivedBlobs = $state<VoucherBlob[]>([]);
  let carrierConfigured = $state(false);
  let loadingEvents = $state(false);
  let syncingEvents = $state(false);
  let syncNotice = $state('');

  async function loadCarrierEvents(trackingId: string): Promise<void> {
    loadingEvents = true;
    syncNotice = '';
    carrierEvents = [];
    archivedBlobs = [];
    try {
      const [resp, blobs] = await Promise.all([
        apiRequest<{
          carrier_configured: boolean;
          events: TrackingEventRow[];
        }>(`/api/tracking-ids/${encodeURIComponent(trackingId)}/events`),
        apiRequest<VoucherBlob[]>(
          `/api/archive/blobs?entity_type=tracking&entity_id=${encodeURIComponent(trackingId)}`
        ).catch(() => [])
      ]);
      carrierConfigured = Boolean(resp.carrier_configured);
      carrierEvents = resp.events ?? [];
      archivedBlobs = blobs ?? [];
    } catch {
      carrierEvents = [];
      archivedBlobs = [];
      carrierConfigured = false;
    } finally {
      loadingEvents = false;
    }
  }

  async function syncFromCarrier(trackingId: string, carrier: string): Promise<void> {
    syncingEvents = true;
    syncNotice = '';
    try {
      const qs = carrier ? `?carrier=${encodeURIComponent(carrier)}` : '';
      const resp = await apiRequest<{ inserted: number; events: TrackingEventRow[] }>(
        `/api/tracking-ids/${encodeURIComponent(trackingId)}/sync${qs}`,
        { method: 'POST' }
      );
      carrierEvents = resp.events ?? [];
      syncNotice = `Synced ${carrierEvents.length} events (${resp.inserted} new) into okuri.db.`;
    } catch (e) {
      syncNotice = e instanceof Error ? e.message : 'Carrier sync failed';
    } finally {
      syncingEvents = false;
    }
  }

  $effect(() => {
    const tid = selected?.tracking_id;
    if (!tid) {
      carrierEvents = [];
      syncNotice = '';
      return;
    }
    void loadCarrierEvents(tid);
  });

  function trackingDotColor(code: string, desc: string): string {
    const c = (code || '').trim().toUpperCase();
    const d = (desc || '').toLowerCase();
    if (c === 'DL' || c === 'OK' || d.includes('delivered')) return '#22c55e';
    if (c === 'DE' || c === 'SE' || c === 'EX' || d.includes('exception') || d.includes('delay')) return '#ef4444';
    if (c === 'OD' || c === 'WC' || c === 'CC' || c === 'CR') return '#f59e0b';
    return 'var(--accent)';
  }

  function externalTrackingUrl(carrier: string, id: string): string {
    const enc = encodeURIComponent(id);
    if (carrier === 'DHL') return `https://www.dhl.com/en/express/tracking.html?AWB=${enc}`;
    if (carrier === 'FedEx') return `https://www.fedex.com/fedextrack/?trknbr=${enc}`;
    if (carrier === 'UPS') return `https://www.ups.com/track?tracknum=${enc}`;
    return '';
  }

  async function load(reset = true): Promise<void> {
    if (!reset && (loading || loadingMore || !hasMore)) return;
    if (reset) {
      loading = true;
      nextOffset = 0;
      hasMore = false;
    } else {
      loadingMore = true;
    }
    error = '';
    const offset = reset ? 0 : nextOffset;
    const qs = appendVisibilityParam(
      new URLSearchParams({ limit: String(PAGE_SIZE), offset: String(offset) })
    );
    if (query.trim()) qs.set('q', query.trim());

    try {
      const [listResp, names] = await Promise.all([
        apiRequestWithMeta<TrackingSummary[]>(`/api/tracking-ids?${qs.toString()}`),
        reset
          ? apiRequest<Record<string, string>>(withVisibilityQuery('/api/companies')).catch(() => ({}))
          : Promise.resolve(companyNames)
      ]);
      const added = listResp.data ?? [];
      if (listResp.totalCount !== undefined) totalItems = listResp.totalCount;
      if (listResp.filteredCount !== undefined) matchedItems = listResp.filteredCount;
      if (reset) {
        items = added;
      } else {
        const seen = new Set(items.map((x) => `${x.tracking_id}|${x.consignment_id}`));
        const fresh = added.filter((x) => !seen.has(`${x.tracking_id}|${x.consignment_id}`));
        items = [...items, ...fresh];
      }
      if (reset) companyNames = names ?? {};
      nextOffset = offset + added.length;
      hasMore = added.length >= PAGE_SIZE;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load tracking IDs';
    } finally {
      loading = false;
      loadingMore = false;
    }
  }

  $effect(() => {
    const target = selectedId?.trim();
    if (!target) {
      if (selected !== null) selected = null;
      return;
    }
    if (selected && selected.tracking_id.toLowerCase() === target.toLowerCase()) return;
    const local = items.find((x) => x.tracking_id.toLowerCase() === target.toLowerCase());
    if (local) {
      selected = local;
    } else {
      const qs = appendVisibilityParam(new URLSearchParams({ q: target, limit: '5' }));
      void apiRequest<TrackingSummary[]>(`/api/tracking-ids?${qs.toString()}`)
        .then((res) => {
          const hit = res?.find((x) => x.tracking_id.toLowerCase() === target.toLowerCase()) ?? res?.[0];
          if (hit) selected = hit;
        })
        .catch(() => {});
    }
  });

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      void load(true);
    }
    lastIncludeHidden = cur;
  });

  const tablePayload = $derived<GUITablePayload>({
    version: 1,
    title: t('trackingIds.title'),
    columns: [
      { key: 'tracking_id', header: t('trackingIds.col.tracking'), align: 'left', kind: 'text' },
      { key: 'carrier', header: 'Carrier', align: 'left', kind: 'carrier' },
      { key: 'latest_status', header: 'Latest Milestone', align: 'left', kind: 'text' },
      { key: 'events', header: 'Events', align: 'right', kind: 'number' },
      { key: 'consignment', header: 'Shipment', align: 'right', kind: 'number' },
      { key: 'customer', header: t('customers.col.company'), align: 'left', kind: 'text' },
      { key: 'destination', header: t('customers.col.country'), align: 'left', kind: 'text' },
      { key: 'logged_at', header: 'Date', align: 'right', kind: 'date' }
    ],
    rows: items.map((x) => [
      x.tracking_id,
      x.carrier_guess || '—',
      x.latest_status || '—',
      x.event_count ? String(x.event_count) : '—',
      x.consignment_number ? `#${x.consignment_number}` : String(x.consignment_id),
      x.customer_name || '—',
      formatCountry(x.destination_country),
      formatDateTime(x.logged_at)
    ]),
    cellLinks: items.map((x) => [
      x.tracking_id ? `/tracking-ids/${encodeURIComponent(x.tracking_id)}` : '',
      '',
      '',
      '',
      x.consignment_id ? `/shipments/${x.consignment_id}` : '',
      x.customer_name
        ? `/recipients/${encodeURIComponent(x.customer_id ? String(x.customer_id) : x.customer_name)}`
        : '',
      '',
      ''
    ]),
    stats: { totalRows: items.length }
  });

  interface TrackingException {
    tracking_id: string;
    carrier: string;
    consignment_id: number;
    consignment_number: number;
    recipient_name?: string;
    destination_country?: string;
    category: string;
    severity: string;
    days_since_last_scan: number;
    detail: string;
  }

  let exceptions = $state<TrackingException[]>([]);
  let showExceptionsOnly = $state(false);

  async function loadExceptions(): Promise<void> {
    try {
      const resp = await apiRequest<{ items: TrackingException[] }>(
        withVisibilityQuery('/api/tracking-ids/exceptions?limit=50')
      );
      exceptions = resp?.items ?? [];
    } catch {
      exceptions = [];
    }
  }

  onMount(() => {
    void load(true);
    void loadExceptions();
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">{t('trackingIds.title')}</h1>
      <p class="text-xs" style="color: var(--text-muted);">{t('trackingIds.subtitle')}</p>
    </div>
    <button
      type="button"
      onclick={() => (showExceptionsOnly = !showExceptionsOnly)}
      class="inline-flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-semibold transition-colors"
      style={showExceptionsOnly
        ? 'border-color: var(--status-warn-fg); background: var(--status-warn-bg); color: var(--status-warn-fg);'
        : exceptions.length > 0
          ? 'border-color: var(--status-warn-fg); background: var(--bg-card); color: var(--status-warn-fg);'
          : 'border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);'}
    >
      <AlertTriangle class="h-3.5 w-3.5" />
      <span>Exceptions ({exceptions.length})</span>
    </button>
  </div>

  {#if showExceptionsOnly}
    <div class="shrink-0 rounded-xl border p-3 text-xs" style="border-color: var(--status-warn-fg); background: var(--bg-card);">
      {#if exceptions.length === 0}
        <p style="color: var(--text-muted);">No active carrier exceptions or stalled shipments detected.</p>
      {:else}
        <div class="overflow-x-auto">
          <table class="w-full border-collapse text-[11px]">
            <tbody class="divide-y" style="border-color: var(--border-color);">
              {#each exceptions as ex (ex.tracking_id)}
                <tr style="border-color: var(--border-color);">
                  <td class="whitespace-nowrap py-1.5 pr-2">
                    <StatusBadge
                      label={ex.category === 'customs_hold'
                        ? 'Customs Hold'
                        : ex.category === 'returned'
                          ? 'Returned'
                          : ex.category === 'stalled'
                            ? `Stalled (${ex.days_since_last_scan}d)`
                            : 'Exception'}
                      tone={ex.severity === 'critical' ? 'err' : 'warn'}
                    />
                  </td>
                  <td class="whitespace-nowrap px-2 py-1.5">
                    <CarrierBadge carrier={ex.carrier} compact />
                  </td>
                  <td class="whitespace-nowrap px-2 py-1.5 font-mono font-semibold">
                    <button
                      type="button"
                      onclick={() => {
                        onSelectId?.(ex.tracking_id);
                        const match = items.find((i) => i.tracking_id.toLowerCase() === ex.tracking_id.toLowerCase());
                        if (match) selected = match;
                      }}
                      class="underline-offset-2 hover:underline"
                      style="color: var(--accent);"
                    >
                      {ex.tracking_id}
                    </button>
                  </td>
                  <td class="whitespace-nowrap px-2 py-1.5 font-mono">
                    {#if ex.consignment_id}
                      <a
                        href={`/shipments/${ex.consignment_id}`}
                        onclick={(e) => {
                          if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate) {
                            e.preventDefault();
                            onNavigate('consignments', String(ex.consignment_id));
                          }
                        }}
                        class="underline-offset-2 hover:underline"
                        style="color: var(--accent);"
                      >
                        #{ex.consignment_number}
                      </a>
                    {:else}
                      —
                    {/if}
                  </td>
                  <td class="w-full max-w-0 truncate px-2 py-1.5" style="color: var(--text-muted);" title={ex.detail}>
                    {ex.detail}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </div>
  {/if}

  {#if error}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <TblxTable
    payload={tablePayload}
    searchValue={query}
    searchPlaceholder={t('trackingIds.searchPlaceholder')}
    onSearch={(q) => {
      query = q;
      void load(true);
    }}
    emptyMessage={t('trackingIds.empty')}
    totalEstimate={totalItems}
    filteredEstimate={query.trim() ? matchedItems : undefined}
    hasMore={hasMore}
    loadingMore={loading || loadingMore}
    onLoadMore={() => void load(false)}
    onRowClick={(rowIdx) => {
      const hit = items[rowIdx];
      if (hit) {
        selected = hit;
        onSelectId?.(hit.tracking_id);
      }
    }}
    {onNavigate}
  />
</div>

<DetailPane
  title={selected ? selected.tracking_id : t('trackingIds.title')}
  open={selected !== null}
  onClose={() => {
    selected = null;
    onSelectId?.(undefined);
  }}
>
  {#if selected}
    <div class="space-y-4 text-xs">
      <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="flex items-center justify-between gap-2">
          <div class="select-text font-mono text-sm font-bold">{selected.tracking_id}</div>
          {#if selected.carrier_guess}
            <CarrierBadge carrier={selected.carrier_guess} />
          {/if}
        </div>
        <div class="mt-1 text-[11px]" style="color: var(--text-muted);">
          {formatDateTime(selected.logged_at)} · {formatCompany(selected.company_code, companyNames)}
        </div>
        {#if externalTrackingUrl(selected.carrier_guess, selected.tracking_id)}
          <div class="mt-2.5">
            <a
              href={externalTrackingUrl(selected.carrier_guess, selected.tracking_id)}
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex items-center gap-1 rounded border px-2.5 py-1 text-[11px] font-semibold transition-opacity hover:opacity-85"
              style="border-color: var(--border-color); background: var(--bg-main);"
            >
              Track on {selected.carrier_guess}
              <ExternalLink class="h-3 w-3 opacity-70" />
            </a>
          </div>
        {/if}
      </div>

      <dl class="space-y-2 rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="flex items-center justify-between gap-2">
          <dt style="color: var(--text-muted);">Shipment</dt>
          <dd>
            <a
              href={`/shipments/${selected.consignment_id}`}
              onclick={(e) => {
                if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                  e.preventDefault();
                  onNavigate?.('consignments', String(selected?.consignment_id));
                }
              }}
              class="select-text font-mono font-bold underline-offset-2 hover:underline"
              style="color: var(--accent);"
            >
              #{selected.consignment_number || selected.consignment_id}
            </a>
          </dd>
        </div>
        {#if selected.customer_name}
          <div class="flex items-center justify-between gap-2">
            <dt style="color: var(--text-muted);">Recipient</dt>
            <dd>
              <a
                href={`/recipients/${encodeURIComponent(selected.customer_id ? String(selected.customer_id) : selected.customer_name)}`}
                onclick={(e) => {
                  if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                    e.preventDefault();
                    onNavigate?.(
                      'customers',
                      selected?.customer_id ? String(selected.customer_id) : selected?.customer_name
                    );
                  }
                }}
                class="select-text font-semibold underline-offset-2 hover:underline"
                style="color: var(--accent);"
              >
                {selected.customer_name}
              </a>
            </dd>
          </div>
        {/if}
        <div class="flex items-center justify-between gap-2">
          <dt style="color: var(--text-muted);">Destination</dt>
          <dd class="inline-flex items-center gap-1.5 font-semibold">
            <CountryFlag country={selected.destination_country} senderCompany={selected.company_code} width={16} />
            <span>{formatCountry(selected.destination_country)}</span>
          </dd>
        </div>
        {#if selected.carrier_order}
          <div class="flex items-center justify-between gap-2">
            <dt style="color: var(--text-muted);">Carrier Order</dt>
            <dd>
              <a
                href={`/carrier-orders/${encodeURIComponent(selected.carrier_order)}`}
                onclick={(e) => {
                  if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                    e.preventDefault();
                    onNavigate?.('carrier-orders', selected?.carrier_order);
                  }
                }}
                class="select-text font-mono font-bold underline-offset-2 hover:underline"
                style="color: var(--accent);"
              >
                {selected.carrier_order}
              </a>
            </dd>
          </div>
        {/if}
        {#if selected.agent}
          <div class="flex items-center justify-between gap-2">
            <dt style="color: var(--text-muted);">Agent</dt>
            <dd>
              <a
                href={`/agents/${encodeURIComponent(selected.agent)}`}
                onclick={(e) => {
                  if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                    e.preventDefault();
                    onNavigate?.('agents', selected?.agent);
                  }
                }}
                class="select-text font-semibold underline-offset-2 hover:underline"
                style="color: var(--accent);"
              >
                {selected.agent}
              </a>
            </dd>
          </div>
        {/if}
      </dl>

      {#if selected.consignment_id > 0}
        <ShipmentContextSection
          consignmentId={selected.consignment_id}
          destinationCountry={selected.destination_country}
          {onNavigate}
        />
      {/if}

      {#if archivedBlobs.length > 0}
        <div>
          <h3 class="mb-1.5 text-xs font-bold uppercase" style="color: var(--text-muted);">
            Carrier Documents ({archivedBlobs.length})
          </h3>
          <div
            class="overflow-x-auto rounded-lg border"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            <table class="w-full border-collapse text-[11px]">
              <tbody class="divide-y" style="border-color: var(--border-color);">
                {#each archivedBlobs as b}
                  <tr
                    class="transition-colors hover:opacity-85"
                    style="border-color: var(--border-color);"
                    title={`${b.display_name || b.file_name} · sha256:${b.sha256} · Original: ${b.file_name}`}
                  >
                    <td class="w-full max-w-0 py-1.5 pl-2.5 pr-2">
                      <a
                        href={`/api/archive/blobs/${b.id}/download`}
                        target="_blank"
                        rel="noopener noreferrer"
                        class="flex min-w-0 items-center gap-2 font-medium"
                        style="color: inherit; text-decoration: none;"
                      >
                        <FileTypeIcon filename={b.display_name || b.file_name} size={18} />
                        <span class="truncate">
                          {stripDateTimePrefix(b.display_name || b.file_name)}
                        </span>
                      </a>
                    </td>
                    <td
                      class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-[10px] tabular-nums"
                      style="color: var(--text-muted);"
                    >
                      {(b.size_bytes / 1024).toFixed(1)} KB
                    </td>
                    <td
                      class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-[10px] tabular-nums"
                      style="color: var(--text-muted);"
                    >
                      {b.event_time ? formatDateTime(b.event_time) : '—'}
                    </td>
                    <td class="whitespace-nowrap py-1.5 pl-1 pr-2.5 text-right">
                      <a
                        href={`/api/archive/blobs/${b.id}/download`}
                        target="_blank"
                        rel="noopener noreferrer"
                        aria-label={`Open ${b.display_name || b.file_name}`}
                        style="color: var(--text-muted);"
                      >
                        <ExternalLink class="inline h-3 w-3 opacity-65" />
                      </a>
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        </div>
      {/if}

      <div>
        <div class="mb-2 flex items-center justify-between gap-2">
          <h3 class="text-xs font-bold uppercase" style="color: var(--text-muted);">
            Carrier Tracking Events ({loadingEvents ? '…' : carrierEvents.length})
          </h3>
          <button
            type="button"
            disabled={syncingEvents || !carrierConfigured}
            onclick={() => selected && void syncFromCarrier(selected.tracking_id, selected.carrier_guess)}
            title={carrierConfigured
              ? `Fetch latest ${selected.carrier_guess || 'carrier'} events into okuri.db`
              : `Configure carrier_bridge.providers.${(selected.carrier_guess || 'dhl').toLowerCase()} API credentials to enable native carrier event import`}
            class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-semibold disabled:opacity-50"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            <RefreshCw class="h-3 w-3 {syncingEvents ? 'animate-spin' : ''}" />
            {syncingEvents ? 'Syncing…' : 'Sync from Carrier'}
          </button>
        </div>
        {#if syncNotice}
          <div class="mb-2 rounded px-2.5 py-1.5 text-[11px]" style="background: var(--bg-card); color: var(--text-muted);">
            {syncNotice}
          </div>
        {/if}
        {#if loadingEvents}
          <p style="color: var(--text-muted);">{t('app.loading')}</p>
        {:else if carrierEvents.length === 0}
          <p class="text-[11px]" style="color: var(--text-muted);">
            {#if carrierConfigured}
              No carrier milestones imported yet — click <strong>Sync from Carrier</strong> to fetch and store them in okuri.db.
            {:else}
              No carrier milestones stored yet. Add <code>carrier_bridge.providers.{(selected.carrier_guess || 'dhl').toLowerCase()}</code> API credentials in config to import live carrier events into okuri.db.
            {/if}
          </p>
        {:else}
          <ul
            class="divide-y overflow-hidden rounded-lg border"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            {#each carrierEvents as ev}
              <li
                class="flex items-center justify-between gap-2 px-2.5 py-1.5"
                style="border-color: var(--border-color);"
                title={[
                  ev.description || 'Milestone',
                  ev.status_code ? `Carrier code: ${ev.status_code}` : '',
                  ev.location,
                  formatDateTime(ev.event_time)
                ]
                  .filter(Boolean)
                  .join(' · ')}
              >
                <span class="flex min-w-0 items-center gap-1.5">
                  <span
                    class="h-1.5 w-1.5 shrink-0 rounded-full"
                    style={`background: ${trackingDotColor(ev.status_code, ev.description)};`}
                  ></span>
                  <span class="select-text truncate text-[11px] font-medium">
                    {ev.description || ev.status_code || 'Milestone'}
                  </span>
                  {#if ev.location}
                    <span class="hidden shrink-0 truncate text-[10px] sm:inline" style="color: var(--text-muted);">
                      · {ev.location}
                    </span>
                  {/if}
                </span>
                <span
                  class="shrink-0 whitespace-nowrap font-mono text-[10px]"
                  style="color: var(--text-muted);"
                >
                  {formatDateTime(ev.event_time)}
                </span>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>
