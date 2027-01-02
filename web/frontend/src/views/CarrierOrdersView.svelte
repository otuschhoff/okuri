<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, apiRequestWithMeta } from '../lib/api';
  import { formatCompany, formatCountry, formatDateTime } from '../lib/labels';
  import CountryFlag from '../lib/components/CountryFlag.svelte';
  import { t } from '../lib/i18n.svelte';
  import { appendVisibilityParam, getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import ShipmentContextSection from '../lib/components/ShipmentContextSection.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    selectedId?: string;
    onSelectId?: (id?: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { selectedId, onSelectId, onNavigate }: Props = $props();

  interface CarrierOrderSummary {
    order_code: string;
    consignment_id: number;
    consignment_number: number;
    company_code: string;
    destination_country: string;
    customer_id?: number;
    customer_name?: string;
    agent: string;
    booked_at: string;
    tracking_id?: string;
  }

  const PAGE_SIZE = 100;

  let items = $state<CarrierOrderSummary[]>([]);
  let totalItems = $state<number | undefined>(undefined);
  let matchedItems = $state<number | undefined>(undefined);
  let companyNames = $state<Record<string, string>>({});
  let query = $state('');
  let loading = $state(false);
  let loadingMore = $state(false);
  let hasMore = $state(false);
  let nextOffset = $state(0);
  let error = $state('');

  let selected = $state<CarrierOrderSummary | null>(null);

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
        apiRequestWithMeta<CarrierOrderSummary[]>(`/api/carrier-orders?${qs.toString()}`),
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
        const seen = new Set(items.map((x) => `${x.order_code}|${x.consignment_id}`));
        const fresh = added.filter((x) => !seen.has(`${x.order_code}|${x.consignment_id}`));
        items = [...items, ...fresh];
      }
      if (reset) companyNames = names ?? {};
      nextOffset = offset + added.length;
      hasMore = added.length >= PAGE_SIZE;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load carrier orders';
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
    if (selected && selected.order_code.toLowerCase() === target.toLowerCase()) return;
    const local = items.find((x) => x.order_code.toLowerCase() === target.toLowerCase());
    if (local) {
      selected = local;
    } else {
      const qs = appendVisibilityParam(new URLSearchParams({ q: target, limit: '5' }));
      void apiRequest<CarrierOrderSummary[]>(`/api/carrier-orders?${qs.toString()}`)
        .then((res) => {
          const hit = res?.find((x) => x.order_code.toLowerCase() === target.toLowerCase()) ?? res?.[0];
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
    title: t('carrierOrders.title'),
    columns: [
      { key: 'order_code', header: t('carrierOrders.col.order'), align: 'left', kind: 'text' },
      { key: 'consignment', header: 'Shipment', align: 'right', kind: 'number' },
      { key: 'customer', header: t('customers.col.company'), align: 'left', kind: 'text' },
      { key: 'destination', header: t('customers.col.country'), align: 'left', kind: 'text' },
      { key: 'tracking', header: t('trackingIds.col.tracking'), align: 'left', kind: 'text' },
      { key: 'agent', header: t('agents.col.agent'), align: 'left', kind: 'text' },
      { key: 'booked_at', header: 'Booked', align: 'right', kind: 'date' }
    ],
    rows: items.map((x) => [
      x.order_code,
      x.consignment_number ? `#${x.consignment_number}` : String(x.consignment_id),
      x.customer_name || '—',
      formatCountry(x.destination_country),
      x.tracking_id || '—',
      x.agent || '—',
      formatDateTime(x.booked_at)
    ]),
    cellLinks: items.map((x) => [
      x.order_code ? `/carrier-orders/${encodeURIComponent(x.order_code)}` : '',
      x.consignment_id ? `/shipments/${x.consignment_id}` : '',
      x.customer_name
        ? `/recipients/${encodeURIComponent(x.customer_id ? String(x.customer_id) : x.customer_name)}`
        : '',
      '',
      x.tracking_id ? `/tracking-ids/${encodeURIComponent(x.tracking_id)}` : '',
      x.agent ? `/agents/${encodeURIComponent(x.agent)}` : '',
      ''
    ]),
    stats: { totalRows: items.length }
  });

  onMount(() => {
    void load(true);
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">{t('carrierOrders.title')}</h1>
      <p class="text-xs" style="color: var(--text-muted);">{t('carrierOrders.subtitle')}</p>
    </div>
  </div>

  {#if error}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <TblxTable
    payload={tablePayload}
    searchValue={query}
    searchPlaceholder={t('carrierOrders.searchPlaceholder')}
    onSearch={(q) => {
      query = q;
      void load(true);
    }}
    emptyMessage={t('carrierOrders.empty')}
    totalEstimate={totalItems}
    filteredEstimate={query.trim() ? matchedItems : undefined}
    hasMore={hasMore}
    loadingMore={loading || loadingMore}
    onLoadMore={() => void load(false)}
    onRowClick={(rowIdx) => {
      const hit = items[rowIdx];
      if (hit) {
        selected = hit;
        onSelectId?.(hit.order_code);
      }
    }}
    {onNavigate}
  />
</div>

<DetailPane
  title={selected ? selected.order_code : t('carrierOrders.title')}
  open={selected !== null}
  onClose={() => {
    selected = null;
    onSelectId?.(undefined);
  }}
>
  {#if selected}
    <div class="space-y-4 text-xs">
      <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="select-text font-mono text-sm font-bold">{selected.order_code}</div>
        <div class="mt-1 text-[11px]" style="color: var(--text-muted);">
          Booked {formatDateTime(selected.booked_at)} · {formatCompany(selected.company_code, companyNames)}
        </div>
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
        {#if selected.tracking_id}
          <div class="flex items-center justify-between gap-2">
            <dt style="color: var(--text-muted);">Tracking ID</dt>
            <dd>
              <a
                href={`/tracking-ids/${encodeURIComponent(selected.tracking_id)}`}
                onclick={(e) => {
                  if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                    e.preventDefault();
                    onNavigate?.('tracking-ids', selected?.tracking_id);
                  }
                }}
                class="select-text font-mono font-bold underline-offset-2 hover:underline"
                style="color: var(--accent);"
              >
                {selected.tracking_id}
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
    </div>
  {/if}
</DetailPane>
