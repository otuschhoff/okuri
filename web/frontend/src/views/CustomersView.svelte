<script lang="ts">
  import { onMount } from 'svelte';
  import { MapPin, ExternalLink } from '@lucide/svelte';
  import { apiRequest, apiRequestWithMeta, type Consignment } from '../lib/api';
  import { formatCompany, formatCountry, formatState, googleMapsUrl, osmMapUrl, stateTone } from '../lib/labels';
  import { t } from '../lib/i18n.svelte';
  import { appendVisibilityParam, getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload } from '../lib/tblx';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';
  import AddressAutocompleteForm, { type CustomerAddressFormValue } from '../lib/components/AddressAutocompleteForm.svelte';
  import type { NavTab } from '../lib/components/Sidebar.svelte';

  interface Props {
    readOnly?: boolean;
    selectedId?: string;
    onSelectId?: (id?: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { readOnly = false, selectedId, onSelectId, onNavigate }: Props = $props();

  interface CustomerSummary {
    id?: number;
    name: string;
    street: string;
    zip: string;
    city: string;
    country: string;
    record_count: number;
  }

  const PAGE_SIZE = 100;

  let customers = $state<CustomerSummary[]>([]);
  let totalCustomers = $state<number | undefined>(undefined);
  let matchedCustomers = $state<number | undefined>(undefined);
  let companyNames = $state<Record<string, string>>({});
  let query = $state('');
  let loading = $state(false);
  let loadingMore = $state(false);
  let hasMore = $state(false);
  let nextOffset = $state(0);
  let error = $state('');

  let selectedCustomer = $state<CustomerSummary | null>(null);
  let customerOrders = $state<Consignment[]>([]);
  let loadingOrders = $state(false);
  let formMode = $state<'none' | 'create' | 'edit'>('none');
  let savingCustomer = $state(false);
  let saveError = $state('');

  let debounceTimer: ReturnType<typeof setTimeout> | null = null;

  function customerKey(c: CustomerSummary): string {
    return `${c.name}|${c.street}|${c.zip}|${c.city}|${c.country}`;
  }

  async function load(reset = true): Promise<void> {
    if (!reset && (loading || loadingMore || !hasMore)) return;
    if (reset) {
      loading = true;
      nextOffset = 0;
      hasMore = false;
    } else {
      loadingMore = true;
    }
    error = '';
    const offset = reset ? 0 : nextOffset;
    const qs = appendVisibilityParam(
      new URLSearchParams({
        limit: String(PAGE_SIZE),
        offset: String(offset)
      })
    );
    if (query.trim()) qs.set('q', query.trim());

    try {
      const [listResp, names] = await Promise.all([
        apiRequestWithMeta<CustomerSummary[]>(`/api/customers?${qs.toString()}`),
        reset ? apiRequest<Record<string, string>>(withVisibilityQuery('/api/companies')).catch(() => ({})) : Promise.resolve(companyNames)
      ]);
      const added = listResp.data ?? [];
      if (listResp.totalCount !== undefined) totalCustomers = listResp.totalCount;
      if (listResp.filteredCount !== undefined) matchedCustomers = listResp.filteredCount;
      if (reset) {
        customers = added;
      } else {
        const seen = new Set(customers.map(customerKey));
        const fresh = added.filter((c) => !seen.has(customerKey(c)));
        customers = [...customers, ...fresh];
      }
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

  async function selectCustomer(c: CustomerSummary, updateURL = true): Promise<void> {
    selectedCustomer = c;
    if (updateURL && c.id) onSelectId?.(String(c.id));
    formMode = 'none';
    saveError = '';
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

  async function selectCustomerByRef(ref: string): Promise<void> {
    const num = Number.parseInt(ref, 10);
    if (String(num) === ref && num > 0) {
      const local = customers.find((c) => c.id === num);
      if (local) {
        await selectCustomer(local, false);
        return;
      }
      try {
        const fetched = await apiRequest<CustomerSummary>(`/api/customers/${num}`);
        if (fetched) {
          await selectCustomer(fetched, false);
          return;
        }
      } catch {
        // Ignore missing deep-link ID.
      }
      return;
    }
    // Name-based deep link (e.g. from global FTS5 search).
    const lower = ref.toLowerCase();
    const localByName = customers.find((c) => c.name.toLowerCase() === lower);
    if (localByName) {
      await selectCustomer(localByName, true);
      return;
    }
    try {
      const matches = await apiRequest<CustomerSummary[]>(`/api/customers?q=${encodeURIComponent(ref)}&limit=10`);
      const best =
        matches?.find((c) => c.name.toLowerCase() === lower) ?? matches?.[0];
      if (best) {
        await selectCustomer(best, true);
      }
    } catch {
      // Ignore missing deep-link name.
    }
  }

  $effect(() => {
    const target = selectedId?.trim();
    if (!target) {
      if (selectedCustomer !== null && formMode === 'none') {
        selectedCustomer = null;
      }
      return;
    }
    if (selectedCustomer?.id && String(selectedCustomer.id) === target) {
      return;
    }
    void selectCustomerByRef(target);
  });

  function openCreateForm(): void {
    selectedCustomer = null;
    saveError = '';
    formMode = 'create';
  }

  function closePane(): void {
    selectedCustomer = null;
    formMode = 'none';
    saveError = '';
    onSelectId?.(undefined);
  }

  async function saveCustomerForm(val: CustomerAddressFormValue): Promise<void> {
    savingCustomer = true;
    saveError = '';
    try {
      if (formMode === 'create') {
        const created = await apiRequest<CustomerSummary>('/api/customers', {
          method: 'POST',
          body: JSON.stringify(val)
        });
        formMode = 'none';
        selectedCustomer = created;
        customerOrders = [];
        await load(true);
      } else if (formMode === 'edit' && selectedCustomer?.id) {
        const updated = await apiRequest<CustomerSummary>(`/api/customers/${selectedCustomer.id}`, {
          method: 'PUT',
          body: JSON.stringify(val)
        });
        formMode = 'none';
        selectedCustomer = updated;
        await load(true);
      }
    } catch (e) {
      saveError = e instanceof Error ? e.message : 'Failed to save customer';
    } finally {
      savingCustomer = false;
    }
  }

  function onSearchInput(): void {
    if (debounceTimer) clearTimeout(debounceTimer);
    debounceTimer = setTimeout(() => {
      void load(true);
    }, 250);
  }

  const customerTable = $derived<GUITablePayload>({
    version: 1,
    title: t('customers.title'),
    columns: [
      { key: 'name', header: t('customers.col.company'), align: 'left', kind: 'text' },
      { key: 'street', header: t('customers.col.street'), align: 'left', kind: 'text' },
      { key: 'zip', header: t('customers.col.zip'), align: 'left', kind: 'text' },
      { key: 'city', header: t('customers.col.city'), align: 'left', kind: 'text' },
      { key: 'country', header: t('customers.col.country'), align: 'left', kind: 'text' },
      { key: 'records', header: t('customers.col.records'), align: 'right', kind: 'number' }
    ],
    rows: customers.map((c) => [
      c.name,
      c.street || '—',
      c.zip || '—',
      c.city || '—',
      formatCountry(c.country),
      String(c.record_count)
    ]),
    stats: { totalRows: customers.length }
  });

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      void load(true);
    }
    lastIncludeHidden = cur;
  });

  onMount(() => {
    void load(true);
    return () => {
      if (debounceTimer) clearTimeout(debounceTimer);
    };
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">{t('customers.title')}</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        {t('customers.subtitle')}
      </p>
    </div>
    <div class="flex items-center gap-2">
      <input
        type="search"
        bind:value={query}
        oninput={onSearchInput}
        placeholder={t('customers.searchPlaceholder')}
        class="w-72"
        onkeydown={(e) => e.key === 'Enter' && load(true)}
      />
      <button
        type="button"
        onclick={() => void load(true)}
        class="rounded-md border px-3 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        {t('common.search')}
      </button>
      <button
        type="button"
        onclick={openCreateForm}
        class="rounded-md px-3 py-1.5 text-xs font-semibold text-white"
        style="background: var(--accent);"
      >
        + {t('customers.new')}
      </button>
    </div>
  </div>

  {#if error}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <TblxTable
    payload={customerTable}
    emptyMessage={t('customers.empty')}
    totalEstimate={totalCustomers}
    filteredEstimate={query.trim() ? matchedCustomers : undefined}
    hasMore={hasMore}
    loadingMore={loading || loadingMore}
    onLoadMore={() => void load(false)}
    onRowClick={(rowIdx) => {
      const c = customers[rowIdx];
      if (c) void selectCustomer(c);
    }}
  />
</div>

<DetailPane
  title={formMode === 'create'
    ? t('customers.new')
    : formMode === 'edit'
      ? t('customers.editAddress')
      : selectedCustomer
        ? selectedCustomer.name
        : 'Customer'}
  open={selectedCustomer !== null || formMode === 'create'}
  onClose={closePane}
>
  {#if formMode === 'create'}
    <AddressAutocompleteForm
      submitLabel={t('customers.create')}
      {readOnly}
      saving={savingCustomer}
      error={saveError}
      onSave={saveCustomerForm}
      onCancel={closePane}
    />
  {:else if formMode === 'edit' && selectedCustomer}
    <AddressAutocompleteForm
      initial={{
        name: selectedCustomer.name,
        street: selectedCustomer.street,
        zip: selectedCustomer.zip,
        city: selectedCustomer.city,
        country: selectedCustomer.country || 'DE'
      }}
      submitLabel={t('common.save')}
      {readOnly}
      saving={savingCustomer}
      error={saveError}
      onSave={saveCustomerForm}
      onCancel={() => {
        formMode = 'none';
        saveError = '';
      }}
    />
  {:else if selectedCustomer}
    <div class="space-y-4 text-xs">
      <div class="rounded-lg p-3" style="background: var(--bg-card);">
        <div class="flex items-start justify-between gap-2">
          <div class="font-bold text-sm">{selectedCustomer.name}</div>
          {#if selectedCustomer.id}
            <button
              type="button"
              onclick={() => {
                saveError = '';
                formMode = 'edit';
              }}
              class="shrink-0 rounded border px-2 py-1 text-[11px] font-semibold"
              style="border-color: var(--border-color); background: var(--bg-main);"
            >
              {t('customers.editAddress')}
            </button>
          {/if}
        </div>
        <div class="mt-1" style="color: var(--text-muted);">
          {[selectedCustomer.street, [selectedCustomer.zip, selectedCustomer.city].filter(Boolean).join(' '), selectedCustomer.country ? formatCountry(selectedCustomer.country) : ''].filter(Boolean).join(', ') || 'No street address'}
        </div>
        <div class="mt-1 font-mono text-[11px]" style="color: var(--text-muted);">
          {selectedCustomer.record_count.toLocaleString()} {t('customers.col.records')}
        </div>
        {#if osmMapUrl(selectedCustomer)}
          <div class="mt-2.5 flex flex-wrap items-center gap-2">
            <a
              href={osmMapUrl(selectedCustomer)}
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex items-center gap-1 rounded border px-2 py-1 text-[11px] font-semibold transition-colors hover:opacity-85"
              style="border-color: var(--border-color); background: var(--bg-main);"
            >
              <MapPin class="h-3 w-3" />
              {t('customers.mapOsm')}
              <ExternalLink class="h-2.5 w-2.5 opacity-60" />
            </a>
            <a
              href={googleMapsUrl(selectedCustomer)}
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex items-center gap-1 rounded border px-2 py-1 text-[11px] font-semibold transition-colors hover:opacity-85"
              style="border-color: var(--border-color); background: var(--bg-main);"
            >
              <MapPin class="h-3 w-3" />
              {t('customers.mapGoogle')}
              <ExternalLink class="h-2.5 w-2.5 opacity-60" />
            </a>
          </div>
        {/if}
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
                    <button
                      type="button"
                      onclick={() => onNavigate?.('consignments', String(o.id))}
                      class="font-mono font-bold underline-offset-2 hover:underline"
                      style="color: var(--accent);"
                    >
                      #{o.consignment_number}
                    </button>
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
