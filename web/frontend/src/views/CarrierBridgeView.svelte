<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type CarrierEvent } from '../lib/api';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  let carrier = $state('DHL');
  let consignmentId = $state('1');
  let serviceCode = $state('EXPRESS');
  let events = $state<CarrierEvent[]>([]);
  let statusMsg = $state('');
  let error = $state('');

  async function loadEvents(): Promise<void> {
    try {
      const resp = await apiRequest<{ items: CarrierEvent[] }>('/api/carrier/events?limit=50');
      events = resp.items ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load carrier events';
    }
  }

  async function dispatchShipment(): Promise<void> {
    error = '';
    statusMsg = '';
    try {
      const resp = await apiRequest<{ job_id: string }>('/api/carrier/ship', {
        method: 'POST',
        body: JSON.stringify({
          carrier,
          consignment_id: Number(consignmentId),
          service_code: serviceCode
        })
      });
      statusMsg = `Queued carrier job ${resp.job_id}`;
      await loadEvents();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Carrier dispatch failed';
    }
  }

  onMount(() => {
    void loadEvents();
  });
</script>

<div class="space-y-5">
  <div>
    <h1 class="text-xl font-bold">Carrier Bridge</h1>
    <p class="text-xs" style="color: var(--text-muted);">
      Dispatch labels via Mode A (SOAP bridge) or Mode B (native DHL, FedEx, UPS REST).
    </p>
  </div>

  <div class="okuri-surface flex flex-wrap items-end gap-3 rounded-xl p-4">
    <div>
      <label class="mb-1 block text-xs font-medium" for="cb-carrier">Carrier</label>
      <select id="cb-carrier" bind:value={carrier}>
        <option value="DHL">DHL</option>
        <option value="FEDEX">FedEx</option>
        <option value="UPS">UPS</option>
      </select>
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="cb-cid">Consignment ID</label>
      <input id="cb-cid" type="number" min="1" bind:value={consignmentId} class="w-32" />
    </div>
    <div>
      <label class="mb-1 block text-xs font-medium" for="cb-svc">Service Code</label>
      <input id="cb-svc" type="text" bind:value={serviceCode} class="w-36" />
    </div>
    <button
      type="button"
      onclick={dispatchShipment}
      class="rounded-md px-4 py-1.5 text-xs font-semibold text-white"
      style="background: var(--accent-strong);"
    >
      Dispatch Label
    </button>
  </div>

  {#if statusMsg}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-ok-bg); color: var(--status-ok-fg);">
      {statusMsg}
    </div>
  {/if}
  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <div class="overflow-x-auto rounded-lg border" style="border-color: var(--border-color);">
    <table class="w-full border-collapse text-left text-xs">
      <thead>
        <tr style="background: var(--bg-card); border-bottom: 1px solid var(--border-color);">
          <th class="px-3 py-2">Job ID</th>
          <th class="px-3 py-2">Carrier</th>
          <th class="px-3 py-2">Command</th>
          <th class="px-3 py-2">Tracking</th>
          <th class="px-3 py-2">Status</th>
        </tr>
      </thead>
      <tbody>
        {#each events as ev}
          <tr class="border-b" style="border-color: var(--border-color);">
            <td class="px-3 py-2 font-mono">{ev.job_id}</td>
            <td class="px-3 py-2 font-semibold">{ev.carrier}</td>
            <td class="px-3 py-2">{ev.command}</td>
            <td class="px-3 py-2 font-mono">{ev.tracking_number ?? '—'}</td>
            <td class="px-3 py-2">
              <StatusBadge
                label={ev.status}
                tone={ev.status === 'succeeded' ? 'ok' : ev.status === 'failed' ? 'err' : 'warn'}
              />
            </td>
          </tr>
        {/each}
        {#if events.length === 0}
          <tr>
            <td colspan={5} class="px-3 py-6 text-center" style="color: var(--text-muted);">
              No carrier events recorded.
            </td>
          </tr>
        {/if}
      </tbody>
    </table>
  </div>
</div>
