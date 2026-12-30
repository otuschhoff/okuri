<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type Consignment, type CarrierEvent } from '../lib/api';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  let consignments = $state<Consignment[]>([]);
  let carrierEvents = $state<CarrierEvent[]>([]);
  let sseMessages = $state<string[]>([]);
  let loading = $state(true);
  let error = $state('');

  const openCount = $derived(consignments.filter((c) => c.state === 'O').length);
  const readyCount = $derived(consignments.filter((c) => c.state === 'R').length);
  const shippedCount = $derived(consignments.filter((c) => c.state === 'S').length);

  async function load(): Promise<void> {
    loading = true;
    error = '';
    try {
      const [cResp, evResp] = await Promise.all([
        apiRequest<Consignment[]>('/api/consignments?limit=50'),
        apiRequest<CarrierEvent[]>('/api/carrier/events?limit=20')
      ]);
      consignments = cResp ?? [];
      carrierEvents = evResp ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load dashboard';
    } finally {
      loading = false;
    }
  }

  onMount(() => {
    void load();
    if (typeof EventSource === 'undefined') return;
    const es = new EventSource('/api/events');
    es.addEventListener('carrier', (ev) => {
      const data = (ev as MessageEvent<string>).data;
      sseMessages = [data, ...sseMessages].slice(0, 10);
    });
    return () => es.close();
  });
</script>

<div class="space-y-6">
  <div class="flex items-center justify-between">
    <div>
      <h1 class="text-xl font-bold">Operations Dashboard</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        Real-time consignment status, carrier dispatch events, and live SSE stream.
      </p>
    </div>
    <button
      type="button"
      onclick={load}
      class="rounded-md border px-3 py-1.5 text-xs font-semibold"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      Refresh
    </button>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <div class="grid grid-cols-1 gap-4 sm:grid-cols-4">
    <div class="okuri-card rounded-xl p-4">
      <div class="text-xs font-medium" style="color: var(--text-muted);">Total Loaded</div>
      <div class="mt-1 text-2xl font-bold">{loading ? '…' : consignments.length}</div>
    </div>
    <div class="okuri-card rounded-xl p-4">
      <div class="text-xs font-medium" style="color: var(--text-muted);">Open (O)</div>
      <div class="mt-1 text-2xl font-bold">{loading ? '…' : openCount}</div>
    </div>
    <div class="okuri-card rounded-xl p-4">
      <div class="text-xs font-medium" style="color: var(--text-muted);">Ready (R)</div>
      <div class="mt-1 text-2xl font-bold">{loading ? '…' : readyCount}</div>
    </div>
    <div class="okuri-card rounded-xl p-4">
      <div class="text-xs font-medium" style="color: var(--text-muted);">Shipped (S)</div>
      <div class="mt-1 text-2xl font-bold">{loading ? '…' : shippedCount}</div>
    </div>
  </div>

  <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
    <section class="okuri-surface rounded-xl p-4">
      <h2 class="mb-3 text-sm font-bold">Recent Carrier Events</h2>
      {#if carrierEvents.length === 0}
        <p class="text-xs" style="color: var(--text-muted);">No carrier events recorded yet.</p>
      {:else}
        <ul class="space-y-2 text-xs">
          {#each carrierEvents as ev}
            <li class="flex items-center justify-between rounded-md p-2" style="background: var(--bg-card);">
              <div>
                <span class="font-semibold">{ev.carrier}</span> · {ev.command}
                {#if ev.tracking_number}
                  <span class="ml-1 font-mono">{ev.tracking_number}</span>
                {/if}
              </div>
              <StatusBadge
                label={ev.status}
                tone={ev.status === 'succeeded' ? 'ok' : ev.status === 'failed' ? 'err' : 'warn'}
              />
            </li>
          {/each}
        </ul>
      {/if}
    </section>

    <section class="okuri-surface rounded-xl p-4">
      <h2 class="mb-3 text-sm font-bold">Live SSE Event Stream</h2>
      {#if sseMessages.length === 0}
        <p class="text-xs" style="color: var(--text-muted);">Listening on /api/events…</p>
      {:else}
        <ul class="space-y-1.5 font-mono text-xs">
          {#each sseMessages as msg}
            <li class="truncate rounded p-1.5" style="background: var(--bg-card);">{msg}</li>
          {/each}
        </ul>
      {/if}
    </section>
  </div>
</div>
