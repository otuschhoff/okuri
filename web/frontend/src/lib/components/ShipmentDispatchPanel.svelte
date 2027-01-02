<script lang="ts">
  import { AlertCircle, ChevronDown, ChevronRight, Scale, Send, Sparkles } from '@lucide/svelte';
  import { apiRequest } from '../api';
  import { formatMoney, formatNumber } from '../labels';
  import { withVisibilityQuery } from '../visibility.svelte';
  import CarrierBadge from './CarrierBadge.svelte';
  import type { NavTab } from './Sidebar.svelte';

  interface RateQuote {
    carrier: string;
    forwarder_code?: string;
    service_code: string;
    service_name: string;
    source: string;
    estimated_cost?: number;
    currency?: string;
    estimated_days?: string;
    historical_count?: number;
    recommended: boolean;
    reason?: string;
  }

  interface WeightSummary {
    parcel_count: number;
    actual_weight_kg: number;
    volumetric_weight_kg: number;
    billable_weight_kg: number;
    dimensional_applied: boolean;
  }

  interface ShipmentRatesResponse {
    consignment_id: number;
    consignment_number: number;
    destination_country: string;
    destination_zip?: string;
    incoterm?: string;
    customs_required: boolean;
    weight: WeightSummary;
    quotes: RateQuote[];
    notes?: string[];
  }

  interface Props {
    consignmentId: number;
    isFinalized: boolean;
    defaultExpanded?: boolean;
    readOnly: boolean;
    recipientName?: string;
    street?: string;
    zip?: string;
    city?: string;
    country?: string;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
    onBooked?: (jobId: string) => void;
  }

  let {
    consignmentId,
    isFinalized,
    defaultExpanded,
    readOnly,
    recipientName = '',
    street = '',
    zip = '',
    city = '',
    country = '',
    onNavigate,
    onBooked
  }: Props = $props();

  let expanded = $state(false);
  let loadedForId = $state<number>(0);
  let loading = $state(false);
  let rates = $state<ShipmentRatesResponse | null>(null);
  let error = $state('');
  let bookingKey = $state('');
  let bookingNotice = $state('');

  $effect(() => {
    const cid = consignmentId;
    if (cid !== loadedForId) {
      rates = null;
      error = '';
      bookingNotice = '';
      const shouldOpen = defaultExpanded ?? !isFinalized;
      expanded = shouldOpen;
      if (shouldOpen && cid > 0) {
        void loadRates(cid);
      }
    }
  });

  async function loadRates(cid = consignmentId): Promise<void> {
    if (!cid || loading) return;
    loading = true;
    error = '';
    try {
      const resp = await apiRequest<ShipmentRatesResponse>(
        withVisibilityQuery(`/api/consignments/${cid}/rates`)
      );
      rates = resp;
      loadedForId = cid;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load carrier rate options';
    } finally {
      loading = false;
    }
  }

  function toggleExpanded(): void {
    expanded = !expanded;
    if (expanded && loadedForId !== consignmentId) {
      void loadRates(consignmentId);
    }
  }

  function sourceLabel(src: string): string {
    if (src === 'live_api') return 'Live Rate';
    if (src === 'static_zone') return 'Rate Card';
    return 'Historical';
  }

  function sourceStyle(src: string): string {
    if (src === 'live_api') return 'background: var(--status-ok-bg); color: var(--status-ok-fg);';
    if (src === 'static_zone') return 'background: var(--bg-subtle); color: var(--accent);';
    return 'background: var(--bg-subtle); color: var(--text-muted);';
  }

  function carrierCodeForBooking(raw: string): string {
    const u = raw.trim().toUpperCase();
    if (u.includes('DHL')) return 'DHL';
    if (u.includes('FED') || u.includes('FDX')) return 'FEDEX';
    if (u.includes('UPS')) return 'UPS';
    return u;
  }

  async function bookService(q: RateQuote): Promise<void> {
    if (readOnly || bookingKey) return;
    const key = `${q.carrier}|${q.service_code || q.service_name}`;
    bookingKey = key;
    error = '';
    bookingNotice = '';
    try {
      const resp = await apiRequest<{ job_id: string }>('/api/carrier/labels', {
        method: 'POST',
        body: JSON.stringify({
          consignment_id: consignmentId,
          carrier: carrierCodeForBooking(q.carrier),
          service_type: q.service_code || q.service_name,
          recipient_name: recipientName,
          street,
          zip: zip || rates?.destination_zip || '',
          city,
          country_iso: country || rates?.destination_country || '',
          gross_weight: String(rates?.weight.actual_weight_kg || rates?.weight.billable_weight_kg || 0)
        })
      });
      bookingNotice = `Booking queued (Job ${resp.job_id}) for ${q.carrier} — ${q.service_name}.`;
      onBooked?.(resp.job_id);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to enqueue carrier booking';
    } finally {
      bookingKey = '';
    }
  }
</script>

<div>
  <button
    type="button"
    onclick={toggleExpanded}
    class="mb-1.5 flex w-full items-center justify-between gap-2 text-left text-xs font-bold uppercase"
    style="color: var(--text-muted);"
  >
    <span class="inline-flex items-center gap-1.5">
      {#if expanded}
        <ChevronDown class="h-3.5 w-3.5" />
      {:else}
        <ChevronRight class="h-3.5 w-3.5" />
      {/if}
      <span>Carrier Rates &amp; Dispatch</span>
      {#if rates?.customs_required}
        <span
          class="rounded px-1.5 py-0.5 text-[9.5px] font-semibold normal-case"
          style="background: var(--status-warn-bg); color: var(--status-warn-fg);"
        >
          Non-EU Customs
        </span>
      {/if}
    </span>
    {#if !expanded}
      <span class="text-[10px] font-normal normal-case" style="color: var(--accent);">
        Compare carriers &amp; billable weight
      </span>
    {/if}
  </button>

  {#if expanded}
    <div class="space-y-2.5 rounded-lg border p-3 text-[11px]" style="border-color: var(--border-color); background: var(--bg-card);">
      {#if loading}
        <p style="color: var(--text-muted);">Calculating billable weight &amp; carrier options…</p>
      {:else if error}
        <div class="rounded px-2.5 py-1.5" style="background: var(--status-err-bg); color: var(--status-err-fg);">
          {error}
        </div>
      {:else if rates}
        <!-- Billable weight summary strip -->
        <div class="grid grid-cols-3 gap-2 rounded-md border p-2" style="border-color: var(--border-color); background: var(--bg-main);">
          <div>
            <div class="text-[10px]" style="color: var(--text-muted);">Actual Weight</div>
            <div class="font-mono font-semibold tabular-nums">
              {rates.weight.actual_weight_kg > 0 ? `${formatNumber(rates.weight.actual_weight_kg, 3)} kg` : '—'}
            </div>
          </div>
          <div>
            <div class="text-[10px]" style="color: var(--text-muted);">Volumetric (÷5000)</div>
            <div class="font-mono font-semibold tabular-nums">
              {rates.weight.volumetric_weight_kg > 0 ? `${formatNumber(rates.weight.volumetric_weight_kg, 3)} kg` : '—'}
            </div>
          </div>
          <div>
            <div class="flex items-center gap-1 text-[10px]" style="color: var(--text-muted);">
              <Scale class="h-3 w-3" />
              <span>Billable Weight</span>
            </div>
            <div class="flex flex-wrap items-center gap-1.5 font-mono font-bold tabular-nums">
              <span>{rates.weight.billable_weight_kg > 0 ? `${formatNumber(rates.weight.billable_weight_kg, 3)} kg` : '—'}</span>
              {#if rates.weight.dimensional_applied}
                <span
                  class="rounded px-1 py-0.2 text-[9px] font-semibold"
                  style="background: var(--status-warn-bg); color: var(--status-warn-fg);"
                  title="Volumetric weight exceeds actual scale weight"
                >
                  Volumetric
                </span>
              {/if}
            </div>
          </div>
        </div>

        {#if rates.notes && rates.notes.length > 0}
          <ul class="space-y-1 text-[10.5px]" style="color: var(--text-muted);">
            {#each rates.notes as note}
              <li class="flex items-start gap-1.5">
                <AlertCircle class="mt-0.5 h-3 w-3 shrink-0 opacity-75" style="color: var(--accent);" />
                <span>{note}</span>
              </li>
            {/each}
          </ul>
        {/if}

        {#if bookingNotice}
          <div class="rounded px-2.5 py-1.5" style="background: var(--status-ok-bg); color: var(--status-ok-fg);">
            {bookingNotice}
          </div>
        {/if}

        {#if rates.quotes.length === 0}
          <p style="color: var(--text-muted);">No carrier rate options or historical benchmarks available for this destination yet.</p>
        {:else}
          <div class="overflow-x-auto rounded-md border" style="border-color: var(--border-color); background: var(--bg-main);">
            <table class="w-full border-collapse text-[11px]">
              <tbody class="divide-y" style="border-color: var(--border-color);">
                {#each rates.quotes as q (`${q.carrier}-${q.service_name}-${q.source}`)}
                  <tr style="border-color: var(--border-color);">
                    <td class="whitespace-nowrap py-1.5 pl-2.5 pr-2">
                      <CarrierBadge carrier={q.carrier} compact />
                    </td>
                    <td class="w-full max-w-0 py-1.5 pr-2">
                      <div class="flex items-center gap-1.5 truncate font-semibold">
                        {#if q.forwarder_code}
                          <a
                            href={`/routing/${encodeURIComponent(q.forwarder_code)}`}
                            onclick={(e) => {
                              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate) {
                                e.preventDefault();
                                onNavigate('routing', q.forwarder_code);
                              }
                            }}
                            class="truncate underline-offset-2 hover:underline"
                            style="color: var(--text-main);"
                            title={q.reason || q.service_name}
                          >
                            {q.service_name}
                          </a>
                        {:else}
                          <span class="truncate">{q.service_name}</span>
                        {/if}
                        {#if q.recommended}
                          <span
                            class="inline-flex shrink-0 items-center gap-0.5 rounded px-1.5 py-0.5 text-[9px] font-bold"
                            style="background: var(--status-ok-bg); color: var(--status-ok-fg);"
                          >
                            <Sparkles class="h-2.5 w-2.5" />
                            Recommended
                          </span>
                        {/if}
                      </div>
                      <div class="truncate text-[10px]" style="color: var(--text-muted);">
                        {[q.estimated_days, q.reason].filter(Boolean).join(' · ')}
                      </div>
                    </td>
                    <td class="whitespace-nowrap px-1.5 py-1.5 text-right">
                      <span class="inline-block rounded px-1.5 py-0.5 text-[9.5px] font-semibold" style={sourceStyle(q.source)}>
                        {sourceLabel(q.source)}
                      </span>
                    </td>
                    <td class="whitespace-nowrap px-2 py-1.5 text-right font-mono font-semibold tabular-nums">
                      {#if q.estimated_cost !== undefined}
                        {formatMoney(q.estimated_cost, q.currency || 'EUR')}
                      {:else if q.historical_count}
                        <span style="color: var(--text-muted);">{q.historical_count}×</span>
                      {:else}
                        <span style="color: var(--text-muted);">—</span>
                      {/if}
                    </td>
                    <td class="whitespace-nowrap py-1.5 pl-1 pr-2.5 text-right">
                      <button
                        type="button"
                        disabled={readOnly || isFinalized || bookingKey !== ''}
                        onclick={() => void bookService(q)}
                        title={readOnly
                          ? 'Disabled while read-only preparation mode is active'
                          : isFinalized
                            ? 'Shipment is already dispatched/delivered'
                            : `Book ${q.carrier} — ${q.service_name}`}
                        class="inline-flex items-center gap-1 rounded px-2 py-1 text-[10px] font-semibold text-white disabled:cursor-not-allowed disabled:opacity-45"
                        style="background: var(--accent-strong);"
                      >
                        <Send class="h-2.5 w-2.5" />
                        <span>Book</span>
                      </button>
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      {/if}
    </div>
  {/if}
</div>
