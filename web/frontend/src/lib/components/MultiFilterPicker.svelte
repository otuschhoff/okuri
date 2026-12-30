<script lang="ts">
  interface Props {
    label: string;
    options: { value: string; label: string }[];
    selected: string[];
    onChange: (next: string[]) => void;
  }

  let { label, options, selected, onChange }: Props = $props();

  function toggle(val: string): void {
    if (selected.includes(val)) {
      onChange(selected.filter((s) => s !== val));
    } else {
      onChange([...selected, val]);
    }
  }
</script>

<div class="flex flex-wrap items-center gap-1.5" role="group" aria-label={label}>
  <span class="mr-1 text-xs font-medium" style="color: var(--text-muted);">{label}:</span>
  {#each options as opt}
    <button
      type="button"
      onclick={() => toggle(opt.value)}
      class="rounded-full border px-2.5 py-0.5 text-xs font-medium transition-colors"
      style={selected.includes(opt.value)
        ? 'background: var(--accent-strong); border-color: var(--accent-strong); color: #ffffff;'
        : 'background: var(--bg-card); border-color: var(--border-color); color: var(--text-main);'}
    >
      {opt.label}
    </button>
  {/each}
</div>
