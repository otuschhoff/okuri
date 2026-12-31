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

  // High-separation muted fills with darker borders (blue never adjacent to green).
  const PALETTE: { fill: string; stroke: string }[] = [
    { fill: '#5B84B1', stroke: '#2B4C73' }, // Steel Blue
    { fill: '#C98A3E', stroke: '#7D4F19' }, // Warm Ochre
    { fill: '#B85C5C', stroke: '#6E2B2B' }, // Muted Rose
    { fill: '#5A9A78', stroke: '#2A5B41' }, // Sage Green
    { fill: '#856BB3', stroke: '#4B3573' }, // Muted Violet
    { fill: '#4D8F99', stroke: '#24555D' }, // Slate Teal
    { fill: '#A46A8E', stroke: '#62324F' }, // Warm Plum
    { fill: '#7B8A9B', stroke: '#424E5B' }  // Cool Slate
  ];

  const CX = 55;
  const CY = 55;
  const R_OUT = 49;
  const R_IN = 28;

  function polar(r: number, angleRad: number): [number, number] {
    return [CX + r * Math.cos(angleRad), CY + r * Math.sin(angleRad)];
  }

  function donutArcPath(startAngle: number, endAngle: number): string {
    // Handle full 360° single-slice donut cleanly without degenerate arc.
    const span = endAngle - startAngle;
    if (span >= Math.PI * 2 - 0.0001) {
      const mid = startAngle + Math.PI;
      return donutArcPath(startAngle, mid) + ' ' + donutArcPath(mid, endAngle - 0.0001);
    }
    const [x1, y1] = polar(R_OUT, startAngle);
    const [x2, y2] = polar(R_OUT, endAngle);
    const [x3, y3] = polar(R_IN, endAngle);
    const [x4, y4] = polar(R_IN, startAngle);
    const large = span > Math.PI ? 1 : 0;
    return [
      `M ${x1.toFixed(2)} ${y1.toFixed(2)}`,
      `A ${R_OUT} ${R_OUT} 0 ${large} 1 ${x2.toFixed(2)} ${y2.toFixed(2)}`,
      `L ${x3.toFixed(2)} ${y3.toFixed(2)}`,
      `A ${R_IN} ${R_IN} 0 ${large} 0 ${x4.toFixed(2)} ${y4.toFixed(2)}`,
      'Z'
    ].join(' ');
  }

  const segments = $derived.by(() => {
    const valid = slices.filter((s) => s.value > 0);
    const sum = valid.reduce((acc, s) => acc + s.value, 0);
    if (sum <= 0) return [];
    let angle = -Math.PI / 2;
    return valid.map((s, idx) => {
      const frac = s.value / sum;
      const start = angle;
      const end = angle + frac * Math.PI * 2;
      angle = end;
      const tone = PALETTE[idx % PALETTE.length];
      return {
        label: s.label,
        value: s.value,
        pct: Math.round(frac * 100),
        fill: tone.fill,
        stroke: tone.stroke,
        path: donutArcPath(start, end)
      };
    });
  });
</script>

{#if segments.length === 0}
  <p class="py-6 text-center text-xs" style="color: var(--text-muted);">No data available.</p>
{:else}
  <div class="flex flex-col items-center gap-4 sm:flex-row sm:items-center">
    <svg viewBox="0 0 110 110" class="h-32 w-32 shrink-0" role="img" aria-label="Distribution pie chart">
      {#each segments as seg}
        <path
          d={seg.path}
          fill={seg.fill}
          fill-opacity="0.88"
          stroke={seg.stroke}
          stroke-width="1.6"
          stroke-linejoin="round"
        >
          <title>{seg.label}: {seg.value.toLocaleString()} ({seg.pct}%)</title>
        </path>
      {/each}
      <text
        x={CX}
        y="53"
        text-anchor="middle"
        fill="var(--text-main)"
        font-size="13"
        font-weight="700"
      >
        {total.toLocaleString()}
      </text>
      <text
        x={CX}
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
            <span
              class="h-3 w-3 shrink-0 rounded-sm"
              style="background: {seg.fill}; border: 1.5px solid {seg.stroke};"
            ></span>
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
