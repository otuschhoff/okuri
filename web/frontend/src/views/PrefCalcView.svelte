<script lang="ts">
  import { apiRequest } from '../lib/api';

  let partNumber = $state('');
  let agreement = $state('EU-JP');
  let exWorksPrice = $state('100.00');
  let maxNonOriginPct = $state('40');
  let result = $state<Record<string, unknown> | null>(null);
  let error = $state('');

  async function evaluate(): Promise<void> {
    error = '';
    result = null;
    try {
      result = await apiRequest<Record<string, unknown>>('/api/prefcalc/evaluate', {
        method: 'POST',
        body: JSON.stringify({
          part_number: partNumber,
          agreement,
          ex_works_price: exWorksPrice,
          max_non_originating_pct: maxNonOriginPct
        })
      });
    } catch (e) {
      error = e instanceof Error ? e.message : 'Preference evaluation failed';
    }
  }
</script>

<div class="space-y-4">
  <div>
    <h1 class="text-xl font-bold">Preference Calculation</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Fixed-point BOM origin rollup across pPart and pBOM with deterministic preference threshold evaluation.
    </p>
  </div>

  <div class="okuri-surface grid grid-cols-1 gap-3 rounded-xl p-4 sm:grid-cols-5">
    <div>
      <label class="mb-1 block text-xs font-medium" for="pc-part">Part Number</label>
      <input id="pc-part" type="text" bind:value={partNumber} placeholder="PART-001" class="w-full" />
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="pc-agr">Agreement</label>
      <input id="pc-agr" type="text" bind:value={agreement} class="w-full" />
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="pc-exw">Ex-Works Price</label>
      <input id="pc-exw" type="text" bind:value={exWorksPrice} class="w-full" />
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="pc-pct">Max Non-Orig %</label>
      <input id="pc-pct" type="text" bind:value={maxNonOriginPct} class="w-full" />
    </div>
    <div class="flex items-end">
      <button
        type="button"
        onclick={evaluate}
        class="w-full rounded-md px-4 py-1.5 text-xs font-semibold text-white"
        style="background: var(--accent-strong);"
      >
        Evaluate BOM
      </button>
    </div>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  {#if result}
    <div class="okuri-surface rounded-xl p-4">
      <pre class="overflow-x-auto font-mono text-xs">{JSON.stringify(result, null, 2)}</pre>
    </div>
  {/if}
</div>
