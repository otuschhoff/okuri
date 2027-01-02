<script lang="ts">
  import { Building2, ExternalLink, MapPin } from '@lucide/svelte';
  import { apiRequest } from '../api';
  import {
    formatCountry,
    formatMoney,
    formatNumber,
    formatUnit,
    googleMapsUrl,
    osmMapUrl
  } from '../labels';
  import { t } from '../i18n.svelte';
  import IncotermBadge from './IncotermBadge.svelte';
  import type { NavTab } from './Sidebar.svelte';

  interface Props {
    consignmentId: number;
    destinationCountry?: string;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  interface LinkedCustomer {
    id?: number;
    name: string;
    street: string;
    zip: string;
    city: string;
    country: string;
  }

  interface ConsignmentDoc {
    id: number;
    document_type: string;
    doc_number: string;
    customer_order_nr?: string;
    incoterm?: string;
    currency?: string;
    total_sum?: string;
    gross_weight?: string;
    forwarder?: string;
  }

  interface LineItem {
    id: number;
    item_number?: string;
    part: string;
    description1?: string;
    description2?: string;
    quantity?: string;
    quantity_unit?: string;
  }

  let { consignmentId, destinationCountry = '', onNavigate }: Props = $props();

  let loading = $state(false);
  let customer = $state<LinkedCustomer | null>(null);
  let docs = $state<ConsignmentDoc[]>([]);
  let items = $state<LineItem[]>([]);
  let packingCount = $state(0);

  let loadSeq = 0;

  $effect(() => {
    const id = consignmentId;
    if (!id || id <= 0) {
      customer = null;
      docs = [];
      items = [];
      packingCount = 0;
      return;
    }
    const seq = ++loadSeq;
    loading = true;
    void apiRequest<{
      customer?: LinkedCustomer | null;
      documents?: ConsignmentDoc[];
      items?: LineItem[];
      packing?: unknown[];
    }>(`/api/consignments/${id}/documents`)
      .then((resp) => {
        if (seq !== loadSeq) return;
        customer = resp.customer ?? null;
        docs = resp.documents ?? [];
        items = resp.items ?? [];
        packingCount = (resp.packing ?? []).length;
      })
      .catch(() => {
        if (seq !== loadSeq) return;
        customer = null;
        docs = [];
        items = [];
        packingCount = 0;
      })
      .finally(() => {
        if (seq === loadSeq) loading = false;
      });
  });

  const primaryDoc = $derived(docs[0] ?? null);
  const grossWeightVal = $derived.by(() => {
    const n = Number.parseFloat((primaryDoc?.gross_weight ?? '').trim());
    return Number.isFinite(n) && n > 0 ? `${formatNumber(n, 3)} kg` : '';
  });
  const totalVal = $derived.by(() => {
    const n = Number.parseFloat((primaryDoc?.total_sum ?? '').trim());
    return Number.isFinite(n) && n > 0 ? formatMoney(n, primaryDoc?.currency) : '';
  });
</script>

{#if loading}
  <p class="text-[11px]" style="color: var(--text-muted);">{t('app.loading')}</p>
{:else}
  {#if customer}
    <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
      <div class="text-[11px] font-bold uppercase" style="color: var(--text-muted);">Target Address</div>
      <a
        href={`/recipients/${encodeURIComponent(customer.id ? String(customer.id) : customer.name)}`}
        onclick={(e) => {
          if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
            e.preventDefault();
            onNavigate?.('customers', customer?.id ? String(customer.id) : customer?.name);
          }
        }}
        class="mt-0.5 inline-flex select-text items-center gap-1.5 text-sm font-bold underline-offset-2 hover:underline"
        style="color: var(--accent);"
      >
        <Building2 class="h-3.5 w-3.5 shrink-0" />
        <span>{customer.name}</span>
      </a>
      <div class="mt-1 select-text text-[11px]" style="color: var(--text-muted);">
        {[
          customer.street,
          [customer.zip, customer.city].filter(Boolean).join(' '),
          formatCountry(customer.country || destinationCountry)
        ]
          .filter((v) => v && v !== '—')
          .join(', ')}
      </div>
      {#if osmMapUrl(customer)}
        <div class="mt-2 flex flex-wrap items-center gap-2">
          <a
            href={osmMapUrl(customer)}
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-semibold transition-opacity hover:opacity-85"
            style="border-color: var(--border-color); background: var(--bg-main);"
          >
            <MapPin class="h-3 w-3" />
            {t('customers.mapOsm')}
            <ExternalLink class="h-2.5 w-2.5 opacity-60" />
          </a>
          <a
            href={googleMapsUrl(customer)}
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-semibold transition-opacity hover:opacity-85"
            style="border-color: var(--border-color); background: var(--bg-main);"
          >
            <MapPin class="h-3 w-3" />
            {t('customers.mapGoogle')}
            <ExternalLink class="h-2.5 w-2.5 opacity-60" />
          </a>
        </div>
      {/if}
    </div>
  {/if}

  {#if grossWeightVal || totalVal || packingCount > 0 || primaryDoc?.incoterm || primaryDoc?.customer_order_nr}
    <div class="grid grid-cols-2 gap-2 rounded-lg border p-3 text-[11px]" style="border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);">
      {#if grossWeightVal}
        <div>Gross Weight: <strong class="font-mono" style="color: var(--text-main);">{grossWeightVal}</strong></div>
      {/if}
      {#if packingCount > 0}
        <div>Handling Units: <strong class="font-mono" style="color: var(--text-main);">{packingCount}</strong></div>
      {/if}
      {#if totalVal}
        <div>Value: <strong class="font-mono" style="color: var(--text-main);">{totalVal}</strong></div>
      {/if}
      {#if primaryDoc?.incoterm}
        <div class="flex items-baseline justify-between gap-2">
          <span>Incoterm</span>
          <IncotermBadge code={primaryDoc.incoterm} />
        </div>
      {/if}
      {#if primaryDoc?.customer_order_nr}
        <div class="col-span-2">
          Customer PO:
          <a
            href={`/purchase-orders/${encodeURIComponent(primaryDoc.customer_order_nr)}`}
            onclick={(e) => {
              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                e.preventDefault();
                onNavigate?.('customer-orders', primaryDoc.customer_order_nr);
              }
            }}
            class="ml-1 select-text font-mono font-semibold underline-offset-2 hover:underline"
            style="color: var(--accent);"
          >
            {primaryDoc.customer_order_nr}
          </a>
        </div>
      {/if}
    </div>
  {/if}

  {#if items.length > 0}
    <div>
      <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">
        Products / Contents ({items.length})
      </h3>
      <div class="overflow-x-auto rounded-lg border" style="border-color: var(--border-color); background: var(--bg-card);">
        <table class="w-full border-collapse text-left text-xs">
          <thead>
            <tr class="border-b text-[11px] uppercase" style="border-color: var(--border-color); color: var(--text-muted);">
              <th class="px-2.5 py-1.5 font-semibold">#</th>
              <th class="px-2.5 py-1.5 font-semibold">Part</th>
              <th class="px-2.5 py-1.5 font-semibold">Description</th>
              <th class="px-2.5 py-1.5 text-right font-semibold">Qty</th>
            </tr>
          </thead>
          <tbody>
            {#each items as it, idx}
              <tr class="border-b last:border-b-0" style="border-color: var(--border-color);">
                <td class="whitespace-nowrap px-2.5 py-1.5 font-mono text-[11px]" style="color: var(--text-muted);">
                  {formatNumber(it.item_number) || idx + 1}
                </td>
                <td class="whitespace-nowrap px-2.5 py-1.5 font-mono font-semibold">
                  {#if it.part}
                    <a
                      href={`/products/${encodeURIComponent(it.part)}`}
                      onclick={(e) => {
                        if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                          e.preventDefault();
                          onNavigate?.('products', it.part);
                        }
                      }}
                      class="select-text underline-offset-2 hover:underline"
                      style="color: var(--accent);"
                    >
                      {it.part}
                    </a>
                  {:else}
                    Item #{it.id}
                  {/if}
                </td>
                <td class="px-2.5 py-1.5" style="color: var(--text-muted);">
                  {[it.description1, it.description2].filter(Boolean).join(' · ') || '—'}
                </td>
                <td class="whitespace-nowrap px-2.5 py-1.5 text-right font-mono font-semibold">
                  {formatNumber(it.quantity) || '—'}{formatUnit(it.quantity_unit) ? ` ${formatUnit(it.quantity_unit)}` : ''}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </div>
  {/if}
{/if}
