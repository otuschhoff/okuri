<script lang="ts">
  import { filterTblxRows, type GUIAlign, type GUITablePayload, type GUITone } from '../tblx';
  import StatusBadge from './StatusBadge.svelte';

  interface Props {
    payload: GUITablePayload;
    searchable?: boolean;
    emptyMessage?: string;
  }

  let { payload, searchable = true, emptyMessage = 'No records returned.' }: Props = $props();
  let query = $state('');

  const visibleRowIndices = $derived(filterTblxRows(payload, query));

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
    {#if searchable && (payload.rows?.length ?? 0) > 0}
      <input type="search" bind:value={query} placeholder="Filter rows…" class="w-48 text-xs" />
    {/if}
  </div>

  <div class="overflow-x-auto">
    <table class="w-full border-collapse text-xs">
      <thead>
        <tr style="background: var(--bg-card); border-bottom: 1px solid var(--border-color);">
          {#each payload.columns as col}
            <th
              class="px-3 py-2 font-semibold uppercase tracking-wider {alignClass(col.align)}"
              style="color: var(--text-muted);"
            >
              {col.header}
            </th>
          {/each}
        </tr>
      </thead>
      <tbody>
        {#each visibleRowIndices as rowIdx}
          <tr class="border-b" style="border-color: var(--border-color);">
            {#each payload.columns as col, colIdx}
              <td
                class="px-3 py-2 {alignClass(col.align)} {col.kind === 'number' || col.kind === 'percent' || col.kind === 'date' ? 'font-mono' : ''}"
                style={cellTone(rowIdx, colIdx) === 'muted' ? 'color: var(--text-muted);' : ''}
              >
                {#if col.kind === 'status' && cellTone(rowIdx, colIdx)}
                  <StatusBadge label={payload.rows?.[rowIdx]?.[colIdx] ?? ''} tone={badgeTone(cellTone(rowIdx, colIdx))} />
                {:else if cellLink(rowIdx, colIdx)}
                  <a href={cellLink(rowIdx, colIdx)} class="underline" style="color: var(--accent);">{payload.rows?.[rowIdx]?.[colIdx] ?? ''}</a>
                {:else}
                  {payload.rows?.[rowIdx]?.[colIdx] ?? ''}
                {/if}
              </td>
            {/each}
          </tr>
        {/each}
        {#if visibleRowIndices.length === 0}
          <tr>
            <td
              colspan={Math.max(payload.columns.length, 1)}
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
            {#each payload.columns as col, colIdx}
              <td class="px-3 py-2 font-bold {alignClass(col.align)}">
                {payload.footer[colIdx] ?? ''}
              </td>
            {/each}
          </tr>
        </tfoot>
      {/if}
    </table>
  </div>
</div>
