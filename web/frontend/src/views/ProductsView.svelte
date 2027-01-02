<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, apiRequestWithMeta, type Consignment } from '../lib/api';
  import {
    formatCompany,
    formatCountry,
    formatDate,
    formatNumber,
    formatState,
    formatUnit,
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

  interface ProductSummary {
    id: number;
    part_code: string;
    company_code: string;
    description: string;
    unit: string;
    weight: string;
    commodity_code: string;
    consignment_count: number;
  }

  const PAGE_SIZE = 100;

  let products = $state<ProductSummary[]>([]);
  let totalProducts = $state<number | undefined>(undefined);
  let matchedProducts = $state<number | undefined>(undefined);
  let companyNames = $state<Record<string, string>>({});
  let query = $state('');
  let selectedCompany = $state('');
  let referencedOnly = $state(true);
  let loading = $state(false);
  let loadingMore = $state(false);
  let hasMore = $state(false);
  let nextOffset = $state(0);
  let error = $state('');

  let selectedProduct = $state<ProductSummary | null>(null);
  let productConsignments = $state<Consignment[]>([]);
  let loadingConsignments = $state(false);

  let debounceTimer: ReturnType<typeof setTimeout> | null = null;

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
      new URLSearchParams({
        limit: String(PAGE_SIZE),
        offset: String(offset)
      })
    );
    if (query.trim()) qs.set('q', query.trim());
    if (selectedCompany) qs.set('company', selectedCompany);
    if (referencedOnly) qs.set('referenced_only', '1');

    try {
      const [listResp, names] = await Promise.all([
        apiRequestWithMeta<ProductSummary[]>(`/api/products?${qs.toString()}`),
        reset ? apiRequest<Record<string, string>>(withVisibilityQuery('/api/companies')).catch(() => ({})) : Promise.resolve(companyNames)
      ]);
      const added = listResp.data ?? [];
      if (listResp.totalCount !== undefined) totalProducts = listResp.totalCount;
      if (listResp.filteredCount !== undefined) matchedProducts = listResp.filteredCount;
      if (reset) {
        products = added;
      } else {
        const seen = new Set(products.map((p) => p.id));
        const fresh = added.filter((p) => !seen.has(p.id));
        products = [...products, ...fresh];
      }
      if (reset) companyNames = names ?? {};
      nextOffset = offset + added.length;
      hasMore = added.length >= PAGE_SIZE;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load products';
    } finally {
      loading = false;
      loadingMore = false;
    }
  }

  async function selectProduct(p: ProductSummary, updateURL = true): Promise<void> {
    selectedProduct = p;
    if (updateURL) onSelectId?.(p.part_code);
    productConsignments = [];
    loadingConsignments = true;
    const qs = appendVisibilityParam(new URLSearchParams({ limit: '100' }));
    try {
      productConsignments =
        (await apiRequest<Consignment[]>(
          `/api/products/${encodeURIComponent(p.part_code)}/consignments?${qs.toString()}`
        )) ?? [];
    } catch {
      productConsignments = [];
    } finally {
      loadingConsignments = false;
    }
  }

  async function selectProductByCode(code: string): Promise<void> {
    const lower = code.toLowerCase();
    const local = products.find((p) => p.part_code.toLowerCase() === lower);
    if (local) {
      await selectProduct(local, false);
      return;
    }
    try {
      const fetched = await apiRequest<ProductSummary>(`/api/products/${encodeURIComponent(code)}`);
      if (fetched) {
        await selectProduct(fetched, false);
      }
    } catch {
      // Ignore missing deep-link code.
    }
  }

  $effect(() => {
    const target = selectedId?.trim();
    if (!target) {
      if (selectedProduct !== null) selectedProduct = null;
      return;
    }
    if (selectedProduct && selectedProduct.part_code.toLowerCase() === target.toLowerCase()) {
      return;
    }
    void selectProductByCode(target);
  });

  function onSearchInput(): void {
    if (debounceTimer) clearTimeout(debounceTimer);
    debounceTimer = setTimeout(() => {
      void load(true);
    }, 250);
  }

  const productTable = $derived<GUITablePayload>({
    version: 1,
    title: t('products.title'),
    columns: [
      { key: 'part_code', header: t('products.col.code'), align: 'left', kind: 'text' },
      { key: 'description', header: t('products.col.description'), align: 'left', kind: 'text' },
      { key: 'company', header: t('products.col.company'), align: 'left', kind: 'text' },
      { key: 'commodity_code', header: t('products.col.hsCode'), align: 'left', kind: 'text' },
      { key: 'weight', header: t('products.col.weight'), align: 'right', kind: 'number' },
      { key: 'unit', header: t('products.col.unit'), align: 'left', kind: 'text' },
      { key: 'consignments', header: t('products.col.consignments'), align: 'right', kind: 'number' }
    ],
    rows: products.map((p) => {
      const wNum = Number.parseFloat((p.weight ?? '').trim());
      return [
        p.part_code,
        p.description || '—',
        formatCompany(p.company_code, companyNames),
        p.commodity_code || '—',
        Number.isFinite(wNum) && wNum > 0 ? formatNumber(wNum, 4) : '—',
        formatUnit(p.unit) || '—',
        String(p.consignment_count)
      ];
    }),
    cellLinks: products.map((p) => [
      p.part_code ? `/products/${encodeURIComponent(p.part_code)}` : '',
      '',
      '',
      '',
      '',
      '',
      ''
    ]),
    stats: { totalRows: products.length }
  });

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      void load(true);
    }
    lastIncludeHidden = cur;
  });

  onMount(() => {
    void load(true);
    return () => {
      if (debounceTimer) clearTimeout(debounceTimer);
    };
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">{t('products.title')}</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        {t('products.subtitle')}
      </p>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <select
        aria-label={t('products.col.company')}
        bind:value={selectedCompany}
        onchange={() => void load(true)}
        class="text-xs"
      >
        <option value="">All Companies</option>
        {#each Object.entries(companyNames).sort(([a], [b]) => a.localeCompare(b)) as [code, name]}
          <option value={code}>{name ? `${name} (${code})` : code}</option>
        {/each}
      </select>
      <label class="inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-xs font-medium" style="border-color: var(--border-color); background: var(--bg-card);">
        <input
          type="checkbox"
          bind:checked={referencedOnly}
          onchange={() => void load(true)}
        />
        <span>Shipped only</span>
      </label>
    </div>
  </div>

  {#if error}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <TblxTable
    payload={productTable}
    searchValue={query}
    searchPlaceholder={t('products.searchPlaceholder')}
    onSearch={(q) => {
      query = q;
      void load(true);
    }}
    emptyMessage={t('products.empty')}
    totalEstimate={totalProducts}
    filteredEstimate={query.trim() || selectedCompany || referencedOnly ? matchedProducts : undefined}
    hasMore={hasMore}
    loadingMore={loading || loadingMore}
    onLoadMore={() => void load(false)}
    onRowClick={(rowIdx) => {
      const p = products[rowIdx];
      if (p) void selectProduct(p);
    }}
    {onNavigate}
  />
</div>

<DetailPane
  title={selectedProduct ? selectedProduct.part_code : t('products.title')}
  open={selectedProduct !== null}
  onClose={() => {
    selectedProduct = null;
    onSelectId?.(undefined);
  }}
>
  {#if selectedProduct}
    <div class="space-y-4 text-xs">
      <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="border-b pb-2" style="border-color: var(--border-color);">
          <div class="select-text font-mono text-sm font-bold">{selectedProduct.part_code}</div>
          {#if selectedProduct.description}
            <div class="mt-0.5 text-xs" style="color: var(--text-muted);">{selectedProduct.description}</div>
          {/if}
        </div>
        <table class="mt-2 w-full border-collapse text-[11px]">
          <tbody class="divide-y" style="border-color: var(--border-color);">
            <tr style="border-color: var(--border-color);">
              <td class="whitespace-nowrap py-1.5 pr-4" style="color: var(--text-muted);">{t('products.col.company')}</td>
              <td class="py-1.5 text-right font-semibold" style="color: var(--text-main);">
                {formatCompany(selectedProduct.company_code, companyNames)}
              </td>
            </tr>
            <tr style="border-color: var(--border-color);">
              <td class="whitespace-nowrap py-1.5 pr-4" style="color: var(--text-muted);">{t('products.col.hsCode')}</td>
              <td class="select-text py-1.5 text-right font-mono font-semibold tabular-nums" style="color: var(--text-main);">
                {selectedProduct.commodity_code || '—'}
              </td>
            </tr>
            <tr style="border-color: var(--border-color);">
              <td class="whitespace-nowrap py-1.5 pr-4" style="color: var(--text-muted);">{t('products.col.unit')}</td>
              <td class="py-1.5 text-right font-semibold" style="color: var(--text-main);">
                {formatUnit(selectedProduct.unit) || '—'}
              </td>
            </tr>
            <tr style="border-color: var(--border-color);">
              <td class="whitespace-nowrap py-1.5 pr-4" style="color: var(--text-muted);">Weight</td>
              <td class="select-text py-1.5 text-right font-mono font-semibold tabular-nums" style="color: var(--text-main);">
                {Number.parseFloat(selectedProduct.weight || '0') > 0 ? `${formatNumber(selectedProduct.weight, 4)} kg` : '—'}
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div>
        <h3 class="mb-1.5 text-xs font-bold uppercase" style="color: var(--text-muted);">
          {t('products.referencedIn')} ({loadingConsignments ? '…' : productConsignments.length})
        </h3>
        {#if loadingConsignments}
          <p style="color: var(--text-muted);">{t('app.loading')}</p>
        {:else if productConsignments.length === 0}
          <p style="color: var(--text-muted);">{t('products.noConsignments')}</p>
        {:else}
          <div class="overflow-x-auto rounded-lg border" style="border-color: var(--border-color); background: var(--bg-card);">
            <table class="w-full border-collapse text-[11px]">
              <tbody class="divide-y" style="border-color: var(--border-color);">
                {#each productConsignments as o (o.id)}
                  <tr class="transition-colors hover:opacity-90" style="border-color: var(--border-color);">
                    <td class="whitespace-nowrap py-1.5 pl-2.5 pr-2 font-mono font-bold tabular-nums">
                      <a
                        href={`/shipments/${o.id}`}
                        onclick={(e) => {
                          if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                            e.preventDefault();
                            onNavigate?.('consignments', String(o.id));
                          }
                        }}
                        class="select-text underline-offset-2 hover:underline"
                        style="color: var(--accent);"
                      >
                        #{o.consignment_number}
                      </a>
                    </td>
                    <td class="whitespace-nowrap px-1.5 py-1.5">
                      <StatusBadge label={formatState(o.effective_state || o.state)} tone={stateTone(o.effective_state || o.state)} />
                    </td>
                    <td class="w-full max-w-0 px-2 py-1.5">
                      <div class="flex min-w-0 items-center gap-1.5 truncate">
                        {#if o.recipient_name}
                          <a
                            href={`/recipients/${encodeURIComponent(o.recipient_id ? String(o.recipient_id) : o.recipient_name)}`}
                            onclick={(e) => {
                              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                                e.preventDefault();
                                onNavigate?.('customers', o.recipient_id ? String(o.recipient_id) : o.recipient_name);
                              }
                            }}
                            class="truncate font-medium underline-offset-2 hover:underline"
                            style="color: var(--accent);"
                            title={o.recipient_name}
                          >
                            {o.recipient_name}
                          </a>
                          {#if o.destination_country}
                            <span class="inline-flex shrink-0 items-center gap-1 font-mono text-[10px]" style="color: var(--text-muted);">
                              <CountryFlag country={o.destination_country} senderCompany={o.company} width={14} />
                              <span>({o.destination_country})</span>
                            </span>
                          {/if}
                        {:else}
                          <span class="inline-flex min-w-0 items-center gap-1.5 truncate" style="color: var(--text-muted);">
                            <CountryFlag country={o.destination_country} senderCompany={o.company} width={14} />
                            <span class="truncate">{formatCountry(o.destination_country)}</span>
                          </span>
                        {/if}
                      </div>
                    </td>
                    <td class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-[10px] tabular-nums" style="color: var(--text-muted);">
                      {formatDate(o.consignment_date)}
                    </td>
                    <td class="whitespace-nowrap py-1.5 pl-1 pr-2.5 text-right">
                      <a
                        href={`/api/consignments/${o.id}/pdf/delivery_note`}
                        target="_blank"
                        rel="noopener noreferrer"
                        class="rounded border px-1.5 py-0.5 text-[10px] font-semibold"
                        style="border-color: var(--border-color); background: var(--bg-main);"
                      >
                        PDF
                      </a>
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>
