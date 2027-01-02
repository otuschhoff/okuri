<script lang="ts">
  import { splitDecimalParts, type DecimalColumnLayout } from '../decimalAlign';

  interface Props {
    value: string;
    layout: DecimalColumnLayout;
    className?: string;
    style?: string;
    title?: string;
  }

  let { value, layout, className = '', style = '', title }: Props = $props();

  const parts = $derived(layout.aligned ? splitDecimalParts(value) : null);
</script>

{#if parts}
  <span
    class={`inline-flex items-baseline justify-end whitespace-pre font-mono tabular-nums ${className}`}
    {style}
    {title}
  ><span>{parts.intPart}</span>{#if layout.maxFracChars > 0}<span class="inline-block text-left" style={`width: ${layout.maxFracChars}ch;`}>{parts.fracPart}</span>{/if}{#if layout.maxSuffixChars > 0}<span class="inline-block text-left" style={`width: ${layout.maxSuffixChars}ch;`}>{parts.suffix}</span>{/if}</span>
{:else}
  <span class={className} {style} {title}>{value}</span>
{/if}
