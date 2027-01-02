<script lang="ts">
  import { incotermInfo } from '../labels';

  interface Props {
    code?: string;
  }

  let { code = '' }: Props = $props();
  let open = $state(false);

  const trimmed = $derived((code || '').trim());
  const info = $derived(incotermInfo(trimmed));
</script>

{#if trimmed}
  <span class="relative inline-flex items-center gap-1">
    <strong class="font-mono" style="color: var(--text-main);">{trimmed}</strong>
    {#if info}
      <button
        type="button"
        onclick={(e) => {
          e.stopPropagation();
          open = !open;
        }}
        onblur={() => (open = false)}
        title={`${info.code} — ${info.name}: ${info.summary}`}
        aria-label={`Explain Incoterm ${info.code}`}
        class="inline-flex h-3.5 w-3.5 items-center justify-center rounded-full border text-[9px] font-bold leading-none opacity-55 transition-opacity hover:opacity-100 focus:opacity-100"
        style="border-color: var(--text-muted); color: var(--text-muted);"
      >
        ?
      </button>
      {#if open}
        <span
          role="tooltip"
          class="absolute right-0 top-5 z-40 w-64 rounded-lg border p-2.5 text-left text-[11px] font-normal leading-snug shadow-xl"
          style="background: var(--bg-main); border-color: var(--border-color); color: var(--text-main);"
        >
          <span class="block font-bold">{info.code} — {info.name}</span>
          <span class="mt-0.5 block" style="color: var(--text-muted);">{info.summary}</span>
        </span>
      {/if}
    {/if}
  </span>
{/if}
