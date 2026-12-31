<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    title: string;
    open: boolean;
    onClose: () => void;
    children: Snippet;
  }

  const STORAGE_KEY = 'okuri_detail_pane_width_v1';
  const DEFAULT_WIDTH = 560;
  const MIN_WIDTH = 340;

  function loadWidth(): number {
    if (typeof window === 'undefined') return DEFAULT_WIDTH;
    try {
      const raw = Number.parseInt(window.localStorage.getItem(STORAGE_KEY) ?? '', 10);
      if (Number.isFinite(raw) && raw >= MIN_WIDTH) return raw;
    } catch {
      // Ignore storage errors.
    }
    return DEFAULT_WIDTH;
  }

  let { title, open, onClose, children }: Props = $props();
  let width = $state<number>(loadWidth());
  let resizing = $state(false);

  function saveWidth(w: number): void {
    try {
      window.localStorage.setItem(STORAGE_KEY, String(Math.round(w)));
    } catch {
      // Ignore storage errors.
    }
  }

  function startResize(e: PointerEvent): void {
    e.preventDefault();
    resizing = true;
    const target = e.currentTarget as HTMLElement;
    target.setPointerCapture(e.pointerId);
    const maxW = Math.max(MIN_WIDTH, Math.floor(window.innerWidth * 0.9));

    const onMove = (ev: PointerEvent) => {
      const next = Math.min(maxW, Math.max(MIN_WIDTH, window.innerWidth - ev.clientX));
      width = next;
    };
    const onUp = (ev: PointerEvent) => {
      resizing = false;
      target.releasePointerCapture(ev.pointerId);
      target.removeEventListener('pointermove', onMove);
      target.removeEventListener('pointerup', onUp);
      target.removeEventListener('pointercancel', onUp);
      saveWidth(width);
    };
    target.addEventListener('pointermove', onMove);
    target.addEventListener('pointerup', onUp);
    target.addEventListener('pointercancel', onUp);
  }

  function resetWidth(): void {
    width = DEFAULT_WIDTH;
    saveWidth(DEFAULT_WIDTH);
  }
</script>

{#if open}
  <div
    class="fixed inset-y-0 right-0 z-40 flex max-w-[95vw] flex-col border-l shadow-2xl"
    style="width: {width}px; background: var(--bg-main); border-color: var(--border-color);"
  >
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize detail pane"
      title="Drag to resize · Double-click to reset"
      onpointerdown={startResize}
      ondblclick={resetWidth}
      class="absolute inset-y-0 -left-1 z-50 w-2 cursor-col-resize transition-colors"
      style={resizing ? 'background: var(--accent); opacity: 0.5;' : ''}
    ></div>
    <div
      class="flex items-center justify-between border-b px-4 py-3"
      style="border-color: var(--border-color);"
    >
      <h2 class="truncate text-sm font-bold">{title}</h2>
      <button
        type="button"
        onclick={onClose}
        class="shrink-0 rounded px-2 py-1 text-xs"
        style="background: var(--bg-hover);"
      >
        Close
      </button>
    </div>
    <div class="flex-1 overflow-y-auto p-4">
      {@render children()}
    </div>
  </div>
{/if}
