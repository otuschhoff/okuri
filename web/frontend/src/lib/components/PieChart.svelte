<script lang="ts">
  export interface PieSlice {
    label: string;
    value: number;
  }

  interface Props {
    slices: PieSlice[];
    total: number;
  }

  let { slices, total }: Props = $props();

  const PALETTE = [
    '#38bdf8', // sky
    '#34d399', // emerald
    '#a78bfa', // violet
    '#fbbf24', // amber
    '#fb7185', // rose
    '#2dd4bf', // teal
    '#818cf8', // indigo
    '#94a3b8'  // slate
  ];

  const R = 42;
  const C = 2 * Math.PI * R;

  const segments = $derived.by(() => {
    const sum = total > 0 ? total : slices.reduce((acc, s) => acc + s.value, 0);
    if (sum <= 0) return [];
    let offset = 0;
    return slices
      .filter((s) => s.value > 0)
      .map((s, idx) => {
        const frac = s.value / sum;
        const length = frac * C;
        const seg = {
          label: s.label,
          value: s.value,
          pct: Math.round(frac * 100),
          color: PALETTE[idx % PALETTE.length],
          dasharray: `${length} ${C - length}`,
          dashoffset: -offset
        };
        offset += length;
        return seg;
      });
  });
</script>

{#if segments.length === 0}
  <p class="py-6 text-center text-xs" style="color: var(--text-muted);">No data available.</p>
{:else}
  <div class="flex flex-col items-center gap-4 sm:flex-row sm:items-center">
    <svg viewBox="0 0 110 110" class="h-32 w-32 shrink-0" role="img" aria-label="Distribution pie chart">
      <circle cx="55" cy="55" r={R} fill="none" stroke="var(--bg-card)" stroke-width="18" />
      {#each segments as seg}
        <circle
          cx="55"
          cy="55"
          r={R}
          fill="none"
          stroke={seg.color}
          stroke-width="18"
          stroke-dasharray={seg.dasharray}
          stroke-dashoffset={seg.dashoffset}
          transform="rotate(-90 55 55)"
        >
          <title>{seg.label}: {seg.value.toLocaleString()} ({seg.pct}%)</title>
        </circle>
      {/each}
      <text
        x="55"
        y="53"
        text-anchor="middle"
        fill="var(--text-main)"
        font-size="13"
        font-weight="700"
      >
        {total.toLocaleString()}
      </text>
      <text
        x="55"
        y="65"
        text-anchor="middle"
        fill="var(--text-muted)"
        font-size="7.5"
      >
        TOTAL
      </text>
    </svg>

    <ul class="min-w-0 flex-1 space-y-1.5 text-xs">
      {#each segments as seg}
        <li class="flex items-center justify-between gap-2">
          <span class="flex min-w-0 items-center gap-1.5">
            <span class="h-2.5 w-2.5 shrink-0 rounded-sm" style="background: {seg.color};"></span>
            <span class="truncate">{seg.label}</span>
          </span>
          <span class="shrink-0 font-mono text-[11px]" style="color: var(--text-muted);">
            {seg.value.toLocaleString()} ({seg.pct}%)
          </span>
        </li>
      {/each}
    </ul>
  </div>
{/if}
