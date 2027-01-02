<script lang="ts">
  import { Package } from '@lucide/svelte';
  import { computeDecimalColumnLayout } from '../decimalAlign';
  import { formatNumber } from '../labels';
  import {
    buildPackingTree,
    formatDimensionsMM,
    formatWeightKg,
    type PackingNode,
    type PackingTreeNode
  } from '../packing';
  import DecimalNumber from './DecimalNumber.svelte';
  import PackageTypeIcon from './PackageTypeIcon.svelte';
  import type { NavTab } from './Sidebar.svelte';

  interface Props {
    nodes: PackingNode[];
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { nodes, onNavigate }: Props = $props();

  const tree = $derived(buildPackingTree(nodes));
  const itemQtyLayout = $derived(
    computeDecimalColumnLayout(
      nodes
        .filter((n) => n.is_part)
        .map((n) => `${formatNumber(n.quantity)} ${formatUnitLabel(n.quantity_unit)}`.trim())
    )
  );

  function containerTitle(n: PackingNode): string {
    const desc = (n.description ?? '').trim();
    const code = (n.packing_code ?? '').trim();
    if (desc && code && desc.toLowerCase() !== code.toLowerCase()) {
      return desc;
    }
    if (code) {
      return n.numeration > 0 && !desc ? `${code} #${n.numeration}` : code;
    }
    return desc || `Unit #${n.numeration || 1}`;
  }

  function showCodeBadge(n: PackingNode): boolean {
    const code = (n.packing_code ?? '').trim();
    const title = containerTitle(n);
    return Boolean(code && !title.toLowerCase().startsWith(code.toLowerCase()));
  }

  function formatUnitLabel(unit?: string): string {
    const u = (unit ?? '').trim().toUpperCase();
    if (!u || u === 'ST' || u === 'PCS' || u === 'EA' || u === 'PCE') return 'pcs';
    return unit!.trim();
  }
  function containerMeta(n: PackingNode): { dims: string; gross: string; tare: string } {
    return {
      dims: formatDimensionsMM(n.length, n.width, n.height),
      gross: formatWeightKg(n.gross_weight),
      tare: formatWeightKg(n.tare)
    };
  }
</script>

{#snippet renderContainer(branch: PackingTreeNode, depth: number)}
  <div
    class="rounded-lg border"
    style="border-color: var(--border-color); background: var(--bg-card); margin-left: {depth > 0 ? depth * 14 : 0}px;"
  >
    <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-[11px]">
      <div class="flex min-w-0 items-center gap-2">
        <PackageTypeIcon packageType={branch.node.packing_code || branch.node.description} size={18} />
        <span class="truncate font-semibold" style="color: var(--text-main);">
          {containerTitle(branch.node)}
        </span>
        {#if showCodeBadge(branch.node)}
          <span
            class="rounded px-1.5 py-0.5 text-[10px] font-medium"
            style="background: var(--bg-subtle); color: var(--text-muted);"
          >
            {branch.node.packing_code}
          </span>
        {/if}
        {#if branch.node.tracking_number}
          <a
            href={`/tracking-ids/${encodeURIComponent(branch.node.tracking_number)}`}
            onclick={(e) => {
              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate) {
                e.preventDefault();
                onNavigate('tracking-ids', branch.node.tracking_number);
              }
            }}
            class="select-text rounded px-1.5 py-0.5 font-mono text-[10px] font-semibold underline-offset-2 hover:underline"
            style="background: var(--bg-subtle); color: var(--accent);"
            title="Inspect parcel tracking timeline"
          >
            {branch.node.tracking_number}
          </a>
        {:else if branch.node.nve}
          <span
            class="select-text rounded px-1.5 py-0.5 font-mono text-[10px]"
            style="background: var(--bg-subtle); color: var(--text-muted);"
            title="SSCC / NVE"
          >
            NVE {branch.node.nve}
          </span>
        {/if}
      </div>
      <div class="flex shrink-0 items-center gap-3 font-mono text-[10.5px] tabular-nums" style="color: var(--text-muted);">
        {#if containerMeta(branch.node).dims}
          <span title="Dimensions (L × W × H)">{containerMeta(branch.node).dims}</span>
        {/if}
        {#if containerMeta(branch.node).gross}
          <span
            class="font-semibold"
            style="color: var(--text-main);"
            title={containerMeta(branch.node).tare ? `Gross weight (tare: ${containerMeta(branch.node).tare})` : 'Gross weight'}
          >
            {containerMeta(branch.node).gross}
            {#if containerMeta(branch.node).tare}
              <span class="font-normal" style="color: var(--text-muted);">(tare {containerMeta(branch.node).tare})</span>
            {/if}
          </span>
        {/if}
      </div>
    </div>

    {#if branch.items.length > 0}
      <div class="border-t px-3 py-1.5" style="border-color: var(--border-color); background: var(--bg-subtle);">
        <table class="w-full border-collapse text-[11px]">
          <tbody>
            {#each branch.items as item (item.guid || `${item.part}-${item.numeration}`)}
              <tr class="border-b last:border-b-0" style="border-color: var(--border-color);">
                <td class="w-4 py-1 pr-1.5 align-top">
                  <Package class="mt-0.5 h-3 w-3 opacity-60" style="color: var(--text-muted);" />
                </td>
                <td class="whitespace-nowrap py-1 pr-3 font-mono font-semibold">
                  {#if item.part}
                    <a
                      href={`/products/${encodeURIComponent(item.part)}`}
                      onclick={(e) => {
                        if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0 && onNavigate) {
                          e.preventDefault();
                          onNavigate('products', item.part);
                        }
                      }}
                      class="underline-offset-2 hover:underline"
                      style="color: var(--accent);"
                    >
                      {item.part}
                    </a>
                  {:else}
                    <span style="color: var(--text-muted);">—</span>
                  {/if}
                </td>
                <td class="w-full py-1 pr-3" style="color: var(--text-muted);">
                  {item.description || ''}
                </td>
                <td class="whitespace-nowrap py-1 text-right font-mono font-semibold tabular-nums" style="color: var(--text-main);">
                  <DecimalNumber
                    value={`${formatNumber(item.quantity)} ${formatUnitLabel(item.quantity_unit)}`.trim()}
                    layout={itemQtyLayout}
                  />
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}

    {#if branch.containers.length > 0}
      <div class="space-y-1.5 border-t p-2" style="border-color: var(--border-color);">
        {#each branch.containers as child (child.node.guid || child.node.numeration)}
          {@render renderContainer(child, depth + 1)}
        {/each}
      </div>
    {/if}
  </div>
{/snippet}

{#if tree.roots.length === 0 && tree.orphanItems.length === 0}
  <p class="text-xs" style="color: var(--text-muted);">No handling units recorded for this shipment.</p>
{:else}
  <div class="space-y-1.5">
    {#each tree.roots as root (root.node.guid || root.node.numeration)}
      {@render renderContainer(root, 0)}
    {/each}

    {#if tree.orphanItems.length > 0}
      <div class="rounded-lg border px-3 py-2 text-[11px]" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="mb-1 text-[10px] font-bold uppercase" style="color: var(--text-muted);">
          Unassigned Packed Items ({tree.orphanItems.length})
        </div>
        <table class="w-full border-collapse">
          <tbody>
            {#each tree.orphanItems as item (item.guid || item.numeration)}
              <tr class="border-b last:border-b-0" style="border-color: var(--border-color);">
                <td class="whitespace-nowrap py-1 pr-3 font-mono font-semibold">{item.part || '—'}</td>
                <td class="w-full py-1 pr-3" style="color: var(--text-muted);">{item.description || ''}</td>
                <td class="whitespace-nowrap py-1 text-right font-mono font-semibold tabular-nums">
                  {formatNumber(item.quantity)} {formatUnitLabel(item.quantity_unit)}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </div>
{/if}
