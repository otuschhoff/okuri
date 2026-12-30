<script lang="ts">
  import { apiRequest } from '../lib/api';

  let country = $state('DE');
  let zip = $state('80331');
  let weight = $state('5.5');
  let result = $state<Record<string, unknown> | null>(null);
  let error = $state('');

  async function resolveRoute(): Promise<void> {
    error = '';
    result = null;
    try {
      const qs = new URLSearchParams({
        country: country.toUpperCase(),
        zip,
        weight
      });
      result = await apiRequest<Record<string, unknown>>(`/api/routing/resolve?${qs.toString()}`);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Routing lookup failed';
    }
  }
</script>

<div class="space-y-4">
  <div>
    <h1 class="text-xl font-bold">Forwarder Routing &amp; Zone Costs</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Resolve carrier selection and freight zone cost from bForwarderRouting / bForwarderZoneCost.
    </p>
  </div>

  <div class="okuri-surface flex flex-wrap items-end gap-3 rounded-xl p-4">
    <div>
      <label class="mb-1 block text-xs font-medium" for="rt-country">Country (ISO2)</label>
      <input id="rt-country" type="text" maxlength={2} bind:value={country} class="w-24 uppercase" />
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="rt-zip">Postal Code</label>
      <input id="rt-zip" type="text" bind:value={zip} class="w-32" />
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="rt-weight">Gross Weight (kg)</label>
      <input id="rt-weight" type="text" bind:value={weight} class="w-32" />
    </div>
    <button
      type="button"
      onclick={resolveRoute}
      class="rounded-md px-4 py-1.5 text-xs font-semibold text-white"
      style="background: var(--accent-strong);"
    >
      Resolve Route
    </button>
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
