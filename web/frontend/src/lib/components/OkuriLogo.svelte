<script lang="ts">
  interface Props {
    size?: number;
    className?: string;
  }

  let { size = 32, className = '' }: Props = $props();
</script>

<svg
  xmlns="http://www.w3.org/2000/svg"
  viewBox="0 0 64 64"
  width={size}
  height={size}
  class={className}
  aria-label="okuri logo"
>
  <rect x="2" y="2" width="60" height="60" rx="14" fill="#0f172a" stroke="#1e293b" stroke-width="2" />
  <polygon points="32,12 52,22 32,32 12,22" fill="#38bdf8" />
  <polygon points="12,22 32,32 32,52 12,42" fill="#0284c7" />
  <polygon points="52,22 32,32 32,52 52,42" fill="#0369a1" />
  <polygon points="22,17 42,27 38,29 18,19" fill="#e0f2fe" opacity="0.92" />
  <polyline
    points="36,39 45,34.5 45,42"
    fill="none"
    stroke="#e0f2fe"
    stroke-width="2.4"
    stroke-linecap="round"
    stroke-linejoin="round"
  />
  <line x1="36" y1="45" x2="44.5" y2="35" stroke="#e0f2fe" stroke-width="2.4" stroke-linecap="round" />
</svg>
