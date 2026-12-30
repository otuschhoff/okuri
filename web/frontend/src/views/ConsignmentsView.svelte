<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type Consignment, type ConsignmentLog } from '../lib/api';
  import MultiFilterPicker from '../lib/components/MultiFilterPicker.svelte';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  let items = $state<Consignment[]>([]);
  let selectedStates = $state<string[]>([]);
  let search = $state('');
  let loading = $state(false);
  let error = $state('');

  let company = $state('01');
  let consignmentNumber = $state(1001);
  let destCountry = $state('DE');

  let activeConsignment = $state<Consignment | null>(null);
  let activeLogs = $state<ConsignmentLog[]>([]);

  const stateOptions = [
    { value: 'O', label: 'Open (O)' },
    { value: 'R', label: 'Ready (R)' },
    { value: 'S', label: 'Shipped (S)' },
    { value: 'C', label: 'Closed (C)' },
    { value: 'X', label: 'Cancelled (X)' }
  ];

  const filtered = $derived(
    items.filter((c) => {
      if (selectedStates.length > 0 && !selectedStates.includes(c.state)) return false;
      const q = search.trim().toLowerCase();
      if (!q) return true;
      return (
        String(c.consignment_number).includes(q) ||
        c.destination_country.toLowerCase().includes(q) ||
        c.company.toLowerCase().includes(q)
      );
    })
  );

  function stateTone(state: string): 'ok' | 'warn' | 'err' | 'neutral' {
    if (state === 'S' || state === 'C') return 'ok';
    if (state === 'R') return 'warn';
    if (state === 'X') return 'err';
    return 'neutral';
  }

  async function load(): Promise<void> {
    loading = true;
    error = '';
    try {
      const resp = await apiRequest<Consignment[]>('/api/consignments?limit=100');
      items = resp ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load consignments';
    } finally {
      loading = false;
    }
  }

  async function createConsignment(): Promise<void> {
    error = '';
    try {
      await apiRequest('/api/consignments', {
        method: 'POST',
        body: JSON.stringify({
          company,
          consignment_number: Number(consignmentNumber),
          consignment_date: new Date().toISOString(),
          state: 'O',
          destination_country: destCountry.toUpperCase()
        })
      });
      consignmentNumber = Number(consignmentNumber) + 1;
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Create failed';
    }
  }

  async function inspect(c: Consignment): Promise<void> {
    activeConsignment = c;
    try {
      const resp = await apiRequest<{ consignment: Consignment; logs: ConsignmentLog[] }>(
        `/api/consignments/${c.id}`
      );
      activeConsignment = resp.consignment ?? c;
      activeLogs = resp.logs ?? [];
    } catch {
      activeLogs = [];
    }
  }

  async function transition(id: number, targetState: string): Promise<void> {
    error = '';
    try {
      await apiRequest(`/api/consignments/${id}/transition`, {
        method: 'POST',
        body: JSON.stringify({
          next_state: targetState,
          reason: `UI transition to ${targetState}`
        })
      });
      await load();
      if (activeConsignment && activeConsignment.id === id) {
        const updated = items.find((i) => i.id === id);
        if (updated) await inspect(updated);
      }
    } catch (e) {
      error = e instanceof Error ? e.message : 'Transition failed';
    }
  }

  onMount(() => {
    void load();
  });
</script>

<div class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">Consignments</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        Manage dispatch lifecycle, state transitions, and PDF shipping documents.
      </p>
    </div>
    <div class="flex items-center gap-2">
      <a
        href="/api/consignments/export.xlsx"
        class="rounded-md border px-2.5 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        Export XLSX
      </a>
      <a
        href="/api/consignments/export.csv"
        class="rounded-md border px-2.5 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        Export CSV
      </a>
      <input type="text" bind:value={company} placeholder="Company" class="w-20" />
      <input type="number" min="1" bind:value={consignmentNumber} placeholder="Number" class="w-24" />
      <input type="text" bind:value={destCountry} placeholder="ISO2" maxlength={2} class="w-16 uppercase" />
      <button
        type="button"
        onclick={createConsignment}
        class="rounded-md px-3 py-1.5 text-xs font-semibold text-white"
        style="background: var(--accent-strong);"
      >
        + New Consignment
      </button>
    </div>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <div class="flex flex-wrap items-center justify-between gap-3">
    <MultiFilterPicker
      label="State"
      options={stateOptions}
      selected={selectedStates}
      onChange={(next) => (selectedStates = next)}
    />
    <input type="search" bind:value={search} placeholder="Filter number / country…" class="w-56" />
  </div>

  <div class="overflow-x-auto rounded-lg border" style="border-color: var(--border-color);">
    <table class="w-full border-collapse text-left text-sm">
      <thead>
        <tr style="background: var(--bg-card); border-bottom: 1px solid var(--border-color);">
          <th class="px-3 py-2 text-xs font-semibold uppercase" style="color: var(--text-muted);">Number</th>
          <th class="px-3 py-2 text-xs font-semibold uppercase" style="color: var(--text-muted);">Company</th>
          <th class="px-3 py-2 text-xs font-semibold uppercase" style="color: var(--text-muted);">Dest</th>
          <th class="px-3 py-2 text-xs font-semibold uppercase" style="color: var(--text-muted);">State</th>
          <th class="px-3 py-2 text-xs font-semibold uppercase" style="color: var(--text-muted);">Docs</th>
          <th class="px-3 py-2 text-xs font-semibold uppercase" style="color: var(--text-muted);">Actions</th>
        </tr>
      </thead>
      <tbody>
        {#each filtered as c}
          <tr class="border-b" style="border-color: var(--border-color);">
            <td class="px-3 py-2 font-mono font-semibold">{c.consignment_number}</td>
            <td class="px-3 py-2">{c.company}</td>
            <td class="px-3 py-2">{c.destination_country}</td>
            <td class="px-3 py-2"><StatusBadge label={c.state} tone={stateTone(c.state)} /></td>
            <td class="px-3 py-2">{c.document_count}</td>
            <td class="px-3 py-2">
              <div class="flex flex-wrap gap-1.5">
                <button
                  type="button"
                  onclick={() => inspect(c)}
                  class="rounded border px-2 py-0.5 text-xs"
                  style="border-color: var(--border-color); background: var(--bg-card);"
                >
                  Inspect
                </button>
                <a
                  href={`/api/consignments/${c.id}/pdf/shipping_list`}
                  target="_blank"
                  rel="noreferrer"
                  class="rounded border px-2 py-0.5 text-xs"
                  style="border-color: var(--border-color); background: var(--bg-card);"
                >
                  PDF
                </a>
              </div>
            </td>
          </tr>
        {/each}
        {#if !loading && filtered.length === 0}
          <tr>
            <td colspan={6} class="px-3 py-8 text-center text-xs" style="color: var(--text-muted);">
              No consignments match the current filter.
            </td>
          </tr>
        {/if}
      </tbody>
    </table>
  </div>
</div>

<DetailPane
  title={activeConsignment ? `Consignment #${activeConsignment.consignment_number}` : 'Consignment'}
  open={activeConsignment !== null}
  onClose={() => (activeConsignment = null)}
>
  {#if activeConsignment}
    <div class="space-y-4 text-xs">
      <div class="flex items-center gap-2">
        <span class="font-semibold">Current State:</span>
        <StatusBadge label={activeConsignment.state} tone={stateTone(activeConsignment.state)} />
      </div>
      <div class="flex flex-wrap gap-2">
        {#each ['R', 'S', 'C', 'X'] as nextState}
          <button
            type="button"
            onclick={() => activeConsignment && transition(activeConsignment.id, nextState)}
            class="rounded border px-2.5 py-1 font-semibold"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            Transition → {nextState}
          </button>
        {/each}
      </div>
      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">Audit Trail</h3>
        {#if activeLogs.length === 0}
          <p style="color: var(--text-muted);">No log entries recorded.</p>
        {:else}
          <ul class="space-y-1.5">
            {#each activeLogs as log}
              <li class="rounded p-2" style="background: var(--bg-card);">
                <div class="font-semibold">{log.info}</div>
                <div style="color: var(--text-muted);">{log.user} · {log.date}</div>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>
