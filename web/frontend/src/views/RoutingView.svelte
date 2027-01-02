<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type Consignment } from '../lib/api';
  import { formatCompany, formatCountry, formatDate, formatState, stateTone } from '../lib/labels';
  import { getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import CarrierBadge from '../lib/components/CarrierBadge.svelte';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    selectedId?: string;
    onSelectId?: (id?: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { selectedId, onSelectId, onNavigate }: Props = $props();

  interface ForwarderSummary {
    id: number;
    company_code: string;
    code: string;
    name: string;
    raw_name?: string;
    carrier?: string;
    account_number?: string;
    tracking_link?: string;
    tariff_count: number;
    zone_count: number;
    shipment_count: number;
  }

  interface ForwarderTariff {
    company_code: string;
    tariff: string;
    zone_count: number;
    cost_count: number;
    shipment_count: number;
  }

  interface ForwarderDetail {
    code: string;
    name: string;
    carrier?: string;
    account_numbers?: string[];
    total_shipments: number;
    total_tariffs: number;
    has_static_rates: boolean;
    records: ForwarderSummary[];
    tariffs: ForwarderTariff[];
    recent_shipments: Consignment[];
  }

  let forwarders = $state<ForwarderSummary[]>([]);
  let companyNames = $state<Record<string, string>>({});
  let loading = $state(false);
  let loadError = $state('');

  let activeDetail = $state<ForwarderDetail | null>(null);
  let loadingDetail = $state(false);
  let detailError = $state('');

  let country = $state('DE');
  let zip = $state('80331');
  let weight = $state('5.5');
  let result = $state<Record<string, unknown> | null>(null);
  let calcError = $state('');

  async function loadForwarders(): Promise<void> {
    loading = true;
    loadError = '';
    try {
      const [list, names] = await Promise.all([
        apiRequest<ForwarderSummary[]>(withVisibilityQuery('/api/forwarders')),
        apiRequest<Record<string, string>>(withVisibilityQuery('/api/companies')).catch(() => ({}))
      ]);
      forwarders = list ?? [];
      companyNames = names ?? {};
    } catch (e) {
      loadError = e instanceof Error ? e.message : 'Failed to load forwarders';
    } finally {
      loading = false;
    }
  }

  async function inspectForwarder(code: string, updateURL = true): Promise<void> {
    const trimmed = code.trim();
    if (!trimmed) return;
    if (updateURL) onSelectId?.(trimmed);
    loadingDetail = true;
    detailError = '';
    try {
      activeDetail = await apiRequest<ForwarderDetail>(
        withVisibilityQuery(`/api/forwarders/${encodeURIComponent(trimmed)}`)
      );
    } catch (e) {
      activeDetail = null;
      detailError = e instanceof Error ? e.message : `Forwarder ${trimmed} not found`;
    } finally {
      loadingDetail = false;
    }
  }

  $effect(() => {
    const target = selectedId?.trim();
    if (!target) {
      if (activeDetail !== null) activeDetail = null;
      return;
    }
    if (activeDetail && activeDetail.code.toLowerCase() === target.toLowerCase()) return;
    void inspectForwarder(target, false);
  });

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      void loadForwarders();
      if (activeDetail) void inspectForwarder(activeDetail.code, false);
    }
    lastIncludeHidden = cur;
  });

  const forwardersTable = $derived<GUITablePayload>({
    version: 1,
    title: 'Configured Forwarders & Service Tariffs',
    columns: [
      { key: 'code', header: 'Code', align: 'left', kind: 'text' },
      { key: 'name', header: 'Forwarder', align: 'left', kind: 'text' },
      { key: 'carrier', header: 'Carrier', align: 'left', kind: 'carrier' },
      { key: 'company', header: 'Sender', align: 'left', kind: 'text' },
      { key: 'account', header: 'Account No.', align: 'left', kind: 'text' },
      { key: 'tariffs', header: 'Tariffs', align: 'right', kind: 'number' },
      { key: 'zones', header: 'Rate Zones', align: 'right', kind: 'number' },
      { key: 'shipments', header: 'Shipments', align: 'right', kind: 'number' }
    ],
    rows: forwarders.map((f) => [
      f.code,
      f.name,
      f.carrier || '—',
      formatCompany(f.company_code, companyNames),
      f.account_number || '—',
      String(f.tariff_count),
      String(f.zone_count),
      String(f.shipment_count)
    ]),
    cellLinks: forwarders.map((f) => [
      f.code ? `/routing/${encodeURIComponent(f.code)}` : '',
      f.code ? `/routing/${encodeURIComponent(f.code)}` : '',
      '',
      '',
      '',
      '',
      '',
      ''
    ]),
    stats: { totalRows: forwarders.length }
  });

  const anyStaticZones = $derived(forwarders.some((f) => f.zone_count > 0));

  async function resolveRoute(): Promise<void> {
    calcError = '';
    result = null;
    try {
      const qs = new URLSearchParams({
        country: country.toUpperCase(),
        zip,
        weight
      });
      result = await apiRequest<Record<string, unknown>>(`/api/routing/resolve?${qs.toString()}`);
    } catch (e) {
      calcError = e instanceof Error ? e.message : 'Routing lookup failed';
    }
  }

  onMount(() => {
    void loadForwarders();
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div>
    <h1 class="text-xl font-bold">Forwarders, Routing &amp; Zone Costs</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Configured carrier forwarders, service tariffs, and optional static freight zone-cost routing.
    </p>
  </div>

  {#if loadError}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {loadError}
    </div>
  {/if}
  {#if detailError}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {detailError}
    </div>
  {/if}

  <TblxTable
    payload={forwardersTable}
    searchPlaceholder="Filter forwarder code, carrier, sender…"
    emptyMessage={loading ? 'Loading forwarders…' : 'No forwarders configured for active senders.'}
    onRowClick={(rowIdx) => {
      const hit = forwarders[rowIdx];
      if (hit) void inspectForwarder(hit.code);
    }}
    {onNavigate}
  />

  <details class="okuri-surface rounded-xl p-4 text-xs" open={anyStaticZones}>
    <summary class="cursor-pointer select-none font-bold">
      Static Route &amp; Zone-Cost Calculator
      {#if !anyStaticZones}
        <span class="ml-2 font-normal" style="color: var(--text-muted);">
          (no static rate zones configured for active senders — carrier rates are contracted externally)
        </span>
      {/if}
    </summary>
    <div class="mt-3 flex flex-wrap items-end gap-3">
      <div>
        <label class="mb-1 block text-xs font-medium" for="rt-country">Country (ISO2)</label>
        <input id="rt-country" type="text" maxlength={2} bind:value={country} class="w-24 uppercase" />
      </div>
      <div>
        <label class="mb-1 block text-xs font-medium" for="rt-zip">Postal Code</label>
        <input id="rt-zip" type="text" bind:value={zip} class="w-32" />
      </div>
      <div>
        <label class="mb-1 block text-xs font-medium" for="rt-weight">Gross Weight (kg)</label>
        <input id="rt-weight" type="text" bind:value={weight} class="w-32" />
      </div>
      <button
        type="button"
        onclick={resolveRoute}
        class="rounded-md px-4 py-1.5 text-xs font-semibold text-white"
        style="background: var(--accent-strong);"
      >
        Resolve Route
      </button>
    </div>

    {#if calcError}
      <div class="mt-3 rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
        {calcError}
      </div>
    {/if}
    {#if result}
      <pre class="mt-3 overflow-x-auto rounded-lg p-3 font-mono text-xs" style="background: var(--bg-card);">{JSON.stringify(result, null, 2)}</pre>
    {/if}
  </details>
</div>

<DetailPane
  title={activeDetail ? `${activeDetail.name} (${activeDetail.code})` : 'Forwarder'}
  open={activeDetail !== null || loadingDetail}
  onClose={() => {
    activeDetail = null;
    onSelectId?.(undefined);
  }}
>
  {#if loadingDetail}
    <p class="text-xs" style="color: var(--text-muted);">Loading forwarder details…</p>
  {:else if activeDetail}
    <div class="space-y-4 text-xs">
      <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="mb-2 flex items-center justify-between gap-2 border-b pb-1.5" style="border-color: var(--border-color);">
          <div class="font-bold text-sm">
            {activeDetail.name} <span class="select-text font-mono text-xs" style="color: var(--text-muted);">({activeDetail.code})</span>
          </div>
          {#if activeDetail.carrier}
            <CarrierBadge carrier={activeDetail.carrier} />
          {/if}
        </div>
        <dl class="grid grid-cols-2 gap-x-6 gap-y-1.5 text-[11px]">
          <div class="flex items-baseline justify-between gap-2">
            <dt style="color: var(--text-muted);">Shipments</dt>
            <dd class="font-mono font-semibold tabular-nums">{activeDetail.total_shipments.toLocaleString()}</dd>
          </div>
          <div class="flex items-baseline justify-between gap-2">
            <dt style="color: var(--text-muted);">Service Tariffs</dt>
            <dd class="font-mono font-semibold tabular-nums">{activeDetail.total_tariffs}</dd>
          </div>
          <div class="flex items-baseline justify-between gap-2">
            <dt style="color: var(--text-muted);">Static Rate Cards</dt>
            <dd class="font-semibold">{activeDetail.has_static_rates ? 'Configured' : 'Contracted externally'}</dd>
          </div>
          {#if activeDetail.account_numbers && activeDetail.account_numbers.length > 0}
            <div class="flex items-baseline justify-between gap-2">
              <dt style="color: var(--text-muted);">Account No.</dt>
              <dd class="select-text font-mono font-semibold">{activeDetail.account_numbers.join(', ')}</dd>
            </div>
          {/if}
        </dl>
      </div>

      <div>
        <h3 class="mb-1.5 text-xs font-bold uppercase" style="color: var(--text-muted);">
          Configured Service Tariffs ({activeDetail.tariffs.length})
        </h3>
        {#if activeDetail.tariffs.length === 0}
          <p style="color: var(--text-muted);">No service tariffs configured.</p>
        {:else}
          <div class="overflow-x-auto rounded-lg border" style="border-color: var(--border-color); background: var(--bg-card);">
            <table class="w-full border-collapse text-[11px]">
              <thead>
                <tr class="border-b text-[10px] uppercase" style="border-color: var(--border-color); color: var(--text-muted);">
                  <th class="px-2.5 py-1.5 text-left font-semibold">Tariff / Service</th>
                  <th class="px-2 py-1.5 text-left font-semibold">Sender</th>
                  <th class="px-2.5 py-1.5 text-right font-semibold">Shipments</th>
                </tr>
              </thead>
              <tbody class="divide-y" style="border-color: var(--border-color);">
                {#each activeDetail.tariffs as tr}
                  <tr style="border-color: var(--border-color);">
                    <td class="px-2.5 py-1.5 font-medium">{tr.tariff}</td>
                    <td class="whitespace-nowrap px-2 py-1.5 font-mono text-[10px]" style="color: var(--text-muted);">
                      {formatCompany(tr.company_code, companyNames)}
                    </td>
                    <td class="whitespace-nowrap px-2.5 py-1.5 text-right font-mono tabular-nums">
                      {tr.shipment_count > 0 ? tr.shipment_count.toLocaleString() : '—'}
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>

      <div>
        <h3 class="mb-1.5 text-xs font-bold uppercase" style="color: var(--text-muted);">
          Recent Shipments ({activeDetail.recent_shipments.length})
        </h3>
        {#if activeDetail.recent_shipments.length === 0}
          <p style="color: var(--text-muted);">No shipments linked to this forwarder.</p>
        {:else}
          <ul class="divide-y overflow-hidden rounded-lg border" style="border-color: var(--border-color); background: var(--bg-card);">
            {#each activeDetail.recent_shipments as s}
              <li class="flex items-center justify-between gap-2 px-2.5 py-1.5" style="border-color: var(--border-color);">
                <span class="flex min-w-0 items-center gap-2">
                  <a
                    href={`/consignments/${s.id}`}
                    onclick={(e) => {
                      if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                        e.preventDefault();
                        onNavigate?.('consignments', String(s.id));
                      }
                    }}
                    class="select-text shrink-0 font-mono font-bold underline-offset-2 hover:underline"
                    style="color: var(--accent);"
                  >
                    #{s.consignment_number}
                  </a>
                  <StatusBadge label={formatState(s.effective_state || s.state)} tone={stateTone(s.effective_state || s.state)} />
                  <span class="truncate text-[11px]" style="color: var(--text-muted);">
                    {s.recipient_name || formatCountry(s.destination_country)}
                  </span>
                </span>
                <span class="shrink-0 whitespace-nowrap font-mono text-[10px] tabular-nums" style="color: var(--text-muted);">
                  {formatDate(s.consignment_date)}
                </span>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>
