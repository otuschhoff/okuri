<script lang="ts">
  import { onMount } from 'svelte';
  import { AlertTriangle, CheckCircle2 } from '@lucide/svelte';
  import { apiRequest, type CarrierEvent } from '../lib/api';
  import { formatCountry, formatState } from '../lib/labels';
  import CountryFlag from '../lib/components/CountryFlag.svelte';
  import { t } from '../lib/i18n.svelte';
  import { appendVisibilityParam, getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import CarrierBadge from '../lib/components/CarrierBadge.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import PieChart from '../lib/components/PieChart.svelte';
  import StackedTimelineChart, { type TimelinePoint } from '../lib/components/StackedTimelineChart.svelte';
  import MultiFilterPicker from '../lib/components/MultiFilterPicker.svelte';

  interface Props {
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { onNavigate }: Props = $props();

  interface TrackingException {
    tracking_id: string;
    carrier: string;
    consignment_id: number;
    consignment_number: number;
    recipient_id?: number;
    recipient_name?: string;
    destination_country?: string;
    category: string;
    severity: string;
    latest_status: string;
    days_since_last_scan: number;
    detail: string;
  }

  interface TrackingExceptionsResp {
    items: TrackingException[];
    counts: {
      total: number;
      customs_hold: number;
      delivery_exception: number;
      returned: number;
      stalled: number;
    };
  }

  type ChartMode = 'bars' | 'pie';
  type CardKey = 'state' | 'company' | 'country';
  const CHART_MODES_KEY = 'okuri_dashboard_chart_modes_v2';

  interface CountBucket {
    code: string;
    name?: string;
    count: number;
  }

  interface DashboardStats {
    total_consignments: number;
    by_state: CountBucket[];
    by_company: CountBucket[];
    by_country: CountBucket[];
  }

  let stats = $state<DashboardStats | null>(null);
  let timeline = $state<TimelinePoint[]>([]);
  let tlCountries = $state<string[]>([]);
  let tlStates = $state<string[]>([]);
  let carrierEvents = $state<CarrierEvent[]>([]);
  let exceptionsResp = $state<TrackingExceptionsResp | null>(null);
  let sseMessages = $state<string[]>([]);
  let cardModes = $state<Record<CardKey, ChartMode>>({
    state: 'pie',
    company: 'pie',
    country: 'pie'
  });
  let loading = $state(true);
  let error = $state('');

  function setCardMode(card: CardKey, mode: ChartMode): void {
    cardModes = { ...cardModes, [card]: mode };
    try {
      localStorage.setItem(CHART_MODES_KEY, JSON.stringify(cardModes));
    } catch {
      // Ignore storage errors.
    }
  }

  function pct(count: number, total: number): number {
    if (total <= 0) return 0;
    return Math.min(100, Math.round((count / total) * 100));
  }

  async function loadTimeline(): Promise<void> {
    const qs = appendVisibilityParam(new URLSearchParams());
    if (tlCountries.length > 0) qs.set('country', tlCountries.join(','));
    if (tlStates.length > 0) qs.set('state', tlStates.join(','));
    try {
      const url = qs.toString() ? `/api/dashboard/timeline?${qs.toString()}` : '/api/dashboard/timeline';
      timeline = (await apiRequest<TimelinePoint[]>(url)) ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load timeline';
    }
  }

  async function load(): Promise<void> {
    loading = true;
    error = '';
    try {
      const [sResp, evResp, excResp] = await Promise.all([
        apiRequest<DashboardStats>(withVisibilityQuery('/api/dashboard/stats')),
        apiRequest<CarrierEvent[]>('/api/carrier/events?limit=20'),
        apiRequest<TrackingExceptionsResp>(withVisibilityQuery('/api/tracking-ids/exceptions?limit=10')).catch(() => null)
      ]);
      stats = sResp;
      carrierEvents = evResp ?? [];
      exceptionsResp = excResp;
      await loadTimeline();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load dashboard';
    } finally {
      loading = false;
    }
  }

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      void load();
    }
    lastIncludeHidden = cur;
  });

  onMount(() => {
    try {
      const raw = localStorage.getItem(CHART_MODES_KEY);
      if (raw) {
        const parsed = JSON.parse(raw) as Partial<Record<CardKey, ChartMode>>;
        cardModes = {
          state: parsed.state === 'bars' ? 'bars' : 'pie',
          company: parsed.company === 'bars' ? 'bars' : 'pie',
          country: parsed.country === 'bars' ? 'bars' : 'pie'
        };
      }
    } catch {
      // Ignore storage errors.
    }
    void load();
    if (typeof EventSource === 'undefined') return;
    const es = new EventSource('/api/events');
    es.addEventListener('carrier', (ev) => {
      const data = (ev as MessageEvent<string>).data;
      sseMessages = [data, ...sseMessages].slice(0, 10);
    });
    return () => es.close();
  });

  const timelineStateOptions = $derived(
    (stats?.by_state ?? [])
      .filter((b) => b.code !== '')
      .map((b) => ({ value: b.code, label: formatState(b.code) }))
  );

  const timelineCountryOptions = $derived(
    (stats?.by_country ?? [])
      .filter((b) => b.code !== '')
      .map((b) => ({ value: b.code, label: formatCountry(b.code) }))
  );
</script>

<div class="space-y-6">
  <div class="flex items-center justify-between">
    <div>
      <h1 class="text-xl font-bold">{t('dashboard.title')}</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        {t('dashboard.subtitle')}
      </p>
    </div>
    <button
      type="button"
      onclick={load}
      class="rounded-md border px-3 py-1.5 text-xs font-semibold"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      {t('common.refresh')}
    </button>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <div class="grid grid-cols-1 gap-4 sm:grid-cols-4">
    <div class="okuri-card rounded-xl p-4">
      <div class="text-xs font-medium" style="color: var(--text-muted);">{t('dashboard.totalConsignments')}</div>
      <div class="mt-1 text-2xl font-bold">{loading ? '…' : (stats?.total_consignments ?? 0).toLocaleString()}</div>
    </div>
    {#each (stats?.by_state ?? []).slice(0, 3) as st}
      <div class="okuri-card rounded-xl p-4">
        <div class="text-xs font-medium" style="color: var(--text-muted);">{formatState(st.code)}</div>
        <div class="mt-1 text-2xl font-bold">{st.count.toLocaleString()}</div>
      </div>
    {/each}
  </div>

  {#if exceptionsResp}
    {#if exceptionsResp.items.length === 0}
      <div
        class="flex items-center justify-between gap-2 rounded-xl border px-4 py-2.5 text-xs"
        style="background: var(--status-ok-bg); color: var(--status-ok-fg); border-color: var(--status-ok-fg);"
      >
        <span class="inline-flex items-center gap-2 font-medium">
          <CheckCircle2 class="h-4 w-4 shrink-0" />
          <span>All active parcels progressing normally — 0 carrier exceptions or stalled shipments.</span>
        </span>
      </div>
    {:else}
      <section
        class="rounded-xl border p-4 text-xs"
        style="background: var(--bg-main); border-color: var(--status-warn-fg);"
      >
        <div class="mb-2.5 flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <AlertTriangle class="h-4 w-4" style="color: var(--status-warn-fg);" />
            <h2 class="text-sm font-bold">
              Attention Needed — Carrier Exceptions ({exceptionsResp.counts.total})
            </h2>
          </div>
          <a
            href="/tracking-ids"
            onclick={(e) => {
              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate) {
                e.preventDefault();
                onNavigate('tracking-ids');
              }
            }}
            class="text-xs font-semibold underline-offset-2 hover:underline"
            style="color: var(--accent);"
          >
            Inspect in Tracking IDs →
          </a>
        </div>
        <div class="overflow-x-auto rounded-lg border" style="border-color: var(--border-color); background: var(--bg-card);">
          <table class="w-full border-collapse text-[11px]">
            <tbody class="divide-y" style="border-color: var(--border-color);">
              {#each exceptionsResp.items as ex (ex.tracking_id)}
                <tr style="border-color: var(--border-color);">
                  <td class="whitespace-nowrap py-1.5 pl-2.5 pr-2">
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
                    <a
                      href={`/tracking-ids/${encodeURIComponent(ex.tracking_id)}`}
                      onclick={(e) => {
                        if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate) {
                          e.preventDefault();
                          onNavigate('tracking-ids', ex.tracking_id);
                        }
                      }}
                      class="underline-offset-2 hover:underline"
                      style="color: var(--accent);"
                    >
                      {ex.tracking_id}
                    </a>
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
                  <td class="whitespace-nowrap py-1.5 pl-2 pr-2.5 text-right font-mono text-[10px]" style="color: var(--text-muted);">
                    {ex.recipient_name || ex.destination_country || '—'}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>
    {/if}
  {/if}

  {#if stats}
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-3">
      <section class="okuri-surface rounded-xl p-4">
        <div class="mb-3 flex items-center justify-between">
          <h2 class="text-sm font-bold">{t('dashboard.byState')}</h2>
          <div class="inline-flex rounded border p-0.5 text-[11px] font-semibold" style="border-color: var(--border-color); background: var(--bg-card);">
            <button type="button" onclick={() => setCardMode('state', 'pie')} class="rounded px-2 py-0.5" style={cardModes.state === 'pie' ? 'background: var(--accent-strong); color: #ffffff;' : 'color: var(--text-muted);'}>{t('common.pie')}</button>
            <button type="button" onclick={() => setCardMode('state', 'bars')} class="rounded px-2 py-0.5" style={cardModes.state === 'bars' ? 'background: var(--accent-strong); color: #ffffff;' : 'color: var(--text-muted);'}>{t('common.bars')}</button>
          </div>
        </div>
        {#if cardModes.state === 'pie'}
          <PieChart
            total={stats.total_consignments}
            slices={stats.by_state.map((b) => ({ label: formatState(b.code), value: b.count }))}
          />
        {:else}
          <div class="space-y-2 text-xs">
            {#each stats.by_state as b}
              <div>
                <div class="mb-0.5 flex justify-between">
                  <span>{formatState(b.code)}</span>
                  <span class="font-mono font-semibold">{b.count.toLocaleString()}</span>
                </div>
                <div class="h-2 w-full overflow-hidden rounded-full" style="background: var(--bg-card);">
                  <div class="h-full rounded-full" style="width: {pct(b.count, stats.total_consignments)}%; background: #5B84B1;"></div>
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </section>

      <section class="okuri-surface rounded-xl p-4">
        <div class="mb-3 flex items-center justify-between">
          <h2 class="text-sm font-bold">{t('dashboard.byCompany')}</h2>
          <div class="inline-flex rounded border p-0.5 text-[11px] font-semibold" style="border-color: var(--border-color); background: var(--bg-card);">
            <button type="button" onclick={() => setCardMode('company', 'pie')} class="rounded px-2 py-0.5" style={cardModes.company === 'pie' ? 'background: var(--accent-strong); color: #ffffff;' : 'color: var(--text-muted);'}>{t('common.pie')}</button>
            <button type="button" onclick={() => setCardMode('company', 'bars')} class="rounded px-2 py-0.5" style={cardModes.company === 'bars' ? 'background: var(--accent-strong); color: #ffffff;' : 'color: var(--text-muted);'}>{t('common.bars')}</button>
          </div>
        </div>
        {#if cardModes.company === 'pie'}
          <PieChart
            total={stats.total_consignments}
            slices={stats.by_company.map((b) => ({ label: b.name ? `${b.name} (${b.code})` : b.code, value: b.count }))}
          />
        {:else}
          <div class="space-y-2 text-xs">
            {#each stats.by_company as b}
              <div>
                <div class="mb-0.5 flex justify-between gap-2">
                  <span class="truncate">{b.name ? `${b.name} (${b.code})` : b.code}</span>
                  <span class="font-mono font-semibold">{b.count.toLocaleString()}</span>
                </div>
                <div class="h-2 w-full overflow-hidden rounded-full" style="background: var(--bg-card);">
                  <div class="h-full rounded-full" style="width: {pct(b.count, stats.total_consignments)}%; background: #C98A3E;"></div>
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </section>

      <section class="okuri-surface rounded-xl p-4">
        <div class="mb-3 flex items-center justify-between">
          <h2 class="text-sm font-bold">{t('dashboard.topDestinations')}</h2>
          <div class="inline-flex rounded border p-0.5 text-[11px] font-semibold" style="border-color: var(--border-color); background: var(--bg-card);">
            <button type="button" onclick={() => setCardMode('country', 'pie')} class="rounded px-2 py-0.5" style={cardModes.country === 'pie' ? 'background: var(--accent-strong); color: #ffffff;' : 'color: var(--text-muted);'}>{t('common.pie')}</button>
            <button type="button" onclick={() => setCardMode('country', 'bars')} class="rounded px-2 py-0.5" style={cardModes.country === 'bars' ? 'background: var(--accent-strong); color: #ffffff;' : 'color: var(--text-muted);'}>{t('common.bars')}</button>
          </div>
        </div>
        {#if cardModes.country === 'pie'}
          <PieChart
            total={stats.total_consignments}
            slices={stats.by_country.slice(0, 8).map((b) => ({ label: formatCountry(b.code), value: b.count }))}
          />
        {:else}
          <div class="space-y-2 text-xs">
            {#each stats.by_country.slice(0, 8) as b}
              <div>
                <div class="mb-0.5 flex justify-between gap-2">
                  <span class="inline-flex min-w-0 items-center gap-1.5">
                    <CountryFlag country={b.code} width={15} />
                    <span class="truncate">{formatCountry(b.code)}</span>
                  </span>
                  <span class="font-mono font-semibold">{b.count.toLocaleString()}</span>
                </div>
                <div class="h-2 w-full overflow-hidden rounded-full" style="background: var(--bg-card);">
                  <div class="h-full rounded-full" style="width: {pct(b.count, stats.total_consignments)}%; background: #5A9A78;"></div>
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </section>
    </div>

    <section class="okuri-surface space-y-3 rounded-xl p-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 class="text-sm font-bold">{t('dashboard.timelineTitle')}</h2>
          <p class="text-[11px]" style="color: var(--text-muted);">
            {t('dashboard.timelineSubtitle')}
          </p>
        </div>
        {#if tlCountries.length > 0 || tlStates.length > 0}
          <button
            type="button"
            onclick={() => {
              tlCountries = [];
              tlStates = [];
              void loadTimeline();
            }}
            class="rounded border px-2 py-1 text-xs"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            {t('dashboard.clearTimeline')}
          </button>
        {/if}
      </div>

      <div class="space-y-2">
        <MultiFilterPicker
          label="State"
          options={timelineStateOptions}
          selected={tlStates}
          onChange={(next) => {
            tlStates = next;
            void loadTimeline();
          }}
        />
        <MultiFilterPicker
          label="Country"
          options={timelineCountryOptions}
          selected={tlCountries}
          onChange={(next) => {
            tlCountries = next;
            void loadTimeline();
          }}
        />
      </div>

      <StackedTimelineChart points={timeline} />
    </section>
  {/if}

  <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
    <section class="okuri-surface rounded-xl p-4">
      <h2 class="mb-3 text-sm font-bold">{t('dashboard.recentCarrier')}</h2>
      {#if carrierEvents.length === 0}
        <p class="text-xs" style="color: var(--text-muted);">{t('dashboard.noCarrierEvents')}</p>
      {:else}
        <ul
          class="divide-y overflow-hidden rounded-lg border text-xs"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          {#each carrierEvents as ev}
            <li
              class="flex items-center justify-between gap-2 px-2.5 py-1.5"
              style="border-color: var(--border-color);"
            >
              <span class="min-w-0 truncate">
                <span class="font-semibold">{ev.carrier}</span> · {ev.command}
                {#if ev.tracking_number}
                  <span class="ml-1 font-mono">{ev.tracking_number}</span>
                {/if}
              </span>
              <StatusBadge
                label={ev.status}
                tone={ev.status === 'succeeded' ? 'ok' : ev.status === 'failed' ? 'err' : 'warn'}
              />
            </li>
          {/each}
        </ul>
      {/if}
    </section>

    <section class="okuri-surface rounded-xl p-4">
      <h2 class="mb-3 text-sm font-bold">{t('dashboard.liveSSE')}</h2>
      {#if sseMessages.length === 0}
        <p class="text-xs" style="color: var(--text-muted);">{t('dashboard.listeningSSE')}</p>
      {:else}
        <ul class="space-y-1.5 font-mono text-xs">
          {#each sseMessages as msg}
            <li class="truncate rounded p-1.5" style="background: var(--bg-card);">{msg}</li>
          {/each}
        </ul>
      {/if}
    </section>
  </div>
</div>
