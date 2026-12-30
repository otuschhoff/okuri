<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    title: string;
    open: boolean;
    onClose: () => void;
    children: Snippet;
  }

  let { title, open, onClose, children }: Props = $props();
</script>

{#if open}
  <div class="fixed inset-y-0 right-0 z-40 flex w-full max-w-xl flex-col border-l shadow-2xl"
    style="background: var(--bg-main); border-color: var(--border-color);"
  >
    <div
      class="flex items-center justify-between border-b px-4 py-3"
      style="border-color: var(--border-color);"
    >
      <h2 class="text-sm font-bold">{title}</h2>
      <button
        type="button"
        onclick={onClose}
        class="rounded px-2 py-1 text-xs"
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
