<script lang="ts">
  import { untrack } from 'svelte';
  import { type GUIAlign, type GUITablePayload, type GUITone } from '../tblx';
  import { isColumnFilterActive, matchesColumnFilter, matchesWildcard, type ColumnFilterState } from '../filter';
  import { formatTableCell } from '../labels';
  import { computeBarPct, isGraphableColumn, parseCellMagnitude } from '../bars';
  import { computeDecimalColumnLayout, type DecimalColumnLayout } from '../decimalAlign';
  import { compareTableCells, shouldAutoHydrate } from '../tableSort';
  import { downloadCSV, downloadJSON } from '../export';
  import { navigateByHref } from '../router';
  import type { NavTab } from './Sidebar.svelte';
  import StatusBadge from './StatusBadge.svelte';
  import PackageTypeIcon from './PackageTypeIcon.svelte';
  import CarrierBadge from './CarrierBadge.svelte';
  import CountryFlag from './CountryFlag.svelte';
  import DecimalNumber from './DecimalNumber.svelte';
  import ColumnFilterPopover, { type DistinctOption } from './ColumnFilterPopover.svelte';

  interface Props {
    payload: GUITablePayload;
    searchable?: boolean;
    searchValue?: string;
    searchPlaceholder?: string;
    onSearch?: (query: string) => void;
    emptyMessage?: string;
    totalEstimate?: number;
    filteredEstimate?: number;
    hasMore?: boolean;
    loadingMore?: boolean;
    onLoadMore?: () => void;
    onRowClick?: (rowIndex: number, row: string[]) => void;
    onCellLinkClick?: (href: string, rowIndex: number, colKey: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string, query?: string) => void;
  }

  let {
    payload,
    searchable = true,
    searchValue,
    searchPlaceholder = 'Filter (*, ?)…',
    onSearch,
    emptyMessage = 'No records returned.',
    totalEstimate,
    filteredEstimate,
    hasMore = false,
    loadingMore = false,
    onLoadMore,
    onRowClick,
    onCellLinkClick,
    onNavigate
  }: Props = $props();

  const ROW_HEIGHT = 32;
  const OVERSCAN = 12;
  const VIRTUAL_THRESHOLD = 80;

  let query = $state('');
  let searchDebounce: ReturnType<typeof setTimeout> | null = null;

  $effect(() => {
    if (searchValue !== undefined && searchValue !== query) {
      query = searchValue;
    }
  });

  function handleSearchInput(): void {
    if (!onSearch) return;
    if (searchDebounce) clearTimeout(searchDebounce);
    const val = query;
    searchDebounce = setTimeout(() => {
      onSearch(val);
    }, 220);
  }

  function handleSearchKeydown(e: KeyboardEvent): void {
    if (e.key === 'Enter' && onSearch) {
      if (searchDebounce) clearTimeout(searchDebounce);
      onSearch(query);
    }
  }
  let colFilters = $state<Record<string, ColumnFilterState>>({});
  let sortKey = $state('');
  let sortDir = $state<'asc' | 'desc'>('asc');
  let showColMenu = $state(false);
  let colOrder = $state<string[]>([]);
  let hiddenCols = $state<string[]>([]);
  let dragKey = $state('');
  let scrollTop = $state(0);
  let viewportHeight = $state(520);
  let scrollEl = $state<HTMLDivElement | null>(null);
  let sentinelEl = $state<HTMLDivElement | null>(null);
  let scrollRAF = 0;

  const storageKey = $derived(`okuri_tblx_prefs_${payload.title}`);

  function handleScroll(e: Event): void {
    const el = e.currentTarget as HTMLDivElement;
    if (scrollRAF) return;
    scrollRAF = requestAnimationFrame(() => {
      scrollRAF = 0;
      scrollTop = el.scrollTop;
      viewportHeight = el.clientHeight || 520;
    });
  }

  $effect(() => {
    if (!sentinelEl || !scrollEl || !onLoadMore || !hasMore || typeof IntersectionObserver === 'undefined') return;
    const obs = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting) && hasMore && !loadingMore) {
          onLoadMore();
        }
      },
      { root: scrollEl, rootMargin: '160px' }
    );
    obs.observe(sentinelEl);
    return () => obs.disconnect();
  });

  $effect(() => {
    const keys = payload.columns.map((c) => c.key);
    const sk = storageKey;
    untrack(() => {
      try {
        const raw = localStorage.getItem(sk);
        if (raw) {
          const parsed = JSON.parse(raw) as { order?: string[]; hidden?: string[] };
          const validOrder = (parsed.order ?? []).filter((k) => keys.includes(k));
          const missing = keys.filter((k) => !validOrder.includes(k));
          colOrder = [...validOrder, ...missing];
          hiddenCols = (parsed.hidden ?? []).filter((k) => keys.includes(k));
          return;
        }
      } catch {
        // Ignore storage errors.
      }
      colOrder = keys;
      hiddenCols = payload.columns.filter((c) => c.hiddenByDefault).map((c) => c.key);
    });
  });

  function persistPrefs(): void {
    try {
      localStorage.setItem(storageKey, JSON.stringify({ order: colOrder, hidden: hiddenCols }));
    } catch {
      // Ignore storage errors.
    }
  }

  const orderedColumns = $derived.by(() => {
    const byKey = new Map(payload.columns.map((c, idx) => [c.key, { col: c, origIdx: idx }]));
    const keys = colOrder.length > 0 ? colOrder : payload.columns.map((c) => c.key);
    return keys
      .map((k) => byKey.get(k))
      .filter((v): v is { col: (typeof payload.columns)[number]; origIdx: number } => Boolean(v));
  });

  const visibleColumns = $derived(orderedColumns.filter((c) => !hiddenCols.includes(c.col.key)));

  const distinctByCol = $derived.by(() => {
    const rows = payload.rows ?? [];
    const map: Record<string, DistinctOption[]> = {};
    for (const { col, origIdx } of visibleColumns) {
      const counts = new Map<string, number>();
      for (const r of rows) {
        const val = r[origIdx] ?? '';
        counts.set(val, (counts.get(val) ?? 0) + 1);
      }
      map[col.key] = [...counts.entries()]
        .map(([value, count]) => ({ value, count }))
        .sort((a, b) => b.count - a.count || a.value.localeCompare(b.value));
    }
    return map;
  });

  const visibleRowIndices = $derived.by(() => {
    const rows = payload.rows ?? [];
    const q = onSearch ? '' : query.trim();
    const indices: number[] = [];

    for (let i = 0; i < rows.length; i++) {
      const row = rows[i];
      if (q && !row.some((cell) => matchesWildcard(cell, q))) continue;
      let colMatch = true;
      for (const { col, origIdx } of visibleColumns) {
        if (!matchesColumnFilter(row[origIdx] ?? '', colFilters[col.key])) {
          colMatch = false;
          break;
        }
      }
      if (colMatch) indices.push(i);
    }

    if (sortKey) {
      const sortMeta = orderedColumns.find((c) => c.col.key === sortKey);
      if (sortMeta) {
        const idx = sortMeta.origIdx;
        const kind = sortMeta.col.kind;
        const mult = sortDir === 'asc' ? 1 : -1;
        indices.sort((a, b) => compareTableCells(rows[a]?.[idx] ?? '', rows[b]?.[idx] ?? '', kind) * mult);
      }
    }
    return indices;
  });

  const hasActiveColFilter = $derived.by(() => {
    if (!onSearch && query.trim().length > 0) return true;
    return Object.values(colFilters).some((f) => isColumnFilterActive(f));
  });

  function isDateColumn(col: { key: string; header: string; kind: string }): boolean {
    if (col.kind === 'date') return true;
    const combined = `${col.key} ${col.header}`.toLowerCase();
    return /\b(date|timestamp|logged_at|booked_at|created_at|updated_at|last_used|last_action|ts)\b/.test(combined) ||
      /^x?d[A-Z]/.test(col.key);
  }

  const primaryDateCol = $derived(visibleColumns.find((item) => isDateColumn(item.col))?.col ?? null);

  function setPrimaryDateRange(dateFrom: string, dateTo: string): void {
    if (!primaryDateCol) return;
    const key = primaryDateCol.key;
    const prev = colFilters[key] ?? { pattern: '', selected: [] };
    colFilters = {
      ...colFilters,
      [key]: { ...prev, dateFrom, dateTo }
    };
  }

  const isAutoHydrating = $derived(
    Boolean(onLoadMore) &&
      hasMore &&
      (sortKey !== '' || hasActiveColFilter)
  );

  // Dynamically hydrate additional pages when client-side sorting is active
  // (so reverse/extremum sort sees the full dataset) or when an active filter
  // yields fewer rows than the viewport (so IntersectionObserver cannot stall).
  $effect(() => {
    if (!onLoadMore) return;
    const minViewportRows = Math.max(12, Math.ceil((viewportHeight || 520) / ROW_HEIGHT) + 2);
    if (
      shouldAutoHydrate({
        hasMore,
        loadingMore,
        loadedCount: payload.rows?.length ?? 0,
        visibleCount: visibleRowIndices.length,
        minViewportRows,
        hasActiveSort: sortKey !== '',
        hasActiveFilter: hasActiveColFilter
      })
    ) {
      onLoadMore();
    }
  });

  let lastViewResetSig: string | undefined;
  $effect(() => {
    const sig = `${sortKey}|${sortDir}|${onSearch ? '' : query}|${JSON.stringify(colFilters)}`;
    if (lastViewResetSig !== undefined && sig !== lastViewResetSig) {
      scrollTop = 0;
      if (scrollEl) {
        scrollEl.scrollTop = 0;
      }
    }
    lastViewResetSig = sig;
  });

  const virtualWindow = $derived.by(() => {
    const total = visibleRowIndices.length;
    if (total <= VIRTUAL_THRESHOLD) {
      return { slice: visibleRowIndices, padTop: 0, padBottom: 0 };
    }
    const start = Math.max(0, Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN);
    const visibleCount = Math.ceil(viewportHeight / ROW_HEIGHT) + OVERSCAN * 2;
    const end = Math.min(total, start + visibleCount);
    return {
      slice: visibleRowIndices.slice(start, end),
      padTop: start * ROW_HEIGHT,
      padBottom: Math.max(0, (total - end) * ROW_HEIGHT)
    };
  });

  function toggleSort(key: string): void {
    if (sortKey === key) {
      sortDir = sortDir === 'asc' ? 'desc' : 'asc';
    } else {
      sortKey = key;
      sortDir = 'asc';
    }
  }

  function toggleHidden(key: string): void {
    if (hiddenCols.includes(key)) {
      hiddenCols = hiddenCols.filter((k) => k !== key);
    } else if (visibleColumns.length > 1) {
      hiddenCols = [...hiddenCols, key];
    }
    persistPrefs();
  }

  function moveColumn(key: string, delta: number): void {
    const idx = colOrder.indexOf(key);
    const nextIdx = idx + delta;
    if (idx < 0 || nextIdx < 0 || nextIdx >= colOrder.length) return;
    const next = [...colOrder];
    const [moved] = next.splice(idx, 1);
    next.splice(nextIdx, 0, moved);
    colOrder = next;
    persistPrefs();
  }

  function dropColumn(targetKey: string): void {
    if (!dragKey || dragKey === targetKey) return;
    const from = colOrder.indexOf(dragKey);
    const to = colOrder.indexOf(targetKey);
    if (from < 0 || to < 0) return;
    const next = [...colOrder];
    const [moved] = next.splice(from, 1);
    next.splice(to, 0, moved);
    colOrder = next;
    dragKey = '';
    persistPrefs();
  }

  function alignClass(align: GUIAlign, kind?: string): string {
    if (align === 'right' || (kind === 'date' && align !== 'center')) return 'text-right';
    if (align === 'center') return 'text-center';
    return 'text-left';
  }

  function badgeTone(tone: GUITone): 'ok' | 'warn' | 'err' | 'neutral' {
    if (tone === 'success') return 'ok';
    if (tone === 'warning') return 'warn';
    if (tone === 'critical') return 'err';
    return 'neutral';
  }

  function cellTone(rowIdx: number, colIdx: number): GUITone {
    return payload.cellTones?.[rowIdx]?.[colIdx] ?? '';
  }

  const colMaxByOrigIdx = $derived.by(() => {
    const rows = payload.rows ?? [];
    const maxMap: Record<number, number> = {};
    for (const { col, origIdx } of visibleColumns) {
      if (!isGraphableColumn(col.key, col.header, col.kind)) continue;
      let maxVal = 0;
      let positiveCount = 0;
      for (const rowIdx of visibleRowIndices) {
        const mag = parseCellMagnitude(rows[rowIdx]?.[origIdx]);
        if (mag !== null && mag > 0) {
          positiveCount++;
          if (mag > maxVal) maxVal = mag;
        }
      }
      // Show proportional bars only when at least 2 rows have positive values to compare.
      if (positiveCount >= 2 && maxVal > 0) {
        maxMap[origIdx] = maxVal;
      }
    }
    return maxMap;
  });

  const colDecimalByOrigIdx = $derived.by(() => {
    const rows = payload.rows ?? [];
    const map: Record<number, DecimalColumnLayout> = {};
    for (const { col, origIdx } of visibleColumns) {
      if (!isGraphableColumn(col.key, col.header, col.kind)) continue;
      const formatted: string[] = [];
      for (const rowIdx of visibleRowIndices) {
        formatted.push(formatTableCell(rows[rowIdx]?.[origIdx] ?? '', col.kind, col.key, col.header));
      }
      const layout = computeDecimalColumnLayout(formatted);
      if (layout.aligned) {
        map[origIdx] = layout;
      }
    }
    return map;
  });

  function cellBarPct(rowIdx: number, origIdx: number): number | null {
    const maxVal = colMaxByOrigIdx[origIdx];
    if (!maxVal) return null;
    const mag = parseCellMagnitude(payload.rows?.[rowIdx]?.[origIdx]);
    if (mag === null) return null;
    return computeBarPct(mag, maxVal);
  }

  const companyColOrigIdx = $derived(
    (payload.columns ?? []).findIndex((c) => {
      const k = c.key.toLowerCase();
      return k === 'company' || k === 'sender' || k === 'company_code';
    })
  );

  function isCountryColumn(col: { key: string; kind: string }): boolean {
    if (col.kind === 'country') return true;
    const k = col.key.toLowerCase();
    return k === 'country' || k === 'dest' || k === 'destination' || k === 'destination_country';
  }

  function rowSenderCompany(rowIdx: number): string | undefined {
    if (companyColOrigIdx < 0) return undefined;
    return payload.rows?.[rowIdx]?.[companyColOrigIdx] || undefined;
  }

  function cellLink(rowIdx: number, colIdx: number): string {
    return payload.cellLinks?.[rowIdx]?.[colIdx] ?? '';
  }

  function cellPackageType(rowIdx: number, colIdx: number): string {
    return payload.cellPackageTypes?.[rowIdx]?.[colIdx] ?? (payload.rows?.[rowIdx]?.[colIdx] ?? '');
  }

  function exportFiltered(fmt: 'csv' | 'json'): void {
    const headers = visibleColumns.map((c) => c.col.header);
    const rows = visibleRowIndices.map((rowIdx) =>
      visibleColumns.map((c) => payload.rows?.[rowIdx]?.[c.origIdx] ?? '')
    );
    const slug = payload.title.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'okuri-table';
    if (fmt === 'csv') {
      downloadCSV(`${slug}.csv`, headers, rows);
    } else {
      downloadJSON(`${slug}.json`, headers, rows);
    }
  }
  const hasLocalFilter = $derived(hasActiveColFilter);
  const totalCount = $derived(totalEstimate ?? payload.stats.totalRows);
  const matchingCount = $derived(
    hasLocalFilter ? visibleRowIndices.length : (filteredEstimate ?? totalCount)
  );
  const isFiltered = $derived(
    hasLocalFilter || (filteredEstimate !== undefined && filteredEstimate !== totalCount)
  );
</script>

<div class="okuri-surface flex min-h-0 flex-1 flex-col rounded-xl">
  <div
    class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b px-4 py-3"
    style="border-color: var(--border-color);"
  >
    <div class="flex items-center gap-2">
      <h2 class="text-sm font-bold">{payload.title}</h2>
      <span
        class="rounded-full px-2 py-0.5 text-[11px] font-medium"
        style={isFiltered
          ? 'background: var(--bg-card); color: var(--accent); border: 1px solid var(--accent);'
          : 'background: var(--bg-card); color: var(--text-muted);'}
        title={isFiltered
          ? `${matchingCount.toLocaleString()} matching of ${totalCount.toLocaleString()} total`
          : `${totalCount.toLocaleString()} total`}
      >
        {#if isFiltered}
          {matchingCount.toLocaleString()} / {totalCount.toLocaleString()}
        {:else}
          {totalCount.toLocaleString()}
        {/if}
      </span>
      {#if isAutoHydrating}
        <span
          class="rounded-full px-2 py-0.5 text-[10.5px] font-medium"
          style="background: var(--bg-subtle); color: var(--accent);"
        >
          Hydrating {(payload.rows?.length ?? 0).toLocaleString()}{totalEstimate ? ` / ${totalEstimate.toLocaleString()}` : ''}…
        </span>
      {/if}
    </div>
    <div class="relative flex flex-wrap items-center gap-1.5">
      {#if primaryDateCol}
        <div class="inline-flex items-center gap-1 text-[11px]" style="color: var(--text-muted);">
          <label class="inline-flex items-center gap-1">
            <span>From:</span>
            <input
              type="date"
              value={colFilters[primaryDateCol.key]?.dateFrom ?? ''}
              max={colFilters[primaryDateCol.key]?.dateTo || undefined}
              onchange={(e) =>
                setPrimaryDateRange(
                  (e.currentTarget as HTMLInputElement).value,
                  colFilters[primaryDateCol.key]?.dateTo ?? ''
                )}
              class="px-1.5 py-0.5 font-mono text-[11px]"
              aria-label={`Filter ${primaryDateCol.header} from date`}
            />
          </label>
          <label class="inline-flex items-center gap-1">
            <span>To:</span>
            <input
              type="date"
              value={colFilters[primaryDateCol.key]?.dateTo ?? ''}
              min={colFilters[primaryDateCol.key]?.dateFrom || undefined}
              onchange={(e) =>
                setPrimaryDateRange(
                  colFilters[primaryDateCol.key]?.dateFrom ?? '',
                  (e.currentTarget as HTMLInputElement).value
                )}
              class="px-1.5 py-0.5 font-mono text-[11px]"
              aria-label={`Filter ${primaryDateCol.header} to date`}
            />
          </label>
          {#if colFilters[primaryDateCol.key]?.dateFrom || colFilters[primaryDateCol.key]?.dateTo}
            <button
              type="button"
              onclick={() => setPrimaryDateRange('', '')}
              class="rounded border px-1.5 py-0.5 text-[10.5px]"
              style="border-color: var(--border-color); background: var(--bg-card); color: var(--text-main);"
            >
              Clear
            </button>
          {/if}
        </div>
      {/if}
      {#if searchable && (onSearch || (payload.rows?.length ?? 0) > 0 || query.length > 0)}
        <input
          type="search"
          bind:value={query}
          oninput={handleSearchInput}
          onkeydown={handleSearchKeydown}
          placeholder={searchPlaceholder}
          class="w-56 text-xs"
        />
      {/if}
      <button
        type="button"
        onclick={() => exportFiltered('csv')}
        class="rounded-md border px-2 py-1 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
        title="Export visible filtered rows as CSV"
      >
        CSV
      </button>
      <button
        type="button"
        onclick={() => exportFiltered('json')}
        class="rounded-md border px-2 py-1 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
        title="Export visible filtered rows as JSON"
      >
        JSON
      </button>
      <button
        type="button"
        onclick={() => (showColMenu = !showColMenu)}
        class="rounded-md border px-2.5 py-1 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        Columns ({visibleColumns.length}/{payload.columns.length})
      </button>
      {#if showColMenu}
        <div
          class="absolute right-0 top-9 z-30 w-64 rounded-lg border p-2.5 shadow-xl"
          style="background: var(--bg-main); border-color: var(--border-color);"
        >
          <div class="mb-2 flex items-center justify-between text-[11px] font-bold uppercase" style="color: var(--text-muted);">
            <span>Show / Reorder Columns</span>
            <button type="button" onclick={() => (showColMenu = false)} class="underline">Done</button>
          </div>
          <div class="max-h-60 space-y-1 overflow-y-auto text-xs">
            {#each orderedColumns as item, i}
              <div class="flex items-center justify-between rounded px-1.5 py-1" style="background: var(--bg-card);">
                <label class="flex items-center gap-1.5 truncate">
                  <input
                    type="checkbox"
                    checked={!hiddenCols.includes(item.col.key)}
                    onchange={() => toggleHidden(item.col.key)}
                  />
                  <span class="truncate">{item.col.header}</span>
                </label>
                <div class="flex gap-0.5">
                  <button
                    type="button"
                    disabled={i === 0}
                    onclick={() => moveColumn(item.col.key, -1)}
                    class="rounded px-1 text-[10px] disabled:opacity-30"
                    style="background: var(--bg-hover);"
                    title="Move left"
                  >
                    ←
                  </button>
                  <button
                    type="button"
                    disabled={i === orderedColumns.length - 1}
                    onclick={() => moveColumn(item.col.key, 1)}
                    class="rounded px-1 text-[10px] disabled:opacity-30"
                    style="background: var(--bg-hover);"
                    title="Move right"
                  >
                    →
                  </button>
                </div>
              </div>
            {/each}
          </div>
        </div>
      {/if}
    </div>
  </div>

  <div
    bind:this={scrollEl}
    class="min-h-0 flex-1 overflow-auto"
    style="overflow-anchor: none;"
    onscroll={handleScroll}
  >
    <table class="w-full border-collapse text-xs">
      <thead class="sticky top-0 z-10">
        <tr style="background: var(--bg-card); border-bottom: 1px solid var(--border-color);">
          {#each visibleColumns as item}
            <th
              draggable="true"
              ondragstart={() => (dragKey = item.col.key)}
              ondragover={(e) => e.preventDefault()}
              ondrop={() => dropColumn(item.col.key)}
              class="cursor-pointer select-none px-3 py-2 font-semibold uppercase tracking-wider {colDecimalByOrigIdx[item.origIdx]?.aligned ? 'text-right' : alignClass(item.col.align, item.col.kind)}"
              style="color: var(--text-muted);"
              onclick={() => toggleSort(item.col.key)}
              title="Click to sort; drag to reorder"
            >
              <span class="inline-flex items-center">
                {item.col.header}
                {#if sortKey === item.col.key}
                  <span class="ml-1">{sortDir === 'asc' ? '▲' : '▼'}</span>
                {/if}
                <ColumnFilterPopover
                  label={item.col.header}
                  options={distinctByCol[item.col.key] ?? []}
                  filter={colFilters[item.col.key] ?? { pattern: '', selected: [] }}
                  isDate={isDateColumn(item.col)}
                  onChange={(next) => {
                    colFilters = { ...colFilters, [item.col.key]: next };
                  }}
                />
              </span>
            </th>
          {/each}
        </tr>
      </thead>
      <tbody>
        {#if virtualWindow.padTop > 0}
          <tr aria-hidden="true"><td colspan={Math.max(visibleColumns.length, 1)} style={`height: ${virtualWindow.padTop}px; padding: 0; border: 0;`}></td></tr>
        {/if}
        {#each virtualWindow.slice as rowIdx}
          <tr
            class="border-b transition-colors {onRowClick ? 'cursor-pointer hover:opacity-85' : ''}"
            style="border-color: var(--border-color); height: {ROW_HEIGHT}px;"
            onclick={() => onRowClick?.(rowIdx, payload.rows?.[rowIdx] ?? [])}
          >
            {#each visibleColumns as item}
              <td
                class="px-3 py-1.5 whitespace-nowrap {colDecimalByOrigIdx[item.origIdx]?.aligned ? 'text-right font-mono tabular-nums' : `${alignClass(item.col.align, item.col.kind)} ${item.col.kind === 'number' || item.col.kind === 'percent' || item.col.kind === 'date' ? 'font-mono tabular-nums' : ''}`}"
                style={cellTone(rowIdx, item.origIdx) === 'muted' ? 'color: var(--text-muted);' : ''}
              >
                {#if item.col.kind === 'status' && cellTone(rowIdx, item.origIdx)}
                  <StatusBadge label={payload.rows?.[rowIdx]?.[item.origIdx] ?? ''} tone={badgeTone(cellTone(rowIdx, item.origIdx))} />
                {:else if item.col.kind === 'carrier'}
                  {#if (payload.rows?.[rowIdx]?.[item.origIdx] ?? '').trim() && (payload.rows?.[rowIdx]?.[item.origIdx] ?? '').trim() !== '—'}
                    <CarrierBadge carrier={payload.rows?.[rowIdx]?.[item.origIdx] ?? ''} compact />
                  {:else}
                    <span style="color: var(--text-muted);">—</span>
                  {/if}
                {:else if isCountryColumn(item.col)}
                  <span class="inline-flex items-center gap-1.5">
                    <CountryFlag
                      country={payload.rows?.[rowIdx]?.[item.origIdx] ?? ''}
                      senderCompany={rowSenderCompany(rowIdx)}
                      width={16}
                    />
                    <span>{formatTableCell(payload.rows?.[rowIdx]?.[item.origIdx] ?? '', item.col.kind, item.col.key, item.col.header)}</span>
                  </span>
                {:else if item.col.kind === 'package'}
                  <span class="inline-flex items-center gap-2">
                    <PackageTypeIcon packageType={cellPackageType(rowIdx, item.origIdx)} size={18} />
                    {#if cellLink(rowIdx, item.origIdx)}
                      <a
                        href={cellLink(rowIdx, item.origIdx)}
                        onclick={(e) => {
                          e.stopPropagation();
                          if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                            const href = cellLink(rowIdx, item.origIdx);
                            if (onCellLinkClick) {
                              e.preventDefault();
                              onCellLinkClick(href, rowIdx, item.col.key);
                            } else if (navigateByHref(href, onNavigate)) {
                              e.preventDefault();
                            }
                          }
                        }}
                        class="select-text font-medium underline-offset-2 hover:underline"
                        style="color: var(--accent);"
                      >
                        {payload.rows?.[rowIdx]?.[item.origIdx] ?? ''}
                      </a>
                    {:else}
                      <span class="font-medium">{payload.rows?.[rowIdx]?.[item.origIdx] ?? ''}</span>
                    {/if}
                  </span>
                {:else if cellLink(rowIdx, item.origIdx)}
                  <a
                    href={cellLink(rowIdx, item.origIdx)}
                    onclick={(e) => {
                      e.stopPropagation();
                      if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                        const href = cellLink(rowIdx, item.origIdx);
                        if (onCellLinkClick) {
                          e.preventDefault();
                          onCellLinkClick(href, rowIdx, item.col.key);
                        } else if (navigateByHref(href, onNavigate)) {
                          e.preventDefault();
                        }
                      }
                    }}
                    class="select-text font-semibold underline-offset-2 hover:underline"
                    style="color: var(--accent);"
                  >
                    {payload.rows?.[rowIdx]?.[item.origIdx] ?? ''}
                  </a>
                {:else if cellBarPct(rowIdx, item.origIdx) !== null}
                  <div class="{colDecimalByOrigIdx[item.origIdx]?.aligned || alignClass(item.col.align, item.col.kind) === 'text-right' ? 'ml-auto items-end' : 'items-start'} inline-flex min-w-[68px] flex-col">
                    <span class="leading-tight">
                      {#if colDecimalByOrigIdx[item.origIdx]?.aligned}
                        <DecimalNumber
                          value={formatTableCell(payload.rows?.[rowIdx]?.[item.origIdx] ?? '', item.col.kind, item.col.key, item.col.header)}
                          layout={colDecimalByOrigIdx[item.origIdx]}
                        />
                      {:else}
                        {formatTableCell(payload.rows?.[rowIdx]?.[item.origIdx] ?? '', item.col.kind, item.col.key, item.col.header)}
                      {/if}
                    </span>
                    <div
                      class="mt-0.5 h-[2px] w-full overflow-hidden rounded-full"
                      style="background: var(--bg-subtle);"
                      aria-hidden="true"
                    >
                      <div
                        class="h-full rounded-full"
                        style={`width: ${cellBarPct(rowIdx, item.origIdx)}%; background: var(--accent); opacity: 0.78;`}
                      ></div>
                    </div>
                  </div>
                {:else if colDecimalByOrigIdx[item.origIdx]?.aligned}
                  <DecimalNumber
                    value={formatTableCell(payload.rows?.[rowIdx]?.[item.origIdx] ?? '', item.col.kind, item.col.key, item.col.header)}
                    layout={colDecimalByOrigIdx[item.origIdx]}
                  />
                {:else}
                  {formatTableCell(payload.rows?.[rowIdx]?.[item.origIdx] ?? '', item.col.kind, item.col.key, item.col.header)}
                {/if}
              </td>
            {/each}
          </tr>
        {/each}
        {#if virtualWindow.padBottom > 0}
          <tr aria-hidden="true"><td colspan={Math.max(visibleColumns.length, 1)} style={`height: ${virtualWindow.padBottom}px; padding: 0; border: 0;`}></td></tr>
        {/if}
        {#if visibleRowIndices.length === 0}
          <tr>
            <td
              colspan={Math.max(visibleColumns.length, 1)}
              class="px-3 py-6 text-center"
              style="color: var(--text-muted);"
            >
              {emptyMessage}
            </td>
          </tr>
        {/if}
      </tbody>
      {#if payload.footer && payload.footer.length > 0}
        <tfoot>
          <tr style="background: var(--bg-card); border-top: 1px solid var(--border-color);">
            {#each visibleColumns as item}
              <td class="px-3 py-2 font-bold {alignClass(item.col.align)}">
                {payload.footer[item.origIdx] ?? ''}
              </td>
            {/each}
          </tr>
        </tfoot>
      {/if}
    </table>
    {#if hasMore && onLoadMore}
      <div bind:this={sentinelEl} class="flex items-center justify-center py-3 text-xs" style="color: var(--text-muted);">
        <button
          type="button"
          disabled={loadingMore}
          onclick={onLoadMore}
          class="rounded-md border px-3 py-1 font-semibold disabled:opacity-50"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          {loadingMore ? 'Hydrating next rows…' : 'Load more rows'}
        </button>
      </div>
    {/if}
  </div>
</div>
