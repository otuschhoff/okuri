<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, apiRequestWithMeta, type Consignment } from '../lib/api';
  import {
    formatCompany,
    formatCountry,
    formatDateTime,
    formatState,
    stateTone
  } from '../lib/labels';
  import { t } from '../lib/i18n.svelte';
  import { appendVisibilityParam, getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import CountryFlag from '../lib/components/CountryFlag.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    selectedId?: string;
    onSelectId?: (id?: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { selectedId, onSelectId, onNavigate }: Props = $props();

  interface CustomerOrderSummary {
    order_number: string;
    source: string;
    consignment_count: number;
    customer_id?: number;
    customer_name?: string;
    company_code: string;
    last_order_date: string;
  }

  const PAGE_SIZE = 100;

  let orders = $state<CustomerOrderSummary[]>([]);
  let totalOrders = $state<number | undefined>(undefined);
  let matchedOrders = $state<number | undefined>(undefined);
  let companyNames = $state<Record<string, string>>({});
  let query = $state('');
  let loading = $state(false);
  let loadingMore = $state(false);
  let hasMore = $state(false);
  let nextOffset = $state(0);
  let error = $state('');

  let selectedOrder = $state<CustomerOrderSummary | null>(null);
  let linkedConsignments = $state<Consignment[]>([]);
  let loadingLinks = $state(false);

  const SOURCE_LABELS: Record<string, string> = {
    customer_order: 'Customer PO',
    order_number: 'Order No.',
    reference: 'Reference',
    note: 'Extracted Note'
  };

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
        apiRequestWithMeta<CustomerOrderSummary[]>(`/api/customer-orders?${qs.toString()}`),
        reset
          ? apiRequest<Record<string, string>>(withVisibilityQuery('/api/companies')).catch(() => ({}))
          : Promise.resolve(companyNames)
      ]);
      const added = listResp.data ?? [];
      if (listResp.totalCount !== undefined) totalOrders = listResp.totalCount;
      if (listResp.filteredCount !== undefined) matchedOrders = listResp.filteredCount;
      if (reset) {
        orders = added;
      } else {
        const seen = new Set(orders.map((o) => o.order_number.toLowerCase()));
        const fresh = added.filter((o) => !seen.has(o.order_number.toLowerCase()));
        orders = [...orders, ...fresh];
      }
      if (reset) companyNames = names ?? {};
      nextOffset = offset + added.length;
      hasMore = added.length >= PAGE_SIZE;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load customer orders';
    } finally {
      loading = false;
      loadingMore = false;
    }
  }

  async function selectOrder(o: CustomerOrderSummary, updateURL = true): Promise<void> {
    selectedOrder = o;
    if (updateURL) onSelectId?.(o.order_number);
    linkedConsignments = [];
    loadingLinks = true;
    const qs = appendVisibilityParam(new URLSearchParams({ limit: '100' }));
    try {
      linkedConsignments =
        (await apiRequest<Consignment[]>(
          `/api/customer-orders/${encodeURIComponent(o.order_number)}/consignments?${qs.toString()}`
        )) ?? [];
    } catch {
      linkedConsignments = [];
    } finally {
      loadingLinks = false;
    }
  }

  $effect(() => {
    const target = selectedId?.trim();
    if (!target) {
      if (selectedOrder !== null) selectedOrder = null;
      return;
    }
    if (selectedOrder && selectedOrder.order_number.toLowerCase() === target.toLowerCase()) {
      return;
    }
    const local = orders.find((o) => o.order_number.toLowerCase() === target.toLowerCase());
    if (local) {
      void selectOrder(local, false);
    } else {
      void selectOrder(
        {
          order_number: target,
          source: '',
          consignment_count: 0,
          company_code: '',
          last_order_date: ''
        },
        false
      );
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
    title: t('customerOrders.title'),
    columns: [
      { key: 'order_number', header: t('customerOrders.col.po'), align: 'left', kind: 'text' },
      { key: 'customer', header: t('customers.col.company'), align: 'left', kind: 'text' },
      { key: 'company', header: t('products.col.company'), align: 'left', kind: 'text' },
      { key: 'source', header: 'Source', align: 'left', kind: 'text' },
      { key: 'consignments', header: t('products.col.consignments'), align: 'right', kind: 'number' },
      { key: 'date', header: 'Date', align: 'right', kind: 'date' }
    ],
    rows: orders.map((o) => [
      o.order_number,
      o.customer_name || '—',
      formatCompany(o.company_code, companyNames),
      SOURCE_LABELS[o.source] ?? (o.source || '—'),
      String(o.consignment_count),
      formatDateTime(o.last_order_date)
    ]),
    cellLinks: orders.map((o) => [
      o.order_number ? `/purchase-orders/${encodeURIComponent(o.order_number)}` : '',
      o.customer_name
        ? `/recipients/${encodeURIComponent(o.customer_id ? String(o.customer_id) : o.customer_name)}`
        : '',
      '',
      '',
      '',
      ''
    ]),
    stats: { totalRows: orders.length }
  });

  onMount(() => {
    void load(true);
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">{t('customerOrders.title')}</h1>
      <p class="text-xs" style="color: var(--text-muted);">{t('customerOrders.subtitle')}</p>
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
    searchPlaceholder={t('customerOrders.searchPlaceholder')}
    onSearch={(q) => {
      query = q;
      void load(true);
    }}
    emptyMessage={t('customerOrders.empty')}
    totalEstimate={totalOrders}
    filteredEstimate={query.trim() ? matchedOrders : undefined}
    hasMore={hasMore}
    loadingMore={loading || loadingMore}
    onLoadMore={() => void load(false)}
    onRowClick={(rowIdx) => {
      const o = orders[rowIdx];
      if (o) void selectOrder(o);
    }}
    onCellLinkClick={(_href, rowIdx, colKey) => {
      const o = orders[rowIdx];
      if (!o) return;
      if (colKey === 'order_number' && o.order_number) {
        void selectOrder(o);
      } else if (colKey === 'customer' && o.customer_name) {
        onNavigate?.('customers', o.customer_id ? String(o.customer_id) : o.customer_name);
      }
    }}
  />
</div>

<DetailPane
  title={selectedOrder ? `PO ${selectedOrder.order_number}` : t('customerOrders.title')}
  open={selectedOrder !== null}
  onClose={() => {
    selectedOrder = null;
    onSelectId?.(undefined);
  }}
>
  {#if selectedOrder}
    <div class="space-y-4 text-xs">
      <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="select-text font-mono text-sm font-bold">{selectedOrder.order_number}</div>
        <div class="mt-2 grid grid-cols-2 gap-2 text-[11px]" style="color: var(--text-muted);">
          {#if selectedOrder.customer_name}
            <div class="col-span-2">
              Recipient:
              <a
                href={`/recipients/${encodeURIComponent(selectedOrder.customer_id ? String(selectedOrder.customer_id) : selectedOrder.customer_name)}`}
                onclick={(e) => {
                  if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                    e.preventDefault();
                    onNavigate?.(
                      'customers',
                      selectedOrder?.customer_id ? String(selectedOrder.customer_id) : selectedOrder?.customer_name
                    );
                  }
                }}
                class="ml-1 select-text font-semibold underline-offset-2 hover:underline"
                style="color: var(--accent);"
              >
                {selectedOrder.customer_name}
              </a>
            </div>
          {/if}
          {#if selectedOrder.company_code}
            <div>Sender: <strong style="color: var(--text-main);">{formatCompany(selectedOrder.company_code, companyNames)}</strong></div>
          {/if}
          {#if selectedOrder.source}
            <div>Source: <strong style="color: var(--text-main);">{SOURCE_LABELS[selectedOrder.source] ?? selectedOrder.source}</strong></div>
          {/if}
        </div>
      </div>

      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">
          Linked Consignments ({loadingLinks ? '…' : linkedConsignments.length})
        </h3>
        {#if loadingLinks}
          <p style="color: var(--text-muted);">{t('app.loading')}</p>
        {:else if linkedConsignments.length === 0}
          <p style="color: var(--text-muted);">No linked consignments found.</p>
        {:else}
          <ul class="space-y-2">
            {#each linkedConsignments as c}
              <li class="flex items-center justify-between gap-2 rounded-md border p-2.5" style="border-color: var(--border-color); background: var(--bg-card);">
                <div class="min-w-0">
                  <div class="flex items-center gap-2">
                    <a
                      href={`/shipments/${c.id}`}
                      onclick={(e) => {
                        if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                          e.preventDefault();
                          onNavigate?.('consignments', String(c.id));
                        }
                      }}
                      class="select-text font-mono font-bold underline-offset-2 hover:underline"
                      style="color: var(--accent);"
                    >
                      #{c.consignment_number}
                    </a>
                    <StatusBadge label={formatState(c.effective_state || c.state)} tone={stateTone(c.effective_state || c.state)} />
                  </div>
                  <div class="mt-0.5 flex items-center gap-1.5 truncate text-[11px]" style="color: var(--text-muted);">
                    <span class="truncate">{formatDateTime(c.consignment_date)} · {formatCompany(c.company, companyNames)} ·</span>
                    <CountryFlag country={c.destination_country} senderCompany={c.company} width={14} />
                    <span class="shrink-0">{formatCountry(c.destination_country)}</span>
                  </div>
                </div>
                <a
                  href={`/api/consignments/${c.id}/pdf/delivery_note`}
                  target="_blank"
                  rel="noopener noreferrer"
                  class="shrink-0 rounded border px-2 py-1 text-[11px] font-semibold"
                  style="border-color: var(--border-color); background: var(--bg-main);"
                >
                  PDF
                </a>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>
