<script lang="ts">
  import { untrack } from 'svelte';
  import { type GUIAlign, type GUITablePayload, type GUITone } from '../tblx';
  import StatusBadge from './StatusBadge.svelte';

  interface Props {
    payload: GUITablePayload;
    searchable?: boolean;
    emptyMessage?: string;
  }

  let { payload, searchable = true, emptyMessage = 'No records returned.' }: Props = $props();

  let query = $state('');
  let colFilters = $state<Record<string, string>>({});
  let sortKey = $state('');
  let sortDir = $state<'asc' | 'desc'>('asc');
  let showColMenu = $state(false);
  let colOrder = $state<string[]>([]);
  let hiddenCols = $state<string[]>([]);
  let dragKey = $state('');

  const storageKey = $derived(`okuri_tblx_prefs_${payload.title}`);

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

  const visibleRowIndices = $derived.by(() => {
    const rows = payload.rows ?? [];
    const q = query.trim().toLowerCase();
    const indices: number[] = [];

    for (let i = 0; i < rows.length; i++) {
      const row = rows[i];
      if (q && !row.some((cell) => cell.toLowerCase().includes(q))) continue;
      let colMatch = true;
      for (const { col, origIdx } of visibleColumns) {
        const cf = (colFilters[col.key] ?? '').trim().toLowerCase();
        if (cf && !(row[origIdx] ?? '').toLowerCase().includes(cf)) {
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
        const mult = sortDir === 'asc' ? 1 : -1;
        indices.sort((a, b) => {
          const av = rows[a]?.[idx] ?? '';
          const bv = rows[b]?.[idx] ?? '';
          const an = Number(av.replace(/[,%]/g, ''));
          const bn = Number(bv.replace(/[,%]/g, ''));
          if (!Number.isNaN(an) && !Number.isNaN(bn) && av.trim() !== '' && bv.trim() !== '') {
            return (an - bn) * mult;
          }
          return av.localeCompare(bv, undefined, { numeric: true, sensitivity: 'base' }) * mult;
        });
      }
    }
    return indices;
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

  function alignClass(align: GUIAlign): string {
    if (align === 'right') return 'text-right';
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

  function cellLink(rowIdx: number, colIdx: number): string {
    return payload.cellLinks?.[rowIdx]?.[colIdx] ?? '';
  }
</script>

<div class="okuri-surface rounded-xl">
  <div
    class="flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3"
    style="border-color: var(--border-color);"
  >
    <div class="flex items-center gap-2">
      <h2 class="text-sm font-bold">{payload.title}</h2>
      <span
        class="rounded-full px-2 py-0.5 text-[11px] font-medium"
        style="background: var(--bg-card); color: var(--text-muted);"
      >
        {visibleRowIndices.length} / {payload.stats.totalRows}
      </span>
    </div>
    <div class="relative flex items-center gap-2">
      {#if searchable && (payload.rows?.length ?? 0) > 0}
        <input type="search" bind:value={query} placeholder="Global filter…" class="w-44 text-xs" />
      {/if}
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

  <div class="overflow-x-auto">
    <table class="w-full border-collapse text-xs">
      <thead>
        <tr style="background: var(--bg-card); border-bottom: 1px solid var(--border-color);">
          {#each visibleColumns as item}
            <th
              draggable="true"
              ondragstart={() => (dragKey = item.col.key)}
              ondragover={(e) => e.preventDefault()}
              ondrop={() => dropColumn(item.col.key)}
              class="cursor-pointer select-none px-3 py-2 font-semibold uppercase tracking-wider {alignClass(item.col.align)}"
              style="color: var(--text-muted);"
              onclick={() => toggleSort(item.col.key)}
              title="Click to sort; drag to reorder"
            >
              {item.col.header}
              {#if sortKey === item.col.key}
                <span class="ml-1">{sortDir === 'asc' ? '▲' : '▼'}</span>
              {/if}
            </th>
          {/each}
        </tr>
        <tr style="background: var(--bg-main); border-bottom: 1px solid var(--border-color);">
          {#each visibleColumns as item}
            <th class="px-2 py-1">
              <input
                type="search"
                value={colFilters[item.col.key] ?? ''}
                oninput={(e) => {
                  colFilters = { ...colFilters, [item.col.key]: (e.currentTarget as HTMLInputElement).value };
                }}
                placeholder={`Filter ${item.col.header}…`}
                class="w-full px-1.5 py-0.5 text-[11px]"
              />
            </th>
          {/each}
        </tr>
      </thead>
      <tbody>
        {#each visibleRowIndices as rowIdx}
          <tr class="border-b" style="border-color: var(--border-color);">
            {#each visibleColumns as item}
              <td
                class="px-3 py-2 {alignClass(item.col.align)} {item.col.kind === 'number' || item.col.kind === 'percent' || item.col.kind === 'date' ? 'font-mono' : ''}"
                style={cellTone(rowIdx, item.origIdx) === 'muted' ? 'color: var(--text-muted);' : ''}
              >
                {#if item.col.kind === 'status' && cellTone(rowIdx, item.origIdx)}
                  <StatusBadge label={payload.rows?.[rowIdx]?.[item.origIdx] ?? ''} tone={badgeTone(cellTone(rowIdx, item.origIdx))} />
                {:else if cellLink(rowIdx, item.origIdx)}
                  <a href={cellLink(rowIdx, item.origIdx)} class="underline" style="color: var(--accent);">{payload.rows?.[rowIdx]?.[item.origIdx] ?? ''}</a>
                {:else}
                  {payload.rows?.[rowIdx]?.[item.origIdx] ?? ''}
                {/if}
              </td>
            {/each}
          </tr>
        {/each}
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
  </div>
</div>
