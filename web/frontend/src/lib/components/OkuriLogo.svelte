<script lang="ts">
  interface Props {
    size?: number;
    className?: string;
  }

  let { size = 44, className = '' }: Props = $props();
</script>

<svg
  xmlns="http://www.w3.org/2000/svg"
  viewBox="0 0 64 64"
  width={size}
  height={size}
  class={className}
  role="img"
  aria-label="okuri isometric shipping box logo with 送り"
>
  <defs>
    <linearGradient id="okuri-box-top" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#1e293b" />
      <stop offset="100%" stop-color="#0f172a" />
    </linearGradient>
    <linearGradient id="okuri-box-left" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#162235" />
      <stop offset="100%" stop-color="#0b1220" />
    </linearGradient>
    <linearGradient id="okuri-box-right" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#1e293b" />
      <stop offset="100%" stop-color="#0f172a" />
    </linearGradient>
    <linearGradient id="okuri-border" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#7dd3fc" />
      <stop offset="55%" stop-color="#38bdf8" />
      <stop offset="100%" stop-color="#0284c7" />
    </linearGradient>
    <linearGradient id="okuri-tape" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#7dd3fc" />
      <stop offset="100%" stop-color="#0284c7" />
    </linearGradient>
  </defs>

  <polygon points="32,4 58,18 32,32 6,18" fill="url(#okuri-box-top)" />
  <polygon points="6,18 32,32 32,60 6,46" fill="url(#okuri-box-left)" />
  <polygon points="58,18 32,32 32,60 58,46" fill="url(#okuri-box-right)" />
  <polygon
    points="32,8.2 54.1,20.1 54.1,43.9 32,55.8 9.9,43.9 9.9,20.1"
    fill="none"
    stroke="#38bdf8"
    stroke-opacity="0.22"
    stroke-width="1"
    stroke-linejoin="round"
  />
  <polygon points="19.5,10.8 25.5,7.5 44.5,17.8 38.5,21.1" fill="url(#okuri-tape)" fill-opacity="0.92" />
  <path
    d="M 6 18 L 32 32 L 58 18 M 32 32 L 32 60"
    fill="none"
    stroke="#e0f2fe"
    stroke-opacity="0.85"
    stroke-width="1.9"
    stroke-linecap="round"
    stroke-linejoin="round"
  />
  <g transform="translate(19.5, 39) skewY(28.3)">
    <text
      x="0"
      y="5.8"
      text-anchor="middle"
      fill="#e0f2fe"
      font-family="'Noto Sans CJK JP', 'Hiragino Kaku Gothic ProN', 'Yu Gothic', 'Meiryo', sans-serif"
      font-size="16.5"
      font-weight="700"
    >送</text>
  </g>
  <g transform="translate(44.5, 39) skewY(-28.3)">
    <text
      x="0"
      y="5.8"
      text-anchor="middle"
      fill="#7dd3fc"
      font-family="'Noto Sans CJK JP', 'Hiragino Kaku Gothic ProN', 'Yu Gothic', 'Meiryo', sans-serif"
      font-size="16.0"
      font-weight="700"
    >り</text>
  </g>
  <polygon
    points="32,4 58,18 58,46 32,60 6,46 6,18"
    fill="none"
    stroke="url(#okuri-border)"
    stroke-width="2.6"
    stroke-linejoin="round"
  />
</svg>
