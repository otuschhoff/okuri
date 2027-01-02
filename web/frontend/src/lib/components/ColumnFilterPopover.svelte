<script lang="ts">
  import { Calendar, ListFilter, X } from '@lucide/svelte';
  import { isColumnFilterActive, matchesWildcard, type ColumnFilterState } from '../filter';
  import { computePopoverPosition, type PopoverLayout } from '../popover';

  export interface DistinctOption {
    value: string;
    count: number;
  }

  interface Props {
    label: string;
    options: DistinctOption[];
    filter: ColumnFilterState;
    isDate?: boolean;
    onChange: (next: ColumnFilterState) => void;
  }

  let { label, options, filter, isDate = false, onChange }: Props = $props();

  const POPOVER_WIDTH = 336;
  const POPOVER_MAX_HEIGHT = 440;

  let open = $state(false);
  let rootEl = $state<HTMLElement | null>(null);
  let triggerEl = $state<HTMLButtonElement | null>(null);
  let dialogEl = $state<HTMLDivElement | null>(null);
  let layout = $state<PopoverLayout>({
    left: 8,
    top: 8,
    width: POPOVER_WIDTH,
    maxHeight: POPOVER_MAX_HEIGHT,
    placement: 'bottom'
  });

  const active = $derived(isColumnFilterActive(filter));

  const visibleOptions = $derived.by(() => {
    const p = filter.pattern.trim();
    if (!p) return options;
    return options.filter((o) => matchesWildcard(o.value, p));
  });

  function updateLayout(): void {
    if (!triggerEl || typeof window === 'undefined') return;
    const rect = triggerEl.getBoundingClientRect();
    layout = computePopoverPosition(rect, {
      preferredWidth: POPOVER_WIDTH,
      preferredMaxHeight: POPOVER_MAX_HEIGHT,
      viewportWidth: window.innerWidth,
      viewportHeight: window.innerHeight
    });
  }

  function toggleOpen(e: MouseEvent): void {
    e.stopPropagation();
    if (!open) {
      updateLayout();
      open = true;
    } else {
      open = false;
    }
  }

  $effect(() => {
    if (!open) return;
    updateLayout();
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (target && rootEl && !rootEl.contains(target) && (!dialogEl || !dialogEl.contains(target))) {
        open = false;
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') open = false;
    };
    const onViewportChange = (e: Event) => {
      // Ignore scrolling inside the popover's own options list.
      if (dialogEl && e.target instanceof Node && dialogEl.contains(e.target)) return;
      updateLayout();
    };
    window.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('resize', onViewportChange);
    window.addEventListener('scroll', onViewportChange, true);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('resize', onViewportChange);
      window.removeEventListener('scroll', onViewportChange, true);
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

  function setDateRange(dateFrom: string, dateTo: string): void {
    onChange({ ...filter, dateFrom, dateTo });
  }

  function isoDaysAgo(days: number): string {
    const d = new Date();
    d.setDate(d.getDate() - days);
    const yyyy = d.getFullYear();
    const mm = String(d.getMonth() + 1).padStart(2, '0');
    const dd = String(d.getDate()).padStart(2, '0');
    return `${yyyy}-${mm}-${dd}`;
  }

  function applyDatePreset(preset: 'today' | '7d' | '30d' | 'ytd'): void {
    const today = isoDaysAgo(0);
    if (preset === 'today') {
      setDateRange(today, today);
    } else if (preset === '7d') {
      setDateRange(isoDaysAgo(7), today);
    } else if (preset === '30d') {
      setDateRange(isoDaysAgo(30), today);
    } else {
      const y = new Date().getFullYear();
      setDateRange(`${y}-01-01`, today);
    }
  }

  function selectAllVisible(): void {
    const merged = new Set([...filter.selected, ...visibleOptions.map((o) => o.value)]);
    onChange({ ...filter, selected: [...merged] });
  }

  function clear(): void {
    onChange({ pattern: '', selected: [], dateFrom: '', dateTo: '' });
  }
</script>

<span bind:this={rootEl} class="relative inline-flex items-center">
  <button
    bind:this={triggerEl}
    type="button"
    onclick={toggleOpen}
    class="ml-1 inline-flex items-center gap-0.5 rounded px-1 py-0.5 text-[10px] transition-colors"
    style={active
      ? 'background: var(--accent-strong); color: #ffffff;'
      : 'color: var(--text-muted);'}
    title={isDate ? `Filter ${label} (date range or values)` : `Filter ${label} (* and ? wildcards supported)`}
    aria-label={`Filter ${label}`}
  >
    {#if isDate}
      <Calendar size={11} />
    {:else}
      <ListFilter size={12} />
    {/if}
    {#if filter.selected.length > 0}
      <span>{filter.selected.length}</span>
    {/if}
  </button>

  {#if open}
    <div
      bind:this={dialogEl}
      class="fixed z-50 flex flex-col rounded-lg border p-2.5 text-left font-normal normal-case shadow-2xl"
      style={`left: ${layout.left}px; top: ${layout.top}px; width: ${layout.width}px; max-height: ${layout.maxHeight}px; background: var(--bg-main); border-color: var(--border-color); color: var(--text-main);`}
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.stopPropagation()}
      role="dialog"
      tabindex="-1"
      aria-label={`${label} auto-filter`}
    >
      <div class="mb-1.5 flex shrink-0 items-center justify-between text-[11px] font-semibold">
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

      {#if isDate}
        <div class="mb-2 shrink-0 space-y-1.5 rounded-md border p-2" style="border-color: var(--border-color); background: var(--bg-card);">
          <div class="grid grid-cols-2 gap-1.5 text-[10.5px]">
            <label class="flex flex-col gap-0.5">
              <span class="font-medium" style="color: var(--text-muted);">From</span>
              <input
                type="date"
                value={filter.dateFrom ?? ''}
                max={filter.dateTo || undefined}
                onchange={(e) => setDateRange((e.currentTarget as HTMLInputElement).value, filter.dateTo ?? '')}
                class="w-full px-1.5 py-1 font-mono text-[11px]"
              />
            </label>
            <label class="flex flex-col gap-0.5">
              <span class="font-medium" style="color: var(--text-muted);">To</span>
              <input
                type="date"
                value={filter.dateTo ?? ''}
                min={filter.dateFrom || undefined}
                onchange={(e) => setDateRange(filter.dateFrom ?? '', (e.currentTarget as HTMLInputElement).value)}
                class="w-full px-1.5 py-1 font-mono text-[11px]"
              />
            </label>
          </div>
          <div class="flex flex-wrap items-center gap-1 text-[10px]">
            <button
              type="button"
              onclick={() => applyDatePreset('today')}
              class="rounded border px-1.5 py-0.5 font-medium"
              style="border-color: var(--border-color); background: var(--bg-main); color: var(--text-main);"
            >
              Today
            </button>
            <button
              type="button"
              onclick={() => applyDatePreset('7d')}
              class="rounded border px-1.5 py-0.5 font-medium"
              style="border-color: var(--border-color); background: var(--bg-main); color: var(--text-main);"
            >
              7d
            </button>
            <button
              type="button"
              onclick={() => applyDatePreset('30d')}
              class="rounded border px-1.5 py-0.5 font-medium"
              style="border-color: var(--border-color); background: var(--bg-main); color: var(--text-main);"
            >
              30d
            </button>
            <button
              type="button"
              onclick={() => applyDatePreset('ytd')}
              class="rounded border px-1.5 py-0.5 font-medium"
              style="border-color: var(--border-color); background: var(--bg-main); color: var(--text-main);"
            >
              YTD
            </button>
            {#if filter.dateFrom || filter.dateTo}
              <button
                type="button"
                onclick={() => setDateRange('', '')}
                class="ml-auto underline"
                style="color: var(--status-err-fg);"
              >
                Reset dates
              </button>
            {/if}
          </div>
        </div>
      {/if}

      <input
        type="search"
        value={filter.pattern}
        oninput={(e) => setPattern((e.currentTarget as HTMLInputElement).value)}
        placeholder="Search or wildcard (*, ?)…"
        class="mb-2 w-full shrink-0 px-2 py-1 text-xs"
      />

      <div class="mb-1.5 flex shrink-0 items-center justify-between text-[11px]">
        <button type="button" onclick={selectAllVisible} class="underline" style="color: var(--accent);">
          Select visible ({visibleOptions.length})
        </button>
        {#if active}
          <button type="button" onclick={clear} class="underline" style="color: var(--status-err-fg);">
            Clear
          </button>
        {/if}
      </div>

      <div class="min-h-0 flex-1 space-y-0.5 overflow-y-auto pr-1 text-xs">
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
