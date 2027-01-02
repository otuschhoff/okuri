<script lang="ts">
  import { onMount } from 'svelte';
  import { MapPin, ExternalLink, GitMerge, Unlink, Sparkles } from '@lucide/svelte';
  import { apiRequest, apiRequestWithMeta, type Consignment } from '../lib/api';
  import { formatCompany, formatCountry, formatDate, formatState, googleMapsUrl, osmMapUrl, stateTone } from '../lib/labels';
  import { t } from '../lib/i18n.svelte';
  import { appendVisibilityParam, getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload } from '../lib/tblx';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import CountryFlag from '../lib/components/CountryFlag.svelte';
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
    exact_order_count?: number;
    alias_count?: number;
    canonical_id?: number;
    canonical_name?: string;
    alias_reason?: string;
  }

  interface CustomerVariant {
    id: number;
    name: string;
    street: string;
    zip: string;
    city: string;
    country: string;
    order_count: number;
    is_canonical: boolean;
    reason?: string;
    merged_by?: string;
    merged_at?: string;
  }

  interface CustomerCluster {
    requested_id: number;
    was_alias: boolean;
    total_orders: number;
    canonical: CustomerVariant;
    aliases: CustomerVariant[];
  }

  interface DuplicateCluster {
    confidence: 'obvious' | 'suggested';
    reason: string;
    similarity: number;
    suggested_master: CustomerVariant;
    candidates: CustomerVariant[];
  }

  const PAGE_SIZE = 100;

  let customers = $state<CustomerSummary[]>([]);
  let totalCustomers = $state<number | undefined>(undefined);
  let matchedCustomers = $state<number | undefined>(undefined);
  let companyNames = $state<Record<string, string>>({});
  let query = $state('');
  let includeAliases = $state(false);
  let loading = $state(false);
  let loadingMore = $state(false);
  let hasMore = $state(false);
  let nextOffset = $state(0);
  let error = $state('');
  let mergeNotice = $state('');

  let selectedCustomer = $state<CustomerSummary | null>(null);
  let selectedCluster = $state<CustomerCluster | null>(null);
  // 'all' = consolidated across canonical + all aliases; 'exact' = canonical only; number = specific legacy alias ID
  let variantFilter = $state<'all' | 'exact' | number>('all');
  let customerOrders = $state<Consignment[]>([]);
  let loadingOrders = $state(false);
  let formMode = $state<'none' | 'create' | 'edit'>('none');
  let savingCustomer = $state(false);
  let saveError = $state('');

  // Manual merge picker inside customer drawer
  let mergePickerOpen = $state(false);
  let mergeQuery = $state('');
  let mergeReason = $state<'typo' | 'rename' | 'former_address'>('typo');
  let mergeCandidates = $state<CustomerSummary[]>([]);
  let searchingMerge = $state(false);
  let mergeBusy = $state(false);
  let mergeSearchTimer: ReturnType<typeof setTimeout> | null = null;
  let mergeSearchSeq = 0;

  // Duplicate suggestions drawer
  let duplicatesOpen = $state(false);
  let duplicateClusters = $state<DuplicateCluster[]>([]);
  let loadingDuplicates = $state(false);
  let selectedMasters = $state<Record<number, number>>({});
  let selectedReasons = $state<Record<number, string>>({});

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
    if (includeAliases) qs.set('include_aliases', '1');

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

  async function loadClusterConsignments(
    customerId: number,
    filter: 'all' | 'exact' | number
  ): Promise<void> {
    loadingOrders = true;
    const qs = new URLSearchParams({ limit: '200' });
    if (filter === 'exact') {
      qs.set('exact', '1');
    } else if (typeof filter === 'number') {
      qs.set('variant_id', String(filter));
    }
    try {
      customerOrders =
        (await apiRequest<Consignment[]>(`/api/customers/${customerId}/consignments?${qs.toString()}`)) ?? [];
    } catch {
      customerOrders = [];
    } finally {
      loadingOrders = false;
    }
  }

  async function selectCustomer(c: CustomerSummary, updateURL = true): Promise<void> {
    selectedCustomer = c;
    selectedCluster = null;
    variantFilter = 'all';
    mergePickerOpen = false;
    mergeQuery = '';
    mergeCandidates = [];
    if (updateURL && c.id) onSelectId?.(String(c.id));
    formMode = 'none';
    saveError = '';
    customerOrders = [];
    if (c.id) {
      try {
        const cluster = await apiRequest<CustomerCluster>(`/api/customers/${c.id}/variants`);
        selectedCluster = cluster;
        if (cluster.was_alias) {
          // Opened via a legacy alias: display canonical master with exact-alias filter pre-selected.
          selectedCustomer = {
            id: cluster.canonical.id,
            name: cluster.canonical.name,
            street: cluster.canonical.street,
            zip: cluster.canonical.zip,
            city: cluster.canonical.city,
            country: cluster.canonical.country,
            record_count: cluster.total_orders,
            exact_order_count: cluster.canonical.order_count,
            alias_count: cluster.aliases.length
          };
          variantFilter = cluster.requested_id;
          await loadClusterConsignments(cluster.canonical.id, cluster.requested_id);
        } else {
          await loadClusterConsignments(cluster.canonical.id, 'all');
        }
        return;
      } catch {
        // Fall through to legacy name/city query if variants endpoint unavailable.
      }
    }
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

  async function switchVariantFilter(next: 'all' | 'exact' | number): Promise<void> {
    variantFilter = next;
    const cid = selectedCluster?.canonical.id ?? selectedCustomer?.id;
    if (cid) {
      await loadClusterConsignments(cid, next);
    }
  }

  async function searchMergeCandidates(): Promise<void> {
    const q = mergeQuery.trim();
    const seq = ++mergeSearchSeq;
    if (!q) {
      mergeCandidates = [];
      searchingMerge = false;
      return;
    }
    searchingMerge = true;
    try {
      const qs = appendVisibilityParam(new URLSearchParams({ q, limit: '15' }));
      const list = (await apiRequest<CustomerSummary[]>(`/api/customers?${qs.toString()}`)) ?? [];
      if (seq !== mergeSearchSeq) return;
      const selfID = selectedCluster?.canonical.id ?? selectedCustomer?.id;
      mergeCandidates = list.filter((x) => x.id && x.id !== selfID);
    } catch {
      if (seq === mergeSearchSeq) mergeCandidates = [];
    } finally {
      if (seq === mergeSearchSeq) searchingMerge = false;
    }
  }

  function scheduleMergeSearch(): void {
    if (mergeSearchTimer) clearTimeout(mergeSearchTimer);
    if (!mergeQuery.trim()) {
      mergeSearchSeq++;
      mergeCandidates = [];
      searchingMerge = false;
      return;
    }
    mergeSearchTimer = setTimeout(() => {
      void searchMergeCandidates();
    }, 180);
  }

  async function mergeIntoSelected(aliasID: number): Promise<void> {
    const canonID = selectedCluster?.canonical.id ?? selectedCustomer?.id;
    if (!canonID || mergeBusy) return;
    mergeBusy = true;
    error = '';
    try {
      const updated = await apiRequest<CustomerCluster>('/api/customers/merge', {
        method: 'POST',
        body: JSON.stringify({ alias_id: aliasID, canonical_id: canonID, reason: mergeReason })
      });
      selectedCluster = updated;
      mergePickerOpen = false;
      mergeQuery = '';
      mergeCandidates = [];
      await Promise.all([load(true), loadClusterConsignments(canonID, variantFilter)]);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to merge customer';
    } finally {
      mergeBusy = false;
    }
  }

  async function unmergeAlias(aliasID: number): Promise<void> {
    const canonID = selectedCluster?.canonical.id ?? selectedCustomer?.id;
    if (!canonID || mergeBusy) return;
    mergeBusy = true;
    error = '';
    try {
      await apiRequest(`/api/customers/merges/${aliasID}`, { method: 'DELETE' });
      const updated = await apiRequest<CustomerCluster>(`/api/customers/${canonID}/variants`);
      selectedCluster = updated;
      if (variantFilter === aliasID) variantFilter = 'all';
      await Promise.all([load(true), loadClusterConsignments(canonID, variantFilter)]);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to unmerge alias';
    } finally {
      mergeBusy = false;
    }
  }

  async function loadDuplicateSuggestions(): Promise<void> {
    loadingDuplicates = true;
    try {
      const list =
        (await apiRequest<DuplicateCluster[]>(withVisibilityQuery('/api/customers/duplicates'))) ?? [];
      duplicateClusters = list;
      const masters: Record<number, number> = {};
      const reasons: Record<number, string> = {};
      list.forEach((cl, idx) => {
        masters[idx] = cl.suggested_master.id;
        reasons[idx] = cl.reason || 'typo';
      });
      selectedMasters = masters;
      selectedReasons = reasons;
    } catch {
      duplicateClusters = [];
    } finally {
      loadingDuplicates = false;
    }
  }

  async function mergeSuggestedCluster(idx: number): Promise<void> {
    const cl = duplicateClusters[idx];
    if (!cl || mergeBusy) return;
    const masterID = selectedMasters[idx] ?? cl.suggested_master.id;
    const reason = selectedReasons[idx] ?? cl.reason ?? 'typo';
    mergeBusy = true;
    error = '';
    try {
      for (const cand of cl.candidates) {
        if (cand.id === masterID) continue;
        await apiRequest('/api/customers/merge', {
          method: 'POST',
          body: JSON.stringify({ alias_id: cand.id, canonical_id: masterID, reason })
        });
      }
      mergeNotice = `Merged ${cl.candidates.length - 1} variant(s) into "${cl.candidates.find((c) => c.id === masterID)?.name ?? ''}".`;
      await Promise.all([load(true), loadDuplicateSuggestions()]);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to merge cluster';
    } finally {
      mergeBusy = false;
    }
  }

  async function autoMergeObvious(): Promise<void> {
    if (mergeBusy) return;
    mergeBusy = true;
    error = '';
    mergeNotice = '';
    try {
      const rep = await apiRequest<{ clusters_merged: number; aliases_merged: number }>(
        withVisibilityQuery('/api/customers/auto-merge'),
        { method: 'POST' }
      );
      mergeNotice = `Auto-merged ${rep.aliases_merged} obvious duplicate(s) across ${rep.clusters_merged} cluster(s).`;
      await Promise.all([load(true), loadDuplicateSuggestions()]);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Auto-merge failed';
    } finally {
      mergeBusy = false;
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
      { key: 'aliases', header: 'Variants', align: 'right', kind: 'text' },
      { key: 'records', header: t('customers.col.records'), align: 'right', kind: 'number' }
    ],
    rows: customers.map((c) => [
      c.name,
      c.street || '—',
      c.zip || '—',
      c.city || '—',
      formatCountry(c.country),
      c.canonical_id
        ? `alias → ${c.canonical_name || `#${c.canonical_id}`}`
        : c.alias_count && c.alias_count > 0
          ? `+${c.alias_count}`
          : '—',
      String(c.record_count)
    ]),
    cellLinks: customers.map((c) => [
      c.name ? `/recipients/${encodeURIComponent(c.id ? String(c.id) : c.name)}` : '',
      '',
      '',
      '',
      '',
      ''
    ]),
    stats: { totalRows: customers.length }
  });

  const obviousCount = $derived(duplicateClusters.filter((d) => d.confidence === 'obvious').length);

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      void load(true);
      void loadDuplicateSuggestions();
    }
    lastIncludeHidden = cur;
  });

  onMount(() => {
    void load(true);
    void loadDuplicateSuggestions();
    return () => {
      if (debounceTimer) clearTimeout(debounceTimer);
      if (mergeSearchTimer) clearTimeout(mergeSearchTimer);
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
    <div class="flex flex-wrap items-center gap-2">
      <button
        type="button"
        onclick={() => {
          includeAliases = !includeAliases;
          void load(true);
        }}
        class="rounded-md border px-2.5 py-1.5 text-xs font-semibold"
        style={includeAliases
          ? 'border-color: var(--accent); background: var(--bg-card); color: var(--accent);'
          : 'border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);'}
      >
        {includeAliases ? 'Showing legacy aliases' : 'Show legacy aliases'}
      </button>
      <button
        type="button"
        onclick={() => {
          duplicatesOpen = true;
          void loadDuplicateSuggestions();
        }}
        class="inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        <GitMerge class="h-3.5 w-3.5" style="color: var(--accent);" />
        <span>Duplicates ({duplicateClusters.length})</span>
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

  {#if mergeNotice}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-ok-bg); color: var(--status-ok-fg);">
      {mergeNotice}
    </div>
  {/if}

  {#if error}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <TblxTable
    payload={customerTable}
    searchValue={query}
    searchPlaceholder={t('customers.searchPlaceholder')}
    onSearch={(q) => {
      query = q;
      void load(true);
    }}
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
    {onNavigate}
  />
</div>

<DetailPane
  title={formMode === 'create'
    ? t('customers.new')
    : formMode === 'edit'
      ? t('customers.editAddress')
      : selectedCustomer
        ? selectedCustomer.name
        : 'Recipient'}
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

      {#if selectedCluster && selectedCluster.was_alias && typeof variantFilter === 'number'}
        <div
          class="flex items-center justify-between gap-2 rounded-lg border px-3 py-2 text-[11px]"
          style="border-color: var(--accent); background: var(--bg-card);"
        >
          <span>
            Opened via legacy address variant <strong>#{selectedCluster.requested_id}</strong> — showing only consignments for that exact address.
          </span>
          <button
            type="button"
            onclick={() => void switchVariantFilter('all')}
            class="shrink-0 font-semibold underline"
            style="color: var(--accent);"
          >
            Show all ({selectedCluster.total_orders})
          </button>
        </div>
      {/if}

      {#if selectedCluster}
        <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
          <div class="mb-2 flex items-center justify-between gap-2">
            <h3 class="text-[11px] font-bold uppercase" style="color: var(--text-muted);">
              Legacy Address Variants ({selectedCluster.aliases.length})
            </h3>
            <button
              type="button"
              onclick={() => (mergePickerOpen = !mergePickerOpen)}
              class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-semibold"
              style="border-color: var(--border-color); background: var(--bg-main);"
            >
              <GitMerge class="h-3 w-3" />
              Merge alias…
            </button>
          </div>

          {#if selectedCluster.aliases.length === 0}
            <p class="text-[11px]" style="color: var(--text-muted);">
              No legacy aliases merged into this recipient yet.
            </p>
          {:else}
            <ul class="divide-y overflow-hidden rounded-md border" style="border-color: var(--border-color); background: var(--bg-main);">
              {#each selectedCluster.aliases as al}
                <li class="flex items-center justify-between gap-2 px-2.5 py-1.5" style="border-color: var(--border-color);">
                  <div class="min-w-0">
                    <div class="flex items-center gap-1.5 truncate font-semibold">
                      <span class="truncate">{al.name}</span>
                      {#if al.reason}
                        <StatusBadge label={al.reason} tone="neutral" />
                      {/if}
                    </div>
                    <div class="truncate text-[10px]" style="color: var(--text-muted);">
                      {[al.street, [al.zip, al.city].filter(Boolean).join(' ')].filter(Boolean).join(', ') || 'No street'} · {al.order_count} orders
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={mergeBusy}
                    onclick={() => void unmergeAlias(al.id)}
                    title="Unmerge alias back to standalone customer"
                    class="inline-flex shrink-0 items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-semibold disabled:opacity-50"
                    style="border-color: var(--border-color); background: var(--bg-card);"
                  >
                    <Unlink class="h-2.5 w-2.5" />
                    Unmerge
                  </button>
                </li>
              {/each}
            </ul>
          {/if}

          {#if mergePickerOpen}
            <div class="mt-2.5 space-y-2 border-t pt-2.5" style="border-color: var(--border-color);">
              <form
                class="flex flex-wrap gap-1.5"
                onsubmit={(e) => {
                  e.preventDefault();
                  void searchMergeCandidates();
                }}
              >
                <input
                  type="text"
                  bind:value={mergeQuery}
                  oninput={scheduleMergeSearch}
                  placeholder="Type to search legacy recipient to merge as alias…"
                  class="min-w-0 flex-1 rounded border px-2 py-1 text-xs"
                  style="border-color: var(--border-color); background: var(--bg-main);"
                />
                <select
                  bind:value={mergeReason}
                  class="rounded border px-1.5 py-1 text-xs"
                  style="border-color: var(--border-color); background: var(--bg-main);"
                >
                  <option value="typo">typo</option>
                  <option value="rename">rename</option>
                  <option value="former_address">former_address</option>
                </select>
                {#if searchingMerge}
                  <span class="self-center px-1 text-[11px]" style="color: var(--text-muted);">…</span>
                {/if}
              </form>
              {#if mergeCandidates.length > 0}
                <ul class="max-h-48 divide-y overflow-y-auto rounded border" style="border-color: var(--border-color); background: var(--bg-main);">
                  {#each mergeCandidates as cand}
                    <li class="flex items-center justify-between gap-2 px-2 py-1.5" style="border-color: var(--border-color);">
                      <div class="min-w-0">
                        <div class="truncate font-semibold">{cand.name}</div>
                        <div class="truncate text-[10px]" style="color: var(--text-muted);">
                          {[cand.street, cand.zip, cand.city, cand.country].filter(Boolean).join(', ')} · {cand.record_count} orders
                        </div>
                      </div>
                      <button
                        type="button"
                        disabled={mergeBusy}
                        onclick={() => cand.id && void mergeIntoSelected(cand.id)}
                        class="shrink-0 rounded border px-2 py-0.5 text-[10px] font-semibold"
                        style="border-color: var(--border-color); background: var(--bg-card);"
                      >
                        Merge
                      </button>
                    </li>
                  {/each}
                </ul>
              {:else if mergeQuery.trim() && !searchingMerge}
                <p class="text-[11px]" style="color: var(--text-muted);">No matching recipients found.</p>
              {/if}
            </div>
          {/if}
        </div>
      {/if}

      <div>
        <div class="mb-1.5 flex flex-wrap items-center justify-between gap-2">
          <h3 class="text-xs font-bold uppercase" style="color: var(--text-muted);">
            {t('customers.orders')} ({loadingOrders ? '…' : customerOrders.length})
          </h3>
        </div>

        {#if selectedCluster && selectedCluster.aliases.length > 0}
          <div class="mb-2 flex flex-wrap gap-1">
            <button
              type="button"
              onclick={() => void switchVariantFilter('all')}
              class="rounded-full border px-2 py-0.5 text-[10px] font-semibold"
              style={variantFilter === 'all'
                ? 'border-color: var(--accent); background: var(--accent-strong); color: #ffffff;'
                : 'border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);'}
            >
              All variants ({selectedCluster.total_orders})
            </button>
            <button
              type="button"
              onclick={() => void switchVariantFilter('exact')}
              class="rounded-full border px-2 py-0.5 text-[10px] font-semibold"
              style={variantFilter === 'exact'
                ? 'border-color: var(--accent); background: var(--accent-strong); color: #ffffff;'
                : 'border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);'}
              title={`Exact canonical address: ${selectedCluster.canonical.street || selectedCluster.canonical.name}`}
            >
              Exact master only ({selectedCluster.canonical.order_count})
            </button>
            {#each selectedCluster.aliases as al}
              <button
                type="button"
                onclick={() => void switchVariantFilter(al.id)}
                class="max-w-[200px] truncate rounded-full border px-2 py-0.5 text-[10px] font-semibold"
                style={variantFilter === al.id
                  ? 'border-color: var(--accent); background: var(--accent-strong); color: #ffffff;'
                  : 'border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);'}
                title={`Legacy alias #${al.id}: ${al.name} — ${al.street || 'no street'}`}
              >
                {al.street || al.name} ({al.order_count})
              </button>
            {/each}
          </div>
        {/if}

        {#if loadingOrders}
          <p style="color: var(--text-muted);">Loading orders…</p>
        {:else if customerOrders.length === 0}
          <p style="color: var(--text-muted);">No linked consignments found for this address filter.</p>
        {:else}
          <ul
            class="divide-y overflow-hidden rounded-lg border"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            {#each customerOrders as o}
              <li
                class="flex items-center justify-between gap-2 px-2.5 py-1.5"
                style="border-color: var(--border-color);"
              >
                <span class="flex min-w-0 items-center gap-2">
                  <a
                    href={`/shipments/${o.id}`}
                    onclick={(e) => {
                      if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                        e.preventDefault();
                        onNavigate?.('consignments', String(o.id));
                      }
                    }}
                    class="select-text shrink-0 font-mono font-bold underline-offset-2 hover:underline"
                    style="color: var(--accent);"
                  >
                    #{o.consignment_number}
                  </a>
                  <StatusBadge label={formatState(o.effective_state || o.state)} tone={stateTone(o.effective_state || o.state)} />
                  <span class="inline-flex min-w-0 items-center gap-1.5 truncate text-[11px]" style="color: var(--text-muted);">
                    <span class="truncate">{formatCompany(o.company, companyNames)} ·</span>
                    <CountryFlag country={o.destination_country} senderCompany={o.company} width={14} />
                    <span class="shrink-0">{formatCountry(o.destination_country)}</span>
                  </span>
                </span>
                <span class="flex shrink-0 items-center gap-2 whitespace-nowrap text-[10px]" style="color: var(--text-muted);">
                  <span class="font-mono">{formatDate(o.consignment_date)}</span>
                  <a
                    href={`/api/consignments/${o.id}/pdf/delivery_note`}
                    target="_blank"
                    rel="noreferrer"
                    class="rounded border px-1.5 py-0.5 font-semibold"
                    style="border-color: var(--border-color); background: var(--bg-main); color: var(--text-main);"
                  >
                    PDF
                  </a>
                </span>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>

<DetailPane
  title={`Recipient Duplicate Suggestions (${duplicateClusters.length})`}
  open={duplicatesOpen}
  onClose={() => (duplicatesOpen = false)}
>
  <div class="space-y-4 text-xs">
    <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
      <p class="text-[11px]" style="color: var(--text-muted);">
        Merges preserve all legacy recipient rows, consignment links, and GoBD invoice snapshots. Every merge is reversible.
      </p>
      {#if obviousCount > 0}
        <button
          type="button"
          disabled={mergeBusy}
          onclick={() => void autoMergeObvious()}
          class="inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-semibold text-white disabled:opacity-50"
          style="background: var(--accent-strong);"
        >
          <Sparkles class="h-3.5 w-3.5" />
          Auto-merge {obviousCount} Obvious
        </button>
      {/if}
    </div>

    {#if loadingDuplicates}
      <p style="color: var(--text-muted);">Scanning recipient records…</p>
    {:else if duplicateClusters.length === 0}
      <p style="color: var(--text-muted);">No duplicate or site-rename suggestions detected.</p>
    {:else}
      {#each duplicateClusters as cl, idx}
        <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
          <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-1.5">
              <StatusBadge
                label={cl.confidence === 'obvious' ? 'Obvious duplicate' : cl.reason === 'rename' ? 'Possible rename' : 'Suggested'}
                tone={cl.confidence === 'obvious' ? 'ok' : 'warn'}
              />
              <span class="font-mono text-[10px]" style="color: var(--text-muted);">
                {cl.candidates.length} entries · {formatCountry(cl.suggested_master.country)} {cl.suggested_master.zip}
              </span>
            </div>
            <div class="flex items-center gap-1.5">
              <select
                value={selectedReasons[idx] ?? cl.reason}
                onchange={(e) => {
                  selectedReasons = { ...selectedReasons, [idx]: (e.currentTarget as HTMLSelectElement).value };
                }}
                class="rounded border px-1.5 py-0.5 text-[11px]"
                style="border-color: var(--border-color); background: var(--bg-main);"
              >
                <option value="typo">typo</option>
                <option value="rename">rename</option>
                <option value="former_address">former_address</option>
              </select>
              <button
                type="button"
                disabled={mergeBusy}
                onclick={() => void mergeSuggestedCluster(idx)}
                class="rounded px-2.5 py-1 text-[11px] font-semibold text-white disabled:opacity-50"
                style="background: var(--accent-strong);"
              >
                Merge into Master
              </button>
            </div>
          </div>

          <ul class="divide-y overflow-hidden rounded border" style="border-color: var(--border-color); background: var(--bg-main);">
            {#each cl.candidates as cand}
              <li class="flex items-center justify-between gap-2 px-2.5 py-1.5" style="border-color: var(--border-color);">
                <label class="flex min-w-0 cursor-pointer items-center gap-2">
                  <input
                    type="radio"
                    name={`master-${idx}`}
                    checked={(selectedMasters[idx] ?? cl.suggested_master.id) === cand.id}
                    onchange={() => {
                      selectedMasters = { ...selectedMasters, [idx]: cand.id };
                    }}
                  />
                  <span class="min-w-0">
                    <span class="block truncate font-semibold">
                      {cand.name}
                      {#if (selectedMasters[idx] ?? cl.suggested_master.id) === cand.id}
                        <span class="ml-1 text-[10px] font-bold" style="color: var(--accent);">(Master)</span>
                      {/if}
                    </span>
                    <span class="block truncate text-[10px]" style="color: var(--text-muted);">
                      {[cand.street || 'no street', cand.zip, cand.city].filter(Boolean).join(', ')}
                    </span>
                  </span>
                </label>
                <span class="shrink-0 font-mono text-[10px]" style="color: var(--text-muted);">
                  {cand.order_count} orders
                </span>
              </li>
            {/each}
          </ul>
        </div>
      {/each}
    {/if}
  </div>
</DetailPane>
