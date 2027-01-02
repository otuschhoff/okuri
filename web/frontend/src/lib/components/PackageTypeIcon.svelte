<script lang="ts">
  import { classifyPackageType } from '../packing';

  interface Props {
    packageType?: string;
    size?: number;
  }

  let { packageType = '', size = 18 }: Props = $props();

  const meta = $derived(classifyPackageType(packageType));
</script>

<svg
  xmlns="http://www.w3.org/2000/svg"
  viewBox="0 0 20 20"
  width={size}
  height={size}
  class="shrink-0"
  role="img"
  aria-label={meta.label}
>
  {#if meta.kind === 'envelope'}
    <rect x="1.8" y="4.2" width="16.4" height="11.6" rx="2" fill={meta.fill} stroke={meta.stroke} stroke-width="1.35" />
    <path d="M2.4 5.2 L10 10.8 L17.6 5.2" fill="none" stroke={meta.accent} stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
    <path d="M2.5 14.8 L7.4 10.5 M17.5 14.8 L12.6 10.5" fill="none" stroke={meta.stroke} stroke-width="1" stroke-opacity="0.6" />
  {:else if meta.kind === 'bag'}
    <path
      d="M5.2 6.2 H14.8 L16.2 16.4 A1.4 1.4 0 0 1 14.8 18 H5.2 A1.4 1.4 0 0 1 3.8 16.4 Z"
      fill={meta.fill}
      stroke={meta.stroke}
      stroke-width="1.35"
      stroke-linejoin="round"
    />
    <path d="M7.2 6.2 V4.6 A2.8 2.8 0 0 1 12.8 4.6 V6.2" fill="none" stroke={meta.accent} stroke-width="1.4" stroke-linecap="round" />
    <line x1="6.4" y1="10.2" x2="13.6" y2="10.2" stroke={meta.accent} stroke-width="1.2" stroke-linecap="round" />
  {:else if meta.kind === 'pallet'}
    <!-- Stacked load -->
    <rect x="3.5" y="2.6" width="13" height="9.2" rx="1.4" fill={meta.fill} stroke={meta.stroke} stroke-width="1.3" />
    <line x1="10" y1="2.6" x2="10" y2="11.8" stroke={meta.stroke} stroke-width="1" stroke-opacity="0.65" />
    <!-- Pallet deck & blocks -->
    <rect x="1.8" y="12.6" width="16.4" height="2.1" rx="0.6" fill={meta.accent} />
    <rect x="2.6" y="14.7" width="2.8" height="2.8" rx="0.5" fill={meta.stroke} />
    <rect x="8.6" y="14.7" width="2.8" height="2.8" rx="0.5" fill={meta.stroke} />
    <rect x="14.6" y="14.7" width="2.8" height="2.8" rx="0.5" fill={meta.stroke} />
  {:else if meta.kind === 'crate'}
    <rect x="2.4" y="2.8" width="15.2" height="14.4" rx="1.4" fill={meta.fill} stroke={meta.stroke} stroke-width="1.4" />
    <line x1="2.6" y1="6.6" x2="17.4" y2="6.6" stroke={meta.stroke} stroke-width="1.15" />
    <line x1="2.6" y1="13.4" x2="17.4" y2="13.4" stroke={meta.stroke} stroke-width="1.15" />
    <line x1="5.2" y1="6.6" x2="14.8" y2="13.4" stroke={meta.accent} stroke-width="1.35" stroke-linecap="round" />
  {:else if meta.kind === 'case'}
    <path d="M7.6 4.4 V2.8 A1 1 0 0 1 8.6 1.8 H11.4 A1 1 0 0 1 12.4 2.8 V4.4" fill="none" stroke={meta.accent} stroke-width="1.35" />
    <rect x="3.4" y="4.4" width="13.2" height="11.6" rx="2" fill={meta.fill} stroke={meta.stroke} stroke-width="1.35" />
    <line x1="6.8" y1="4.8" x2="6.8" y2="15.6" stroke={meta.accent} stroke-width="1.15" />
    <line x1="13.2" y1="4.8" x2="13.2" y2="15.6" stroke={meta.accent} stroke-width="1.15" />
    <circle cx="6.2" cy="17.4" r="1.2" fill={meta.accent} />
    <circle cx="13.8" cy="17.4" r="1.2" fill={meta.accent} />
  {:else if meta.kind === 'esd_carton'}
    <path d="M10 2.2 L17.4 5.8 V14.2 L10 17.8 L2.6 14.2 V5.8 Z" fill={meta.fill} stroke={meta.stroke} stroke-width="1.35" stroke-linejoin="round" />
    <path d="M2.6 5.8 L10 9.4 L17.4 5.8" fill="none" stroke={meta.stroke} stroke-width="1.2" />
    <!-- ESD bolt accent -->
    <path d="M10.7 7.8 L8.5 11.4 H10.4 L9.3 14.8 L12.1 10.6 H10.1 Z" fill={meta.accent} />
  {:else if meta.kind === 'heavy_box'}
    <rect x="2.4" y="3.4" width="15.2" height="13.2" rx="1.8" fill={meta.fill} stroke={meta.stroke} stroke-width="1.4" />
    <rect x="2.4" y="3.4" width="15.2" height="3.6" rx="1.2" fill={meta.accent} fill-opacity="0.22" stroke={meta.stroke} stroke-width="1.2" />
    <rect x="7.8" y="9.4" width="4.4" height="1.8" rx="0.8" fill={meta.accent} />
  {:else}
    <!-- Standard / Brown / White isometric shipping carton -->
    <path d="M10 2.2 L17.4 5.8 V14.2 L10 17.8 L2.6 14.2 V5.8 Z" fill={meta.fill} stroke={meta.stroke} stroke-width="1.35" stroke-linejoin="round" />
    <path d="M2.6 5.8 L10 9.4 L17.4 5.8 M10 9.4 V17.8" fill="none" stroke={meta.stroke} stroke-width="1.2" stroke-linejoin="round" />
    <!-- Packing tape strip across top -->
    <path d="M6.4 4.0 L13.8 7.6" fill="none" stroke={meta.accent} stroke-width="2" stroke-linecap="round" />
  {/if}
</svg>
