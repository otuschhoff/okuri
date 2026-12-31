<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type Consignment } from '../lib/api';
  import { formatCompany, formatCountry, formatState, stateTone } from '../lib/labels';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  interface CustomerSummary {
    name: string;
    street: string;
    zip: string;
    city: string;
    record_count: number;
  }

  const PAGE_SIZE = 100;

  let customers = $state<CustomerSummary[]>([]);
  let companyNames = $state<Record<string, string>>({});
  let query = $state('');
  let loading = $state(false);
  let loadingMore = $state(false);
  let hasMore = $state(true);
  let nextOffset = $state(0);
  let error = $state('');

  let selectedCustomer = $state<CustomerSummary | null>(null);
  let customerOrders = $state<Consignment[]>([]);
  let loadingOrders = $state(false);

  let debounceTimer: ReturnType<typeof setTimeout> | null = null;

  async function load(reset = true): Promise<void> {
    if (reset) {
      loading = true;
      nextOffset = 0;
      hasMore = true;
    } else {
      loadingMore = true;
    }
    error = '';
    const offset = reset ? 0 : nextOffset;
    const qs = new URLSearchParams({
      limit: String(PAGE_SIZE),
      offset: String(offset)
    });
    if (query.trim()) qs.set('q', query.trim());

    try {
      const [list, names] = await Promise.all([
        apiRequest<CustomerSummary[]>(`/api/customers?${qs.toString()}`),
        reset ? apiRequest<Record<string, string>>('/api/companies').catch(() => ({})) : Promise.resolve(companyNames)
      ]);
      const added = list ?? [];
      customers = reset ? added : [...customers, ...added];
      if (reset) companyNames = names ?? {};
      nextOffset = offset + added.length;
      hasMore = added.length >= PAGE_SIZE;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load customers';
    } finally {
      loading = false;
      loadingMore = false;
    }
  }

  async function selectCustomer(c: CustomerSummary): Promise<void> {
    selectedCustomer = c;
    customerOrders = [];
    loadingOrders = true;
    const qs = new URLSearchParams({ name: c.name, limit: '100' });
    if (c.city) qs.set('city', c.city);
    if (c.zip) qs.set('zip', c.zip);
    try {
      customerOrders = (await apiRequest<Consignment[]>(`/api/customers/orders?${qs.toString()}`)) ?? [];
    } catch {
      customerOrders = [];
    } finally {
      loadingOrders = false;
    }
  }

  function onSearchInput(): void {
    if (debounceTimer) clearTimeout(debounceTimer);
    debounceTimer = setTimeout(() => {
      void load(true);
    }, 250);
  }

  onMount(() => {
    void load(true);
    return () => {
      if (debounceTimer) clearTimeout(debounceTimer);
    };
  });
</script>

<div class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">Customers</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        Customer companies and delivery/invoice addresses — click any customer to inspect their orders.
      </p>
    </div>
    <div class="flex items-center gap-2">
      <input
        type="search"
        bind:value={query}
        oninput={onSearchInput}
        placeholder="Search customer, street, ZIP, city…"
        class="w-72"
        onkeydown={(e) => e.key === 'Enter' && load(true)}
      />
      <button
        type="button"
        onclick={() => void load(true)}
        class="rounded-md border px-3 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        Search
      </button>
    </div>
  </div>

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <div class="max-h-[70vh] overflow-auto rounded-lg border" style="border-color: var(--border-color); overflow-anchor: none;">
    <table class="w-full border-collapse text-left text-xs">
      <thead class="sticky top-0 z-10">
        <tr style="background: var(--bg-card); border-bottom: 1px solid var(--border-color);">
          <th class="px-3 py-2 font-semibold uppercase" style="color: var(--text-muted);">Customer Company</th>
          <th class="px-3 py-2 font-semibold uppercase" style="color: var(--text-muted);">Street</th>
          <th class="px-3 py-2 font-semibold uppercase" style="color: var(--text-muted);">ZIP</th>
          <th class="px-3 py-2 font-semibold uppercase" style="color: var(--text-muted);">City</th>
          <th class="px-3 py-2 text-right font-semibold uppercase" style="color: var(--text-muted);">Address Records</th>
        </tr>
      </thead>
      <tbody>
        {#each customers as c}
          <tr
            class="cursor-pointer border-b transition-colors hover:opacity-85"
            style="border-color: var(--border-color);"
            onclick={() => void selectCustomer(c)}
          >
            <td class="px-3 py-2 font-semibold">{c.name}</td>
            <td class="px-3 py-2">{c.street || '—'}</td>
            <td class="px-3 py-2 font-mono">{c.zip || '—'}</td>
            <td class="px-3 py-2">{c.city || '—'}</td>
            <td class="px-3 py-2 text-right font-mono">{c.record_count.toLocaleString()}</td>
          </tr>
        {/each}
        {#if !loading && customers.length === 0}
          <tr>
            <td colspan={5} class="px-3 py-8 text-center" style="color: var(--text-muted);">
              No matching customers found.
            </td>
          </tr>
        {/if}
      </tbody>
    </table>
    {#if hasMore}
      <div class="flex justify-center py-3">
        <button
          type="button"
          disabled={loadingMore}
          onclick={() => void load(false)}
          class="rounded-md border px-3 py-1 text-xs font-semibold disabled:opacity-50"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          {loadingMore ? 'Loading more…' : 'Load next 100 customers'}
        </button>
      </div>
    {/if}
  </div>
</div>

<DetailPane
  title={selectedCustomer ? selectedCustomer.name : 'Customer'}
  open={selectedCustomer !== null}
  onClose={() => (selectedCustomer = null)}
>
  {#if selectedCustomer}
    <div class="space-y-4 text-xs">
      <div class="rounded-lg p-3" style="background: var(--bg-card);">
        <div class="font-bold text-sm">{selectedCustomer.name}</div>
        <div class="mt-1" style="color: var(--text-muted);">
          {[selectedCustomer.street, [selectedCustomer.zip, selectedCustomer.city].filter(Boolean).join(' ')].filter(Boolean).join(', ') || 'No street address'}
        </div>
        <div class="mt-1 font-mono text-[11px]" style="color: var(--text-muted);">
          {selectedCustomer.record_count.toLocaleString()} delivery/invoice address records
        </div>
      </div>

      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">
          Orders / Consignments ({loadingOrders ? '…' : customerOrders.length})
        </h3>
        {#if loadingOrders}
          <p style="color: var(--text-muted);">Loading orders…</p>
        {:else if customerOrders.length === 0}
          <p style="color: var(--text-muted);">No linked consignments found for this address.</p>
        {:else}
          <ul class="space-y-2">
            {#each customerOrders as o}
              <li class="flex items-center justify-between gap-2 rounded-md p-2.5" style="background: var(--bg-card);">
                <div class="min-w-0">
                  <div class="flex items-center gap-2">
                    <span class="font-mono font-bold">#{o.consignment_number}</span>
                    <StatusBadge label={formatState(o.state)} tone={stateTone(o.state)} />
                  </div>
                  <div class="mt-0.5 truncate text-[11px]" style="color: var(--text-muted);">
                    {(o.consignment_date ?? '').slice(0, 10)} · {formatCompany(o.company, companyNames)} · {formatCountry(o.destination_country)}
                  </div>
                </div>
                <a
                  href={`/api/consignments/${o.id}/pdf/delivery_note`}
                  target="_blank"
                  rel="noreferrer"
                  class="shrink-0 rounded border px-2 py-1 text-[11px] font-semibold"
                  style="border-color: var(--border-color); background: var(--bg-main);"
                >
                  PDF
                </a>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>
