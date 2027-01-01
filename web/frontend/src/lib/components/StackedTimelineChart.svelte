<script lang="ts">
  import { formatState } from '../labels';

  export interface TimelinePoint {
    period: string;
    counts: Record<string, number>;
    total: number;
  }

  interface Props {
    points: TimelinePoint[];
  }

  let { points }: Props = $props();

  const STATE_STYLES: Record<string, { fill: string; stroke: string }> = {
    D: { fill: '#2E8B57', stroke: '#1B5E3A' },
    O: { fill: '#5B84B1', stroke: '#2B4C73' },
    E: { fill: '#C98A3E', stroke: '#7D4F19' },
    V: { fill: '#5A9A78', stroke: '#2A5B41' },
    F: { fill: '#856BB3', stroke: '#4B3573' },
    S: { fill: '#4D8F99', stroke: '#24555D' },
    R: { fill: '#A46A8E', stroke: '#62324F' },
    C: { fill: '#7B8A9B', stroke: '#424E5B' },
    X: { fill: '#B85C5C', stroke: '#6E2B2B' },
    UNSET: { fill: '#64748B', stroke: '#334155' }
  };

  function styleFor(st: string): { fill: string; stroke: string } {
    return STATE_STYLES[st] ?? { fill: '#7B8A9B', stroke: '#424E5B' };
  }

  const allStates = $derived.by(() => {
    const set = new Set<string>();
    for (const p of points) {
      for (const st of Object.keys(p.counts)) {
        if ((p.counts[st] ?? 0) > 0) set.add(st);
      }
    }
    return [...set].sort();
  });

  const maxTotal = $derived(Math.max(1, ...points.map((p) => p.total)));

  const W = 920;
  const H = 220;
  const PAD_L = 42;
  const PAD_R = 14;
  const PAD_T = 14;
  const PAD_B = 38;
  const PLOT_W = W - PAD_L - PAD_R;
  const PLOT_H = H - PAD_T - PAD_B;

  const bars = $derived.by(() => {
    if (points.length === 0) return [];
    const slotW = PLOT_W / points.length;
    const barW = Math.max(4, Math.min(26, slotW * 0.72));
    return points.map((p, idx) => {
      const x = PAD_L + idx * slotW + (slotW - barW) / 2;
      let yCursor = PAD_T + PLOT_H;
      const segs: { state: string; count: number; y: number; h: number; fill: string; stroke: string }[] = [];
      for (const st of allStates) {
        const cnt = p.counts[st] ?? 0;
        if (cnt <= 0) continue;
        const h = (cnt / maxTotal) * PLOT_H;
        yCursor -= h;
        const tone = styleFor(st);
        segs.push({ state: st, count: cnt, y: yCursor, h, fill: tone.fill, stroke: tone.stroke });
      }
      return { period: p.period, total: p.total, x, barW, segs, showLabel: points.length <= 18 || idx % Math.ceil(points.length / 14) === 0 };
    });
  });

  const yTicks = $derived([0, 0.25, 0.5, 0.75, 1].map((f) => ({
    val: Math.round(maxTotal * f),
    y: PAD_T + PLOT_H * (1 - f)
  })));
</script>

{#if points.length === 0}
  <p class="py-8 text-center text-xs" style="color: var(--text-muted);">
    No consignment timeline data matches the active filters.
  </p>
{:else}
  <div class="space-y-3">
    <div class="flex flex-wrap items-center gap-3 text-xs">
      {#each allStates as st}
        <span class="inline-flex items-center gap-1.5">
          <span
            class="h-3 w-3 rounded-sm"
            style="background: {styleFor(st).fill}; border: 1.5px solid {styleFor(st).stroke};"
          ></span>
          <span>{formatState(st)}</span>
        </span>
      {/each}
    </div>

    <div class="overflow-x-auto">
      <svg viewBox="0 0 {W} {H}" class="h-56 w-full min-w-[600px]" role="img" aria-label="Consignments stacked timeline chart">
        {#each yTicks as tick}
          <line
            x1={PAD_L}
            y1={tick.y}
            x2={W - PAD_R}
            y2={tick.y}
            stroke="var(--border-color)"
            stroke-dasharray="3,3"
            stroke-width="0.8"
          />
          <text
            x={PAD_L - 6}
            y={tick.y + 3.5}
            text-anchor="end"
            fill="var(--text-muted)"
            font-size="9.5"
          >
            {tick.val}
          </text>
        {/each}

        {#each bars as b}
          {#each b.segs as seg}
            <rect
              x={b.x}
              y={seg.y}
              width={b.barW}
              height={Math.max(1, seg.h)}
              fill={seg.fill}
              fill-opacity="0.88"
              stroke={seg.stroke}
              stroke-width="1"
            >
              <title>{b.period} · {formatState(seg.state)}: {seg.count} (total {b.total})</title>
            </rect>
          {/each}
          {#if b.showLabel}
            <text
              x={b.x + b.barW / 2}
              y={PAD_T + PLOT_H + 14}
              text-anchor="middle"
              fill="var(--text-muted)"
              font-size="9"
            >
              {b.period}
            </text>
          {/if}
        {/each}
      </svg>
    </div>
  </div>
{/if}
