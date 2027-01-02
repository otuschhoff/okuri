<script lang="ts">
  import { AlertCircle, ChevronDown, ChevronRight, CircleHelp, Filter, Scale, Send, ShieldCheck, Sparkles } from '@lucide/svelte';
  import { apiRequest } from '../api';
  import { classifyCostRatio, computeBarPct, costToneColors } from '../bars';
  import { computeDecimalColumnLayout } from '../decimalAlign';
  import { formatMoney, formatNumber } from '../labels';
  import { appendVisibilityParam } from '../visibility.svelte';
  import CarrierBadge from './CarrierBadge.svelte';
  import DecimalNumber from './DecimalNumber.svelte';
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
    transit_days?: number;
    time_definite?: string;
    customs_included?: boolean;
    pickup_included?: boolean;
    is_freight?: boolean;
    tracking_level?: string;
    insured_value?: number;
    insurance_cost?: number;
    historical_count?: number;
    recommended: boolean;
    reason?: string;
    warnings?: string[];
    pruned_reason?: string;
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
    default_invoice_value?: number;
    default_currency?: string;
    weight: WeightSummary;
    quotes: RateQuote[];
    hidden_quotes?: RateQuote[];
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
  let showHidden = $state(false);

  // Operator-selected rate criteria
  let maxDays = $state('0');
  let customsMode = $state<'auto' | 'required' | 'none'>('auto');
  let requireTracking = $state(true);
  let requirePickup = $state(true);
  let insureEnabled = $state(false);
  let insuranceValue = $state('');
  let insuranceCurrency = $state('EUR');
  let reqSeq = 0;

  const pricedQuotes = $derived((rates?.quotes ?? []).filter((q) => typeof q.estimated_cost === 'number' && Number.isFinite(q.estimated_cost)));
  const historicalQuotes = $derived((rates?.quotes ?? []).filter((q) => typeof q.estimated_cost !== 'number' || !Number.isFinite(q.estimated_cost)));
  const hasHiddenHistorical = $derived((rates?.hidden_quotes ?? []).some((h) => h.estimated_cost === undefined && !!h.historical_count));

  const pricedCostLayout = $derived(
    computeDecimalColumnLayout(pricedQuotes.map((q) => formatMoney(q.estimated_cost!, q.currency || 'EUR')))
  );
  const hiddenCostLayout = $derived(
    computeDecimalColumnLayout(
      (rates?.hidden_quotes ?? [])
        .filter((h) => typeof h.estimated_cost === 'number' && Number.isFinite(h.estimated_cost))
        .map((h) => formatMoney(h.estimated_cost!, h.currency || 'EUR'))
    )
  );

  const quoteCostStats = $derived.by(() => {
    const qs = pricedQuotes;
    const hqs = historicalQuotes;
    const hs = rates?.hidden_quotes ?? [];
    let minCost = Number.POSITIVE_INFINITY;
    let maxCost = 0;
    let maxHist = 0;
    let maxHiddenCost = 0;
    for (const q of qs) {
      if (typeof q.estimated_cost === 'number' && Number.isFinite(q.estimated_cost) && q.estimated_cost > 0) {
        if (q.estimated_cost < minCost) minCost = q.estimated_cost;
        if (q.estimated_cost > maxCost) maxCost = q.estimated_cost;
      }
    }
    for (const q of hqs) {
      if (typeof q.historical_count === 'number' && q.historical_count > maxHist) {
        maxHist = q.historical_count;
      }
    }
    maxHiddenCost = maxCost;
    for (const h of hs) {
      if (typeof h.estimated_cost === 'number' && Number.isFinite(h.estimated_cost) && h.estimated_cost > maxHiddenCost) {
        maxHiddenCost = h.estimated_cost;
      }
    }
    return {
      minCost: Number.isFinite(minCost) ? minCost : 0,
      maxCost,
      maxHiddenCost,
      maxHist
    };
  });

  $effect(() => {
    const cid = consignmentId;
    if (cid !== loadedForId) {
      rates = null;
      error = '';
      bookingNotice = '';
      showHidden = false;
      maxDays = '0';
      customsMode = 'auto';
      requireTracking = true;
      requirePickup = true;
      insureEnabled = false;
      insuranceValue = '';
      insuranceCurrency = 'EUR';
      const shouldOpen = defaultExpanded ?? !isFinalized;
      expanded = shouldOpen;
      if (shouldOpen && cid > 0) {
        void loadRates(cid);
      }
    }
  });

  function buildRatesURL(cid: number): string {
    const qs = appendVisibilityParam(new URLSearchParams());
    const md = Number.parseInt(maxDays, 10);
    if (Number.isFinite(md) && md > 0) qs.set('max_days', String(md));
    if (customsMode !== 'auto') qs.set('customs', customsMode);
    if (!requireTracking) qs.set('tracking', '0');
    if (!requirePickup) qs.set('pickup', '0');
    if (insureEnabled) {
      const iv = Number.parseFloat(insuranceValue);
      if (Number.isFinite(iv) && iv > 0) {
        qs.set('insurance_value', String(iv));
        if (insuranceCurrency.trim()) qs.set('insurance_currency', insuranceCurrency.trim().toUpperCase());
      }
    }
    const qsStr = qs.toString();
    return qsStr ? `/api/consignments/${cid}/rates?${qsStr}` : `/api/consignments/${cid}/rates`;
  }

  async function loadRates(cid = consignmentId): Promise<void> {
    if (!cid) return;
    const mySeq = ++reqSeq;
    loading = true;
    error = '';
    try {
      const resp = await apiRequest<ShipmentRatesResponse>(buildRatesURL(cid));
      if (mySeq !== reqSeq) return;
      rates = resp;
      loadedForId = cid;
      if (!insuranceValue && resp.default_invoice_value && resp.default_invoice_value > 0) {
        insuranceValue = String(Math.round(resp.default_invoice_value * 100) / 100);
      }
      if (resp.default_currency) {
        insuranceCurrency = resp.default_currency;
      }
    } catch (e) {
      if (mySeq !== reqSeq) return;
      error = e instanceof Error ? e.message : 'Failed to load carrier rate options';
    } finally {
      if (mySeq === reqSeq) loading = false;
    }
  }

  function applyCriteria(): void {
    void loadRates(consignmentId);
  }

  function toggleInsurance(): void {
    insureEnabled = !insureEnabled;
    if (insureEnabled && !insuranceValue) {
      const defVal = rates?.default_invoice_value;
      insuranceValue = defVal && defVal > 0 ? String(Math.round(defVal * 100) / 100) : '1000';
    }
    void loadRates(consignmentId);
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
    if (src === 'published_list') return 'List Rate';
    return 'Historical';
  }

  function sourceStyle(src: string): string {
    if (src === 'live_api') return 'background: var(--status-ok-bg); color: var(--status-ok-fg);';
    if (src === 'static_zone') return 'background: var(--bg-subtle); color: var(--accent);';
    if (src === 'published_list') return 'background: var(--status-warn-bg); color: var(--status-warn-fg);';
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
          Customs Clearance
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
      <!-- Interactive Shipping Criteria Bar -->
      <div class="flex flex-wrap items-center gap-2 rounded-md border px-2.5 py-2" style="border-color: var(--border-color); background: var(--bg-main);">
        <span class="inline-flex items-center gap-1 text-[10px] font-bold uppercase" style="color: var(--text-muted);">
          <Filter class="h-3 w-3" />
          <span>Criteria</span>
        </span>

        <label class="inline-flex items-center gap-1 text-[10.5px]" style="color: var(--text-muted);">
          <span>Max delivery</span>
          <select
            aria-label="Max delivery duration"
            bind:value={maxDays}
            onchange={applyCriteria}
            class="rounded border px-1.5 py-0.5 text-[10.5px]"
          >
            <option value="0">Any</option>
            <option value="1">≤ 1 day</option>
            <option value="2">≤ 2 days</option>
            <option value="3">≤ 3 days</option>
            <option value="5">≤ 5 days</option>
          </select>
        </label>

        <label class="inline-flex items-center gap-1 text-[10.5px]" style="color: var(--text-muted);">
          <span>Customs</span>
          <select
            aria-label="Customs handling"
            bind:value={customsMode}
            onchange={applyCriteria}
            class="rounded border px-1.5 py-0.5 text-[10.5px]"
          >
            <option value="auto">Auto ({rates?.customs_required ? 'Required' : 'EU / None'})</option>
            <option value="required">Required</option>
            <option value="none">None</option>
          </select>
        </label>

        <label class="inline-flex cursor-pointer items-center gap-1 rounded border px-1.5 py-0.5 text-[10.5px]" style="border-color: var(--border-color); color: var(--text-main);">
          <input
            type="checkbox"
            checked={requirePickup}
            onchange={() => {
              requirePickup = !requirePickup;
              applyCriteria();
            }}
          />
          <span>Sender Pickup</span>
        </label>

        <label class="inline-flex cursor-pointer items-center gap-1 rounded border px-1.5 py-0.5 text-[10.5px]" style="border-color: var(--border-color); color: var(--text-main);">
          <input
            type="checkbox"
            checked={requireTracking}
            onchange={() => {
              requireTracking = !requireTracking;
              applyCriteria();
            }}
          />
          <span>Full Tracking</span>
        </label>

        <div class="inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10.5px]" style="border-color: var(--border-color); color: var(--text-main);">
          <label class="inline-flex cursor-pointer items-center gap-1">
            <input type="checkbox" checked={insureEnabled} onchange={toggleInsurance} />
            <ShieldCheck class="h-3 w-3" style="color: var(--accent);" />
            <span>Insurance</span>
          </label>
          {#if insureEnabled}
            <input
              type="number"
              min="1"
              step="any"
              aria-label="Insured value"
              bind:value={insuranceValue}
              onchange={applyCriteria}
              class="w-20 rounded border px-1 py-0 font-mono text-[10.5px]"
              placeholder="Value"
            />
            <span class="font-mono text-[10px]" style="color: var(--text-muted);">{insuranceCurrency}</span>
          {/if}
        </div>
      </div>

      {#if loading && !rates}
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
            <div class="inline-flex items-center gap-1 text-[10px]" style="color: var(--text-muted);">
              <span>Volumetric (÷5000)</span>
              <span
                class="inline-flex cursor-help items-center opacity-60 hover:opacity-100"
                title="Volumetric (dimensional) weight = (L × W × H in cm) ÷ 5000 per parcel. Carriers bill whichever is higher: actual scale weight or volumetric space weight."
              >
                <CircleHelp class="h-3 w-3" />
              </span>
            </div>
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
          <p style="color: var(--text-muted);">
            No carrier options match the selected criteria. Relax <strong>Max delivery</strong> or inspect hidden options below.
          </p>
        {:else}
          {#if pricedQuotes.length > 0}
            <div class="overflow-x-auto rounded-md border" style="border-color: var(--border-color); background: var(--bg-main); opacity: {loading ? 0.65 : 1};">
              <table class="w-full border-collapse text-[11px]">
                <thead>
                  <tr class="border-b text-[9.5px] uppercase tracking-wide" style="border-color: var(--border-color); color: var(--text-muted); background: var(--bg-subtle);">
                    <th class="py-1 pl-2.5 pr-2 text-left font-semibold">Carrier</th>
                    <th class="py-1 pr-2 text-left font-semibold">Service</th>
                    <th class="px-1.5 py-1 text-right font-semibold">Source</th>
                    <th class="px-2 py-1 text-right font-semibold">Cost</th>
                    <th class="py-1 pl-1 pr-2.5 text-right font-semibold"></th>
                  </tr>
                </thead>
                <tbody class="divide-y" style="border-color: var(--border-color);">
                  {#each pricedQuotes as q (`p-${q.carrier}-${q.service_code}-${q.service_name}-${q.source}`)}
                    <tr style="border-color: var(--border-color);">
                      <td class="whitespace-nowrap py-1.5 pl-2.5 pr-2">
                        <CarrierBadge carrier={q.carrier} compact />
                      </td>
                      <td class="w-full max-w-0 py-1.5 pr-2">
                        <div class="flex flex-wrap items-center gap-1.5 font-semibold">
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
                          {#if q.time_definite}
                            <span
                              class="rounded px-1 py-0.2 font-mono text-[9px] font-semibold"
                              style="background: var(--bg-subtle); color: var(--accent);"
                            >
                              by {q.time_definite}
                            </span>
                          {/if}
                          {#if q.insured_value && q.insured_value > 0}
                            <span
                              class="rounded px-1 py-0.2 text-[9px] font-semibold"
                              style="background: var(--bg-subtle); color: var(--text-main);"
                              title={q.insurance_cost ? `Includes ${formatMoney(q.insurance_cost, q.currency || 'EUR')} shipment insurance` : 'Includes shipment insurance'}
                            >
                              Insured{q.insurance_cost ? ` (+${formatMoney(q.insurance_cost, q.currency || 'EUR')})` : ''}
                            </span>
                          {/if}
                          {#if q.warnings && q.warnings.length > 0}
                            <span
                              class="rounded px-1 py-0.2 text-[9px] font-semibold"
                              style="background: var(--status-warn-bg); color: var(--status-warn-fg);"
                              title={q.warnings.join(' · ')}
                            >
                              Surcharge Applies
                            </span>
                          {/if}
                        </div>
                        <div class="truncate text-[10px]" style="color: var(--text-muted);">
                          {[q.estimated_days, q.reason].filter(Boolean).join(' · ')}
                        </div>
                        {#if q.warnings && q.warnings.length > 0}
                          <div class="mt-0.5 text-[9.5px]" style="color: var(--status-warn-fg);">
                            {q.warnings.join(' · ')}
                          </div>
                        {/if}
                      </td>
                      <td class="whitespace-nowrap px-1.5 py-1.5 text-right">
                        <span class="inline-block rounded px-1.5 py-0.5 text-[9.5px] font-semibold" style={sourceStyle(q.source)}>
                          {sourceLabel(q.source)}
                        </span>
                      </td>
                      <td class="whitespace-nowrap px-2 py-1.5 text-right font-mono font-semibold tabular-nums">
                        <div class="ml-auto w-24">
                          <div
                            class="leading-tight"
                            style={`color: ${costToneColors(classifyCostRatio(q.estimated_cost!, quoteCostStats.minCost)).text};`}
                            title={quoteCostStats.minCost > 0 && q.estimated_cost! > quoteCostStats.minCost
                              ? `${(q.estimated_cost! / quoteCostStats.minCost).toFixed(1)}× cheapest option (${formatMoney(quoteCostStats.minCost, q.currency || 'EUR')})`
                              : 'Cheapest eligible option'}
                          >
                            <DecimalNumber value={formatMoney(q.estimated_cost!, q.currency || 'EUR')} layout={pricedCostLayout} />
                          </div>
                          {#if quoteCostStats.maxCost > 0}
                            <div
                              class="mt-1 h-[2px] w-full overflow-hidden rounded-full"
                              style="background: var(--bg-subtle);"
                              aria-hidden="true"
                            >
                              <div
                                class="h-full rounded-full transition-all"
                                style={`width: ${computeBarPct(q.estimated_cost!, quoteCostStats.maxCost)}%; background: ${costToneColors(classifyCostRatio(q.estimated_cost!, quoteCostStats.minCost)).bar};`}
                              ></div>
                            </div>
                          {/if}
                        </div>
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

          {#if historicalQuotes.length > 0}
            <div class="overflow-x-auto rounded-md border" style="border-color: var(--border-color); background: var(--bg-main); opacity: {loading ? 0.65 : 1};">
              <table class="w-full border-collapse text-[11px]">
                <thead>
                  <tr class="border-b text-[9.5px] uppercase tracking-wide" style="border-color: var(--border-color); color: var(--text-muted); background: var(--bg-subtle);">
                    <th class="py-1 pl-2.5 pr-2 text-left font-semibold">Carrier</th>
                    <th class="py-1 pr-2 text-left font-semibold">Historical Benchmark (Unpriced)</th>
                    <th class="px-1.5 py-1 text-right font-semibold">Source</th>
                    <th class="px-2 py-1 text-right font-semibold">Past Use</th>
                    <th class="py-1 pl-1 pr-2.5 text-right font-semibold"></th>
                  </tr>
                </thead>
                <tbody class="divide-y" style="border-color: var(--border-color);">
                  {#each historicalQuotes as q (`h-${q.carrier}-${q.service_code}-${q.service_name}-${q.source}`)}
                    <tr style="border-color: var(--border-color);">
                      <td class="whitespace-nowrap py-1.5 pl-2.5 pr-2">
                        <CarrierBadge carrier={q.carrier} compact />
                      </td>
                      <td class="w-full max-w-0 py-1.5 pr-2">
                        <div class="flex flex-wrap items-center gap-1.5 font-semibold">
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
                        {#if q.historical_count}
                          <div class="ml-auto w-20">
                            <div class="leading-tight" style="color: var(--text-muted);">{q.historical_count}×</div>
                            {#if quoteCostStats.maxHist > 0}
                              <div
                                class="mt-1 h-[2px] w-full overflow-hidden rounded-full"
                                style="background: var(--bg-subtle);"
                                aria-hidden="true"
                              >
                                <div
                                  class="h-full rounded-full"
                                  style={`width: ${computeBarPct(q.historical_count, quoteCostStats.maxHist)}%; background: #64748B;`}
                                ></div>
                              </div>
                            {/if}
                          </div>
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

        {#if rates.hidden_quotes && rates.hidden_quotes.length > 0}
          <div>
            <button
              type="button"
              onclick={() => (showHidden = !showHidden)}
              class="inline-flex items-center gap-1 text-[10.5px] font-medium underline-offset-2 hover:underline"
              style="color: var(--text-muted);"
            >
              {#if showHidden}
                <ChevronDown class="h-3 w-3" />
                <span>Hide {rates.hidden_quotes.length} filtered / dominated options</span>
              {:else}
                <ChevronRight class="h-3 w-3" />
                <span>Show {rates.hidden_quotes.length} filtered / dominated options</span>
              {/if}
            </button>
            {#if showHidden}
              <div class="mt-1.5 overflow-x-auto rounded-md border opacity-85" style="border-color: var(--border-color); background: var(--bg-main);">
                <table class="w-full border-collapse text-[10.5px]">
                  <thead>
                    <tr class="border-b text-[9px] uppercase tracking-wide" style="border-color: var(--border-color); color: var(--text-muted); background: var(--bg-subtle);">
                      <th class="py-1 pl-2.5 pr-2 text-left font-semibold">Carrier</th>
                      <th class="py-1 pr-2 text-left font-semibold">Filtered Option</th>
                      {#if hasHiddenHistorical}
                        <th class="px-2 py-1 text-right font-semibold">Past Use</th>
                      {/if}
                      <th class="py-1 pl-2 pr-2.5 text-right font-semibold">Cost</th>
                    </tr>
                  </thead>
                  <tbody class="divide-y" style="border-color: var(--border-color);">
                    {#each rates.hidden_quotes as h (`h-${h.carrier}-${h.service_code}-${h.service_name}-${h.source}`)}
                      <tr style="border-color: var(--border-color);">
                        <td class="whitespace-nowrap py-1 pl-2.5 pr-2">
                          <CarrierBadge carrier={h.carrier} compact />
                        </td>
                        <td class="w-full max-w-0 py-1 pr-2">
                          <div class="truncate font-medium" style="color: var(--text-main);">{h.service_name}</div>
                          <div class="truncate text-[9.5px]" style="color: var(--text-muted);">
                            {h.pruned_reason || h.reason}
                          </div>
                        </td>
                        {#if hasHiddenHistorical}
                          <td class="whitespace-nowrap px-2 py-1 text-right font-mono tabular-nums" style="color: var(--text-muted);">
                            {h.estimated_cost === undefined && h.historical_count ? `${h.historical_count}×` : '—'}
                          </td>
                        {/if}
                        <td class="whitespace-nowrap py-1 pl-2 pr-2.5 text-right font-mono tabular-nums" style="color: var(--text-muted);">
                          {#if h.estimated_cost !== undefined}
                            <div class="ml-auto w-24">
                              <div
                                class="leading-tight"
                                style={`color: ${quoteCostStats.minCost > 0 ? costToneColors(classifyCostRatio(h.estimated_cost, quoteCostStats.minCost)).text : 'var(--text-muted)'};`}
                              >
                                <DecimalNumber value={formatMoney(h.estimated_cost, h.currency || 'EUR')} layout={hiddenCostLayout} />
                              </div>
                              {#if quoteCostStats.maxHiddenCost > 0}
                                <div
                                  class="mt-1 h-[2px] w-full overflow-hidden rounded-full"
                                  style="background: var(--bg-subtle);"
                                  aria-hidden="true"
                                >
                                  <div
                                    class="h-full rounded-full"
                                    style={`width: ${computeBarPct(h.estimated_cost, quoteCostStats.maxHiddenCost)}%; background: ${quoteCostStats.minCost > 0 ? costToneColors(classifyCostRatio(h.estimated_cost, quoteCostStats.minCost)).bar : '#64748B'};`}
                                  ></div>
                                </div>
                              {/if}
                            </div>
                          {:else}
                            —
                          {/if}
                        </td>
                      </tr>
                    {/each}
                  </tbody>
                </table>
              </div>
            {/if}
          </div>
        {/if}
      {/if}
    </div>
  {/if}
</div>
