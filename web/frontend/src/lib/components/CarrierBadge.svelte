<script lang="ts">
  interface Props {
    carrier?: string;
    compact?: boolean;
  }

  let { carrier = '', compact = false }: Props = $props();

  const norm = $derived((carrier || '').trim().toUpperCase());
  const kind = $derived(
    norm.startsWith('DHL')
      ? 'dhl'
      : norm.startsWith('FED') || norm.startsWith('FDX')
        ? 'fedex'
        : norm.startsWith('UPS')
          ? 'ups'
          : norm === 'DPI' || norm === 'DPA'
            ? 'post'
            : norm
              ? 'other'
              : ''
  );

  const label = $derived(
    kind === 'dhl'
      ? 'DHL Express'
      : kind === 'fedex'
        ? 'FedEx'
        : kind === 'ups'
          ? 'UPS'
          : norm === 'DPI'
            ? 'Deutsche Post Int.'
            : norm === 'DPA'
              ? 'DHL Paket'
              : carrier
  );
</script>

{#if kind === 'dhl'}
  <span
    class="inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[11px] font-bold tracking-tight"
    style="background: #FFCC00; color: #D40511; border-color: #EAB308;"
    title="Carrier: DHL Express"
  >
    <svg viewBox="0 0 46 14" class={compact ? 'h-3 w-auto' : 'h-3.5 w-auto'} aria-hidden="true">
      <rect x="0" y="3" width="6" height="1.8" fill="#D40511" />
      <rect x="0" y="6.2" width="5" height="1.8" fill="#D40511" />
      <rect x="0" y="9.4" width="4" height="1.8" fill="#D40511" />
      <text
        x="8"
        y="11.5"
        fill="#D40511"
        font-family="Arial Black, DejaVu Sans, sans-serif"
        font-size="11.5"
        font-weight="900"
        font-style="italic"
      >DHL</text>
      <rect x="39" y="3" width="7" height="1.8" fill="#D40511" />
      <rect x="40" y="6.2" width="6" height="1.8" fill="#D40511" />
      <rect x="41" y="9.4" width="5" height="1.8" fill="#D40511" />
    </svg>
    {#if !compact}
      <span class="text-[10px] font-semibold" style="color: #7C1919;">Express</span>
    {/if}
  </span>
{:else if kind === 'fedex'}
  <span
    class="inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-bold"
    style="background: #FFFFFF; border-color: #C4B5FD;"
    title="Carrier: FedEx"
  >
    <svg viewBox="0 0 46 14" class={compact ? 'h-3 w-auto' : 'h-3.5 w-auto'} aria-hidden="true">
      <text
        x="1"
        y="11.5"
        fill="#4D148C"
        font-family="Arial Black, DejaVu Sans, sans-serif"
        font-size="11.5"
        font-weight="900"
      >Fed</text>
      <text
        x="24.5"
        y="11.5"
        fill="#FF6200"
        font-family="Arial Black, DejaVu Sans, sans-serif"
        font-size="11.5"
        font-weight="900"
      >Ex</text>
    </svg>
  </span>
{:else if kind === 'ups'}
  <span
    class="inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-bold"
    style="background: #351C15; color: #FFB500; border-color: #FFB500;"
    title="Carrier: UPS"
  >
    <svg viewBox="0 0 18 20" class={compact ? 'h-3.5 w-auto' : 'h-4 w-auto'} aria-hidden="true">
      <path
        d="M2 2.5 C6 1, 12 1, 16 2.5 L16 11 C16 15.2, 12.5 17.8, 9 19 C5.5 17.8, 2 15.2, 2 11 Z"
        fill="#351C15"
        stroke="#FFB500"
        stroke-width="1.6"
      />
      <text
        x="9"
        y="13"
        text-anchor="middle"
        fill="#FFB500"
        font-family="Arial, DejaVu Sans, sans-serif"
        font-size="6.8"
        font-weight="900"
      >UPS</text>
    </svg>
    {#if !compact}
      <span>UPS</span>
    {/if}
  </span>
{:else if kind === 'post'}
  <span
    class="inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[11px] font-bold"
    style="background: #FFCC00; color: #1E293B; border-color: #D97706;"
    title={`Carrier: ${label}`}
  >
    <svg viewBox="0 0 16 14" class="h-3 w-auto" aria-hidden="true">
      <rect x="1.5" y="2.5" width="13" height="9" rx="1.5" fill="none" stroke="#1E293B" stroke-width="1.6" />
      <path d="M2 3.5 L8 8 L14 3.5" fill="none" stroke="#1E293B" stroke-width="1.4" />
    </svg>
    <span>{label}</span>
  </span>
{:else if kind === 'other'}
  <span
    class="inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[11px] font-semibold"
    style="background: var(--bg-main); border-color: var(--border-color); color: var(--text-main);"
    title={`Carrier: ${label}`}
  >
    <svg viewBox="0 0 18 14" class="h-3 w-auto" aria-hidden="true">
      <rect x="1" y="2" width="10" height="8" rx="1" fill="none" stroke="currentColor" stroke-width="1.5" />
      <path d="M11 5 L14.5 5 L17 7.8 L17 10 L11 10 Z" fill="none" stroke="currentColor" stroke-width="1.5" />
      <circle cx="4.5" cy="11.2" r="1.5" fill="currentColor" />
      <circle cx="13.8" cy="11.2" r="1.5" fill="currentColor" />
    </svg>
    <span>{label}</span>
  </span>
{/if}
