<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type Consignment, type ConsignmentLog } from '../lib/api';
  import { formatCompany, formatCountry, formatState, stateTone } from '../lib/labels';
  import MultiFilterPicker from '../lib/components/MultiFilterPicker.svelte';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  interface ConsignmentDocument {
    id: number;
    guid: string;
    company: string;
    document_type: string;
    doc_number: string;
  }

  interface DocumentItem {
    id: number;
    part: string;
    description1?: string;
    quantity?: string;
    quantity_unit?: string;
  }

  type ColKey = 'number' | 'date' | 'company' | 'dest' | 'state' | 'docs';

  const ALL_COLS: { key: ColKey; label: string }[] = [
    { key: 'number', label: 'Number' },
    { key: 'date', label: 'Date' },
    { key: 'company', label: 'Company' },
    { key: 'dest', label: 'Destination' },
    { key: 'state', label: 'State' },
    { key: 'docs', label: 'Docs' }
  ];

  const PREFS_KEY = 'okuri_consignments_cols_v1';

  let items = $state<Consignment[]>([]);
  let companyNames = $state<Record<string, string>>({});
  let selectedStates = $state<string[]>([]);
  let search = $state('');
  let colFilters = $state<Record<string, string>>({});
  let sortKey = $state<ColKey>('date');
  let sortDir = $state<'asc' | 'desc'>('desc');
  let colOrder = $state<ColKey[]>(ALL_COLS.map((c) => c.key));
  let hiddenCols = $state<ColKey[]>([]);
  let showColMenu = $state(false);
  let dragKey = $state<ColKey | ''>('');
  let loading = $state(false);
  let error = $state('');

  let company = $state('318');
  let consignmentNumber = $state(1001);
  let destCountry = $state('DE');

  let activeConsignment = $state<Consignment | null>(null);
  let activeLogs = $state<ConsignmentLog[]>([]);
  let activeDocs = $state<ConsignmentDocument[]>([]);
  let activeItems = $state<DocumentItem[]>([]);
  let activePackingCount = $state(0);

  const stateOptions = [
    { value: 'O', label: 'Open (O)' },
    { value: 'F', label: 'Released (F)' },
    { value: 'V', label: 'Shipped (V)' },
    { value: 'E', label: 'Exported (E)' },
    { value: 'R', label: 'Ready (R)' },
    { value: 'S', label: 'Shipped (S)' },
    { value: 'C', label: 'Closed (C)' },
    { value: 'X', label: 'Cancelled (X)' }
  ];

  function cellText(c: Consignment, key: ColKey): string {
    switch (key) {
      case 'number':
        return String(c.consignment_number);
      case 'date':
        return (c.consignment_date ?? '').slice(0, 10);
      case 'company':
        return formatCompany(c.company, companyNames);
      case 'dest':
        return formatCountry(c.destination_country);
      case 'state':
        return formatState(c.state);
      case 'docs':
        return String(c.document_count);
    }
  }

  const orderedCols = $derived(
    colOrder
      .map((k) => ALL_COLS.find((c) => c.key === k))
      .filter((v): v is { key: ColKey; label: string } => Boolean(v))
  );
  const visibleCols = $derived(orderedCols.filter((c) => !hiddenCols.includes(c.key)));

  const filtered = $derived.by(() => {
    const q = search.trim().toLowerCase();
    const list = items.filter((c) => {
      if (selectedStates.length > 0 && !selectedStates.includes((c.state ?? '').trim().toUpperCase())) {
        return false;
      }
      if (q) {
        const hay = `${c.consignment_number} ${cellText(c, 'company')} ${cellText(c, 'dest')} ${cellText(c, 'state')} ${cellText(c, 'date')}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      for (const col of visibleCols) {
        const cf = (colFilters[col.key] ?? '').trim().toLowerCase();
        if (cf && !cellText(c, col.key).toLowerCase().includes(cf)) return false;
      }
      return true;
    });

    const mult = sortDir === 'asc' ? 1 : -1;
    return [...list].sort((a, b) => {
      if (sortKey === 'number') return (a.consignment_number - b.consignment_number) * mult;
      if (sortKey === 'docs') return (a.document_count - b.document_count) * mult;
      return cellText(a, sortKey).localeCompare(cellText(b, sortKey), undefined, { numeric: true, sensitivity: 'base' }) * mult;
    });
  });

  function persistCols(): void {
    try {
      localStorage.setItem(PREFS_KEY, JSON.stringify({ order: colOrder, hidden: hiddenCols }));
    } catch {
      // Ignore storage errors.
    }
  }

  function toggleSort(key: ColKey): void {
    if (sortKey === key) {
      sortDir = sortDir === 'asc' ? 'desc' : 'asc';
    } else {
      sortKey = key;
      sortDir = 'asc';
    }
  }

  function toggleHidden(key: ColKey): void {
    if (hiddenCols.includes(key)) {
      hiddenCols = hiddenCols.filter((k) => k !== key);
    } else if (visibleCols.length > 1) {
      hiddenCols = [...hiddenCols, key];
    }
    persistCols();
  }

  function moveCol(key: ColKey, delta: number): void {
    const idx = colOrder.indexOf(key);
    const nextIdx = idx + delta;
    if (idx < 0 || nextIdx < 0 || nextIdx >= colOrder.length) return;
    const next = [...colOrder];
    const [moved] = next.splice(idx, 1);
    next.splice(nextIdx, 0, moved);
    colOrder = next;
    persistCols();
  }

  function dropCol(target: ColKey): void {
    if (!dragKey || dragKey === target) return;
    const from = colOrder.indexOf(dragKey);
    const to = colOrder.indexOf(target);
    if (from < 0 || to < 0) return;
    const next = [...colOrder];
    const [moved] = next.splice(from, 1);
    next.splice(to, 0, moved);
    colOrder = next;
    dragKey = '';
    persistCols();
  }

  async function load(): Promise<void> {
    loading = true;
    error = '';
    try {
      const [cResp, namesResp] = await Promise.all([
        apiRequest<Consignment[]>('/api/consignments?limit=500&sort_by=date&sort_dir=desc'),
        apiRequest<Record<string, string>>('/api/companies').catch(() => ({}))
      ]);
      items = cResp ?? [];
      companyNames = namesResp ?? {};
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
    activeLogs = [];
    activeDocs = [];
    activeItems = [];
    activePackingCount = 0;
    try {
      const [detail, docsResp] = await Promise.all([
        apiRequest<{ consignment: Consignment; logs: ConsignmentLog[] }>(`/api/consignments/${c.id}`),
        apiRequest<{
          documents: ConsignmentDocument[];
          items: DocumentItem[];
          packing: unknown[];
        }>(`/api/consignments/${c.id}/documents`)
      ]);
      activeConsignment = detail.consignment ?? c;
      activeLogs = detail.logs ?? [];
      activeDocs = docsResp.documents ?? [];
      activeItems = docsResp.items ?? [];
      activePackingCount = (docsResp.packing ?? []).length;
    } catch {
      // Partial details remain visible.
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
    try {
      const raw = localStorage.getItem(PREFS_KEY);
      if (raw) {
        const parsed = JSON.parse(raw) as { order?: ColKey[]; hidden?: ColKey[] };
        const validKeys = ALL_COLS.map((c) => c.key);
        const validOrder = (parsed.order ?? []).filter((k) => validKeys.includes(k));
        const missing = validKeys.filter((k) => !validOrder.includes(k));
        colOrder = [...validOrder, ...missing];
        hiddenCols = (parsed.hidden ?? []).filter((k) => validKeys.includes(k));
      }
    } catch {
      // Ignore storage errors.
    }
    void load();
  });
</script>

<div class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">Consignments</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        Showing {filtered.length} of {items.length} loaded consignments (newest first).
      </p>
    </div>
    <div class="flex flex-wrap items-center gap-2">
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
    <div class="relative flex items-center gap-2">
      <input type="search" bind:value={search} placeholder="Global filter…" class="w-48" />
      <button
        type="button"
        onclick={() => (showColMenu = !showColMenu)}
        class="rounded-md border px-2.5 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        Columns ({visibleCols.length}/{ALL_COLS.length})
      </button>
      {#if showColMenu}
        <div
          class="absolute right-0 top-10 z-30 w-60 rounded-lg border p-2.5 shadow-xl"
          style="background: var(--bg-main); border-color: var(--border-color);"
        >
          <div class="mb-2 flex items-center justify-between text-[11px] font-bold uppercase" style="color: var(--text-muted);">
            <span>Show / Reorder</span>
            <button type="button" onclick={() => (showColMenu = false)} class="underline">Done</button>
          </div>
          <div class="space-y-1 text-xs">
            {#each orderedCols as col, i}
              <div class="flex items-center justify-between rounded px-1.5 py-1" style="background: var(--bg-card);">
                <label class="flex items-center gap-1.5">
                  <input type="checkbox" checked={!hiddenCols.includes(col.key)} onchange={() => toggleHidden(col.key)} />
                  <span>{col.label}</span>
                </label>
                <div class="flex gap-0.5">
                  <button type="button" disabled={i === 0} onclick={() => moveCol(col.key, -1)} class="rounded px-1 text-[10px] disabled:opacity-30" style="background: var(--bg-hover);">←</button>
                  <button type="button" disabled={i === orderedCols.length - 1} onclick={() => moveCol(col.key, 1)} class="rounded px-1 text-[10px] disabled:opacity-30" style="background: var(--bg-hover);">→</button>
                </div>
              </div>
            {/each}
          </div>
        </div>
      {/if}
    </div>
  </div>

  <div class="overflow-x-auto rounded-lg border" style="border-color: var(--border-color);">
    <table class="w-full border-collapse text-left text-xs">
      <thead>
        <tr style="background: var(--bg-card); border-bottom: 1px solid var(--border-color);">
          {#each visibleCols as col}
            <th
              draggable="true"
              ondragstart={() => (dragKey = col.key)}
              ondragover={(e) => e.preventDefault()}
              ondrop={() => dropCol(col.key)}
              onclick={() => toggleSort(col.key)}
              class="cursor-pointer select-none px-3 py-2 font-semibold uppercase"
              style="color: var(--text-muted);"
              title="Click to sort; drag to reorder"
            >
              {col.label}
              {#if sortKey === col.key}
                <span class="ml-1">{sortDir === 'asc' ? '▲' : '▼'}</span>
              {/if}
            </th>
          {/each}
          <th class="px-3 py-2 font-semibold uppercase" style="color: var(--text-muted);">Actions</th>
        </tr>
        <tr style="background: var(--bg-main); border-bottom: 1px solid var(--border-color);">
          {#each visibleCols as col}
            <th class="px-2 py-1">
              <input
                type="search"
                value={colFilters[col.key] ?? ''}
                oninput={(e) => {
                  colFilters = { ...colFilters, [col.key]: (e.currentTarget as HTMLInputElement).value };
                }}
                placeholder={`Filter ${col.label}…`}
                class="w-full px-1.5 py-0.5 text-[11px]"
              />
            </th>
          {/each}
          <th></th>
        </tr>
      </thead>
      <tbody>
        {#each filtered as c}
          <tr class="border-b" style="border-color: var(--border-color);">
            {#each visibleCols as col}
              <td class="px-3 py-2 {col.key === 'number' || col.key === 'date' ? 'font-mono' : ''}">
                {#if col.key === 'state'}
                  <StatusBadge label={formatState(c.state)} tone={stateTone(c.state)} />
                {:else if col.key === 'number'}
                  <span class="font-semibold">{c.consignment_number}</span>
                {:else}
                  {cellText(c, col.key)}
                {/if}
              </td>
            {/each}
            <td class="px-3 py-2">
              <div class="flex flex-wrap gap-1.5">
                <button
                  type="button"
                  onclick={() => inspect(c)}
                  class="rounded border px-2 py-0.5 text-xs"
                  style="border-color: var(--border-color); background: var(--bg-card);"
                >
                  Docs &amp; Inspect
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
            <td colspan={visibleCols.length + 1} class="px-3 py-8 text-center text-xs" style="color: var(--text-muted);">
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
    <div class="space-y-5 text-xs">
      <div class="grid grid-cols-2 gap-2 rounded-lg p-3" style="background: var(--bg-card);">
        <div><span style="color: var(--text-muted);">Company:</span> <strong>{formatCompany(activeConsignment.company, companyNames)}</strong></div>
        <div><span style="color: var(--text-muted);">Destination:</span> <strong>{formatCountry(activeConsignment.destination_country)}</strong></div>
        <div><span style="color: var(--text-muted);">State:</span> <StatusBadge label={formatState(activeConsignment.state)} tone={stateTone(activeConsignment.state)} /></div>
        <div><span style="color: var(--text-muted);">Handling Units:</span> <strong>{activePackingCount}</strong></div>
      </div>

      <div class="flex flex-wrap gap-2">
        <a href={`/api/consignments/${activeConsignment.id}/pdf/shipping_list`} target="_blank" rel="noreferrer" class="rounded border px-2.5 py-1 font-semibold" style="border-color: var(--border-color); background: var(--bg-card);">Shipping List PDF</a>
        <a href={`/api/consignments/${activeConsignment.id}/pdf/packing_list`} target="_blank" rel="noreferrer" class="rounded border px-2.5 py-1 font-semibold" style="border-color: var(--border-color); background: var(--bg-card);">Packing List PDF</a>
        <a href={`/api/consignments/${activeConsignment.id}/pdf/commercial_invoice`} target="_blank" rel="noreferrer" class="rounded border px-2.5 py-1 font-semibold" style="border-color: var(--border-color); background: var(--bg-card);">Commercial Invoice PDF</a>
      </div>

      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">Referenced Documents ({activeDocs.length})</h3>
        {#if activeDocs.length === 0}
          <p style="color: var(--text-muted);">No linked dDocument headers found.</p>
        {:else}
          <ul class="space-y-1.5">
            {#each activeDocs as doc}
              <li class="rounded p-2" style="background: var(--bg-card);">
                <div class="font-semibold">{doc.document_type || 'Document'} · <span class="font-mono">{doc.doc_number || doc.id}</span></div>
                <div class="font-mono text-[11px]" style="color: var(--text-muted);">GUID: {doc.guid}</div>
              </li>
            {/each}
          </ul>
        {/if}
      </div>

      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">Document Line Items ({activeItems.length})</h3>
        {#if activeItems.length === 0}
          <p style="color: var(--text-muted);">No document line items recorded.</p>
        {:else}
          <ul class="space-y-1.5">
            {#each activeItems as it}
              <li class="rounded p-2" style="background: var(--bg-card);">
                <div class="font-mono font-semibold">{it.part || `Item #${it.id}`}</div>
                {#if it.description1}
                  <div>{it.description1}</div>
                {/if}
                <div style="color: var(--text-muted);">Qty: {it.quantity ?? '—'} {it.quantity_unit ?? ''}</div>
              </li>
            {/each}
          </ul>
        {/if}
      </div>

      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">State Transitions</h3>
        <div class="flex flex-wrap gap-2">
          {#each ['R', 'S', 'C', 'X'] as nextState}
            <button
              type="button"
              onclick={() => activeConsignment && transition(activeConsignment.id, nextState)}
              class="rounded border px-2.5 py-1 font-semibold"
              style="border-color: var(--border-color); background: var(--bg-card);"
            >
              Transition → {formatState(nextState)}
            </button>
          {/each}
        </div>
      </div>

      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">Audit Trail ({activeLogs.length})</h3>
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
