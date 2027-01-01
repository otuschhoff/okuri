<script lang="ts">
  interface Props {
    filename?: string;
    size?: number;
  }

  let { filename = '', size = 28 }: Props = $props();

  const ext = $derived.by(() => {
    const clean = (filename || '').trim().toLowerCase();
    const dot = clean.lastIndexOf('.');
    return dot >= 0 ? clean.slice(dot + 1) : '';
  });

  const styleInfo = $derived.by(() => {
    switch (ext) {
      case 'pdf':
        return { label: 'PDF', bg: '#B91C1C', stroke: '#FCA5A5' };
      case 'xml':
        return { label: 'XML', bg: '#1D4ED8', stroke: '#93C5FD' };
      case 'dat':
      case 'edi':
        return { label: 'EDI', bg: '#4338CA', stroke: '#A5B4FC' };
      case 'csv':
      case 'xlsx':
        return { label: ext.toUpperCase(), bg: '#15803D', stroke: '#86EFAC' };
      default:
        return { label: (ext || 'DOC').slice(0, 4).toUpperCase(), bg: '#475569', stroke: '#CBD5E1' };
    }
  });
</script>

<svg
  xmlns="http://www.w3.org/2000/svg"
  viewBox="0 0 28 32"
  width={size}
  height={Math.round((size * 32) / 28)}
  class="shrink-0"
  role="img"
  aria-label={`${styleInfo.label} document`}
>
  <path
    d="M4 2 H18 L25 9 V28 A2 2 0 0 1 23 30 H4 A2 2 0 0 1 2 28 V4 A2 2 0 0 1 4 2 Z"
    fill="var(--bg-main)"
    stroke={styleInfo.stroke}
    stroke-width="1.4"
  />
  <path d="M18 2 V9 H25" fill="none" stroke={styleInfo.stroke} stroke-width="1.4" stroke-linejoin="round" />
  <rect x="2.5" y="16" width="23" height="10" rx="2.5" fill={styleInfo.bg} />
  <text
    x="14"
    y="23.5"
    text-anchor="middle"
    fill="#FFFFFF"
    font-family="DejaVu Sans, Arial, sans-serif"
    font-size="7.4"
    font-weight="800"
    letter-spacing="0.2"
  >{styleInfo.label}</text>
</svg>
