<script lang="ts" module>
  export interface Column<T> {
    key: string;
    label: string;
    render?: (row: T) => string;
  }
</script>

<script lang="ts" generics="T extends Record<string, unknown>">
  interface Props {
    columns: Column<T>[];
    rows: T[];
    emptyMessage?: string;
    onRowClick?: (row: T) => void;
  }

  let { columns, rows, emptyMessage = 'No records found.', onRowClick }: Props = $props();
</script>

<div class="overflow-x-auto rounded-lg border" style="border-color: var(--border-color);">
  <table class="w-full border-collapse text-left text-sm">
    <thead>
      <tr style="background: var(--bg-card); border-bottom: 1px solid var(--border-color);">
        {#each columns as col}
          <th class="px-3 py-2 text-xs font-semibold uppercase tracking-wider" style="color: var(--text-muted);">
            {col.label}
          </th>
        {/each}
      </tr>
    </thead>
    <tbody>
      {#each rows as row}
        <tr
          class="border-b transition-colors"
          style="border-color: var(--border-color); cursor: {onRowClick ? 'pointer' : 'default'};"
          onclick={() => onRowClick?.(row)}
        >
          {#each columns as col}
            <td class="px-3 py-2">
              {col.render ? col.render(row) : String(row[col.key] ?? '')}
            </td>
          {/each}
        </tr>
      {/each}
      {#if rows.length === 0}
        <tr>
          <td colspan={columns.length} class="px-3 py-8 text-center text-xs" style="color: var(--text-muted);">
            {emptyMessage}
          </td>
        </tr>
      {/if}
    </tbody>
  </table>
</div>
