<script lang="ts">
  import { ListFilter, X } from '@lucide/svelte';
  import { isColumnFilterActive, matchesWildcard, type ColumnFilterState } from '../filter';

  export interface DistinctOption {
    value: string;
    count: number;
  }

  interface Props {
    label: string;
    options: DistinctOption[];
    filter: ColumnFilterState;
    onChange: (next: ColumnFilterState) => void;
  }

  let { label, options, filter, onChange }: Props = $props();

  let open = $state(false);
  let rootEl = $state<HTMLElement | null>(null);

  const active = $derived(isColumnFilterActive(filter));

  const visibleOptions = $derived.by(() => {
    const p = filter.pattern.trim();
    if (!p) return options.slice(0, 120);
    return options.filter((o) => matchesWildcard(o.value, p)).slice(0, 120);
  });

  $effect(() => {
    if (!open) return;
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (target && rootEl && !rootEl.contains(target)) {
        open = false;
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') open = false;
    };
    window.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  });

  function toggleValue(val: string): void {
    const next = filter.selected.includes(val)
      ? filter.selected.filter((v) => v !== val)
      : [...filter.selected, val];
    onChange({ ...filter, selected: next });
  }

  function setPattern(pattern: string): void {
    onChange({ ...filter, pattern });
  }

  function selectAllVisible(): void {
    const merged = new Set([...filter.selected, ...visibleOptions.map((o) => o.value)]);
    onChange({ ...filter, selected: [...merged] });
  }

  function clear(): void {
    onChange({ pattern: '', selected: [] });
  }
</script>

<span bind:this={rootEl} class="relative inline-flex items-center">
  <button
    type="button"
    onclick={(e) => {
      e.stopPropagation();
      open = !open;
    }}
    class="ml-1 inline-flex items-center gap-0.5 rounded px-1 py-0.5 text-[10px] transition-colors"
    style={active
      ? 'background: var(--accent-strong); color: #ffffff;'
      : 'color: var(--text-muted);'}
    title={`Filter ${label} (* and ? wildcards supported)`}
    aria-label={`Filter ${label}`}
  >
    <ListFilter size={12} />
    {#if filter.selected.length > 0}
      <span>{filter.selected.length}</span>
    {/if}
  </button>

  {#if open}
    <div
      class="fixed-none absolute left-0 top-full z-40 mt-1 w-64 rounded-lg border p-2.5 text-left font-normal normal-case shadow-2xl"
      style="background: var(--bg-main); border-color: var(--border-color); color: var(--text-main);"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.stopPropagation()}
      role="dialog"
      tabindex="-1"
      aria-label={`${label} auto-filter`}
    >
      <div class="mb-1.5 flex items-center justify-between text-[11px] font-semibold">
        <span>Filter {label}</span>
        <button
          type="button"
          onclick={() => (open = false)}
          class="rounded p-0.5"
          style="color: var(--text-muted);"
          aria-label="Close filter"
        >
          <X size={12} />
        </button>
      </div>

      <input
        type="search"
        value={filter.pattern}
        oninput={(e) => setPattern((e.currentTarget as HTMLInputElement).value)}
        placeholder="Search or wildcard (*, ?)…"
        class="mb-2 w-full px-2 py-1 text-xs"
      />

      <div class="mb-1.5 flex items-center justify-between text-[11px]">
        <button type="button" onclick={selectAllVisible} class="underline" style="color: var(--accent);">
          Select visible ({visibleOptions.length})
        </button>
        {#if active}
          <button type="button" onclick={clear} class="underline" style="color: var(--status-err-fg);">
            Clear
          </button>
        {/if}
      </div>

      <div class="max-h-48 space-y-0.5 overflow-y-auto pr-1 text-xs">
        {#each visibleOptions as opt}
          <label
            class="flex cursor-pointer items-center justify-between gap-2 rounded px-1.5 py-1"
            style="background: var(--bg-card);"
          >
            <span class="flex min-w-0 items-center gap-1.5">
              <input
                type="checkbox"
                checked={filter.selected.includes(opt.value)}
                onchange={() => toggleValue(opt.value)}
              />
              <span class="truncate">{opt.value || '(empty)'}</span>
            </span>
            <span class="shrink-0 font-mono text-[10px]" style="color: var(--text-muted);">
              {opt.count}
            </span>
          </label>
        {/each}
        {#if visibleOptions.length === 0}
          <div class="py-3 text-center text-[11px]" style="color: var(--text-muted);">
            No values match pattern.
          </div>
        {/if}
      </div>
    </div>
  {/if}
</span>
