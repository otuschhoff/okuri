<script lang="ts">
  import { onMount } from 'svelte';
  import { Box, ExternalLink, Search, X } from '@lucide/svelte';
  import { apiRequest } from '../lib/api';
  import { formatCountry, formatNumber, formatState, stateTone } from '../lib/labels';
  import {
    countHandlingUnits,
    formatDimensionsMM,
    formatWeightKg,
    totalGrossWeightKg,
    type HandlingUnitRow,
    type PackingNode,
    type PackingSummary,
    type PackingTypeSummary
  } from '../lib/packing';
  import { appendVisibilityParam, getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import PackingTree from '../lib/components/PackingTree.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    selectedId?: string;
    onSelectId?: (id?: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { selectedId, onSelectId, onNavigate }: Props = $props();

  const PAGE_SIZE = 50;

  let summary = $state<PackingSummary>({
    types: [],
    total_units: 0,
    total_shipments: 0,
    total_gross_weight_kg: 0
  });
  let units = $state<HandlingUnitRow[]>([]);
  let totalUnits = $state(0);
  let loadingSummary = $state(false);
  let loadingUnits = $state(false);
  let error = $state('');

  let search = $state('');
  let selectedPackageType = $state('');
  let offset = $state(0);

  // Slide-over tree drawer state
  let activeOwnerGUID = $state('');
  let activeRow = $state<HandlingUnitRow | null>(null);
  let activeNodes = $state<PackingNode[]>([]);
  let loadingTree = $state(false);
  let treeError = $state('');

  const catalogPayload = $derived.by<GUITablePayload>(() => ({
    version: 1,
    title: 'Packaging Types Catalog',
    columns: [
      { key: 'package_type', header: 'Packaging Type', align: 'left', kind: 'package' },
      { key: 'unit_count', header: 'Handling Units', align: 'right', kind: 'number' },
      { key: 'shipment_count', header: 'Shipments', align: 'right', kind: 'number' },
      { key: 'avg_dims', header: 'Avg Dimensions', align: 'right', kind: 'text' },
      { key: 'avg_gross', header: 'Avg Weight', align: 'right', kind: 'text' },
      { key: 'total_gross', header: 'Total Weight', align: 'right', kind: 'text' },
      { key: 'last_used', header: 'Last Used', align: 'right', kind: 'date' }
    ],
    rows: summary.types.map((t: PackingTypeSummary) => [
      t.package_type,
      t.unit_count.toLocaleString(),
      t.shipment_count.toLocaleString(),
      formatDimensionsMM(t.avg_length_mm, t.avg_width_mm, t.avg_height_mm) || '—',
      t.avg_gross_weight_kg > 0 ? `${formatNumber(t.avg_gross_weight_kg, 2)} kg` : '—',
      t.total_gross_weight_kg > 0 ? `${formatNumber(t.total_gross_weight_kg, 1)} kg` : '—',
      t.last_used_date || '—'
    ]),
    cellTones: summary.types.map((t: PackingTypeSummary) => [
      selectedPackageType === t.package_type ? 'info' : 'emphasis',
      '',
      '',
      'muted',
      '',
      'muted',
      'muted'
    ]),
    stats: { totalRows: summary.types.length }
  }));

  const unitsPayload = $derived.by<GUITablePayload>(() => ({
    version: 1,
    title: 'Handling Units',
    columns: [
      { key: 'shipment', header: 'Shipment', align: 'left', kind: 'text' },
      { key: 'date', header: 'Date', align: 'right', kind: 'date' },
      { key: 'package', header: 'Handling Unit', align: 'left', kind: 'package' },
      { key: 'dims', header: 'Dimensions', align: 'right', kind: 'text' },
      { key: 'weight', header: 'Gross Weight', align: 'right', kind: 'text' },
      { key: 'contents', header: 'Contents', align: 'left', kind: 'text' },
      { key: 'tracking', header: 'Parcel Tracking', align: 'left', kind: 'text' },
      { key: 'recipient', header: 'Recipient', align: 'left', kind: 'text' }
    ],
    rows: units.map((u: HandlingUnitRow) => [
      `#${u.consignment_number}`,
      u.consignment_date ? u.consignment_date.slice(0, 10) : '—',
      u.description && u.description !== u.package_type ? `${u.description} (${u.package_type})` : u.package_type || '—',
      formatDimensionsMM(u.length, u.width, u.height) || '—',
      formatWeightKg(u.gross_weight) || '—',
      u.packed_parts_summary
        ? u.packed_parts_summary
        : u.packed_item_count > 0
          ? `${u.packed_item_count} item${u.packed_item_count === 1 ? '' : 's'}`
          : '—',
      u.tracking_number || (u.nve ? `NVE ${u.nve}` : '—'),
      u.recipient_name || formatCountry(u.destination_country)
    ]),
    cellPackageTypes: units.map((u: HandlingUnitRow) => [
      '',
      '',
      u.package_type || u.description || '',
      '',
      '',
      '',
      '',
      ''
    ]),
    cellLinks: units.map((u: HandlingUnitRow) => [
      `/shipments/${u.consignment_id}`,
      '',
      u.owner_guid ? `/packing/${encodeURIComponent(u.owner_guid)}` : '',
      '',
      '',
      '',
      u.tracking_number ? `/tracking-ids/${encodeURIComponent(u.tracking_number)}` : '',
      u.recipient_id
        ? `/customers/${u.recipient_id}`
        : u.recipient_name
          ? `/customers/${encodeURIComponent(u.recipient_name)}`
          : ''
    ]),
    stats: { totalRows: totalUnits }
  }));

  const hasMore = $derived(offset + units.length < totalUnits);
  const drawerUnitCount = $derived(countHandlingUnits(activeNodes));
  const drawerTotalKg = $derived(totalGrossWeightKg(activeNodes));

  async function loadSummary(): Promise<void> {
    loadingSummary = true;
    try {
      const resp = await apiRequest<PackingSummary>(withVisibilityQuery('/api/packing/summary'));
      summary = resp ?? { types: [], total_units: 0, total_shipments: 0, total_gross_weight_kg: 0 };
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load packaging catalog';
    } finally {
      loadingSummary = false;
    }
  }

  async function loadUnits(resetOffset = true): Promise<void> {
    if (resetOffset) offset = 0;
    loadingUnits = true;
    error = '';
    try {
      const qs = appendVisibilityParam(
        new URLSearchParams({
          limit: String(PAGE_SIZE),
          offset: String(offset)
        })
      );
      if (search.trim()) qs.set('q', search.trim());
      if (selectedPackageType.trim()) qs.set('package_type', selectedPackageType.trim());
      const resp = await apiRequest<{ items: HandlingUnitRow[]; total: number }>(`/api/packing/units?${qs.toString()}`);
      units = resp?.items ?? [];
      totalUnits = resp?.total ?? 0;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load handling units';
      units = [];
      totalUnits = 0;
    } finally {
      loadingUnits = false;
    }
  }

  async function inspectOwner(ownerGUID: string, row: HandlingUnitRow | null, updateURL = true): Promise<void> {
    const clean = ownerGUID.trim();
    if (!clean) return;
    activeOwnerGUID = clean;
    activeRow = row;
    if (updateURL) onSelectId?.(clean);
    activeNodes = [];
    treeError = '';
    loadingTree = true;
    try {
      const nodes = await apiRequest<PackingNode[]>(`/api/packing/${encodeURIComponent(clean)}`);
      activeNodes = nodes ?? [];
    } catch (e) {
      treeError = e instanceof Error ? e.message : 'Failed to load handling-unit tree';
    } finally {
      loadingTree = false;
    }
  }

  function closeDrawer(): void {
    activeOwnerGUID = '';
    activeRow = null;
    activeNodes = [];
    treeError = '';
    onSelectId?.(undefined);
  }

  function togglePackageType(pkgType: string): void {
    selectedPackageType = selectedPackageType === pkgType ? '' : pkgType;
    void loadUnits(true);
  }

  let searchTimer: ReturnType<typeof setTimeout> | null = null;
  function onSearchInput(): void {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      void loadUnits(true);
    }, 220);
  }

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      void loadSummary();
      void loadUnits(true);
    }
    lastIncludeHidden = cur;
  });

  $effect(() => {
    const target = selectedId?.trim();
    if (!target) {
      if (activeOwnerGUID) {
        activeOwnerGUID = '';
        activeRow = null;
        activeNodes = [];
      }
      return;
    }
    if (target.toLowerCase() === activeOwnerGUID.toLowerCase()) return;
    const match = units.find((u) => u.owner_guid.toLowerCase() === target.toLowerCase()) ?? null;
    void inspectOwner(target, match, false);
  });

  onMount(() => {
    void loadSummary();
    void loadUnits(true);
  });
</script>

<div class="space-y-5">
  <div class="flex flex-wrap items-start justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">Packing &amp; Handling Units</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        Physical parcels, packaging types, dimensions, weights, per-box tracking numbers, and packed contents across shipments.
      </p>
    </div>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <!-- KPI strip -->
  <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
    <div class="okuri-surface rounded-xl p-3.5">
      <div class="text-[11px] font-semibold uppercase" style="color: var(--text-muted);">Packaging Types</div>
      <div class="mt-1 font-mono text-xl font-bold tabular-nums">{summary.types.length.toLocaleString()}</div>
    </div>
    <div class="okuri-surface rounded-xl p-3.5">
      <div class="text-[11px] font-semibold uppercase" style="color: var(--text-muted);">Handling Units</div>
      <div class="mt-1 font-mono text-xl font-bold tabular-nums">{summary.total_units.toLocaleString()}</div>
    </div>
    <div class="okuri-surface rounded-xl p-3.5">
      <div class="text-[11px] font-semibold uppercase" style="color: var(--text-muted);">Packed Shipments</div>
      <div class="mt-1 font-mono text-xl font-bold tabular-nums">{summary.total_shipments.toLocaleString()}</div>
    </div>
    <div class="okuri-surface rounded-xl p-3.5">
      <div class="text-[11px] font-semibold uppercase" style="color: var(--text-muted);">Total Gross Weight</div>
      <div class="mt-1 font-mono text-xl font-bold tabular-nums">
        {formatNumber(summary.total_gross_weight_kg, 1)} kg
      </div>
    </div>
  </div>

  <!-- Packaging Types Catalog -->
  <section class="space-y-2">
    <div class="flex items-center justify-between gap-2">
      <h2 class="text-xs font-bold uppercase tracking-wide" style="color: var(--text-muted);">
        Packaging Types Catalog ({summary.types.length})
      </h2>
      {#if selectedPackageType}
        <button
          type="button"
          onclick={() => togglePackageType(selectedPackageType)}
          class="inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-semibold"
          style="border-color: var(--accent); color: var(--accent); background: var(--bg-card);"
        >
          <span>Filter: {selectedPackageType}</span>
          <X class="h-3 w-3" />
        </button>
      {:else}
        <span class="text-[11px]" style="color: var(--text-muted);">Click a packaging type to filter parcels below</span>
      {/if}
    </div>

    {#if loadingSummary && summary.types.length === 0}
      <div class="okuri-surface rounded-xl p-4 text-xs" style="color: var(--text-muted);">Loading packaging catalog…</div>
    {:else if summary.types.length === 0}
      <div class="okuri-surface rounded-xl p-4 text-xs" style="color: var(--text-muted);">No packaging types recorded.</div>
    {:else}
      <TblxTable
        payload={catalogPayload}
        searchPlaceholder="Filter packaging types…"
        emptyMessage="No packaging types recorded."
        onRowClick={(rowIdx) => {
          const hit = summary.types[rowIdx];
          if (hit?.package_type) togglePackageType(hit.package_type);
        }}
      />
    {/if}
  </section>

  <!-- Handling Units List -->
  <section class="space-y-2.5">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <h2 class="text-xs font-bold uppercase tracking-wide" style="color: var(--text-muted);">
          Handling Units ({totalUnits.toLocaleString()})
        </h2>
        {#if selectedPackageType}
          <span
            class="rounded-full px-2 py-0.5 text-[10.5px] font-semibold"
            style="background: var(--bg-subtle); color: var(--accent);"
          >
            {selectedPackageType}
          </span>
        {/if}
      </div>
      <div class="relative flex items-center gap-2">
        <div class="relative">
          <Search class="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2" style="color: var(--text-muted);" />
          <input
            type="search"
            bind:value={search}
            oninput={onSearchInput}
            placeholder="Shipment #, box, part, tracking…"
            class="w-64 pl-8 text-xs"
          />
        </div>
      </div>
    </div>

    {#if loadingUnits && units.length === 0}
      <div class="okuri-surface rounded-xl p-4 text-xs" style="color: var(--text-muted);">Loading handling units…</div>
    {:else if units.length === 0}
      <div class="okuri-surface rounded-xl p-4 text-xs" style="color: var(--text-muted);">
        No handling units match the current filter.
      </div>
    {:else}
      <TblxTable
        payload={unitsPayload}
        searchPlaceholder="Filter visible page…"
        emptyMessage="No handling units match the current filter."
        onRowClick={(rowIdx) => {
          const hit = units[rowIdx];
          if (hit) void inspectOwner(hit.owner_guid, hit);
        }}
        onCellLinkClick={(_href, rowIdx, colKey) => {
          const hit = units[rowIdx];
          if (!hit) return;
          if (colKey === 'package') {
            void inspectOwner(hit.owner_guid, hit);
            return;
          }
          if (!onNavigate) return;
          if (colKey === 'shipment') onNavigate('consignments', String(hit.consignment_id));
          else if (colKey === 'tracking' && hit.tracking_number) onNavigate('tracking-ids', hit.tracking_number);
          else if (colKey === 'recipient' && (hit.recipient_id || hit.recipient_name)) {
            onNavigate('customers', hit.recipient_id ? String(hit.recipient_id) : hit.recipient_name);
          }
        }}
      />
      <div class="flex items-center justify-between text-xs" style="color: var(--text-muted);">
        <span>
          Showing {offset + 1}–{Math.min(offset + units.length, totalUnits)} of {totalUnits.toLocaleString()}
        </span>
        <div class="flex items-center gap-2">
          <button
            type="button"
            disabled={offset === 0 || loadingUnits}
            onclick={() => {
              offset = Math.max(0, offset - PAGE_SIZE);
              void loadUnits(false);
            }}
            class="rounded border px-2.5 py-1 text-xs font-semibold disabled:opacity-40"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            Previous
          </button>
          <button
            type="button"
            disabled={!hasMore || loadingUnits}
            onclick={() => {
              offset += PAGE_SIZE;
              void loadUnits(false);
            }}
            class="rounded border px-2.5 py-1 text-xs font-semibold disabled:opacity-40"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            Next
          </button>
        </div>
      </div>
    {/if}
  </section>
</div>

<DetailPane
  open={activeOwnerGUID !== ''}
  title={activeRow
    ? `Shipment #${activeRow.consignment_number} · Handling Units (${activeRow.consignment_date.slice(0, 10)})`
    : 'Handling Unit Tree'}
  onClose={closeDrawer}
>
  <div class="space-y-4 text-xs">
    {#if activeRow}
      <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="flex flex-wrap items-center gap-3">
          <span class="inline-flex items-center gap-1.5 font-semibold">
            <Box class="h-3.5 w-3.5" style="color: var(--accent);" />
            <span>{drawerUnitCount} handling unit{drawerUnitCount === 1 ? '' : 's'}</span>
          </span>
          {#if drawerTotalKg > 0}
            <span class="font-mono tabular-nums" style="color: var(--text-muted);">
              {formatNumber(drawerTotalKg, 3)} kg gross
            </span>
          {/if}
          <StatusBadge
            label={formatState(activeRow.effective_state || activeRow.state)}
            tone={stateTone(activeRow.effective_state || activeRow.state)}
          />
        </div>
        <a
          href={`/shipments/${activeRow.consignment_id}`}
          onclick={(e) => {
            if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate && activeRow) {
              e.preventDefault();
              onNavigate('consignments', String(activeRow.consignment_id));
            }
          }}
          class="inline-flex items-center gap-1 font-semibold underline-offset-2 hover:underline"
          style="color: var(--accent);"
        >
          <span>Open Shipment #{activeRow.consignment_number}</span>
          <ExternalLink class="h-3 w-3" />
        </a>
      </div>
    {/if}

    {#if treeError}
      <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
        {treeError}
      </div>
    {:else if loadingTree}
      <p style="color: var(--text-muted);">Loading handling unit tree…</p>
    {:else}
      <PackingTree nodes={activeNodes} {onNavigate} />
    {/if}
  </div>
</DetailPane>

