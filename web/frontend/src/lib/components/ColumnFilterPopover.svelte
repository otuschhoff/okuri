<script lang="ts">
  import { ListFilter, X } from '@lucide/svelte';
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
    onChange: (next: ColumnFilterState) => void;
  }

  let { label, options, filter, onChange }: Props = $props();

  const POPOVER_WIDTH = 336;
  const POPOVER_MAX_HEIGHT = 400;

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
    bind:this={triggerEl}
    type="button"
    onclick={toggleOpen}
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
