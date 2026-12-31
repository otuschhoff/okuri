<script lang="ts">
  import type { NavTab } from './Sidebar.svelte';

  interface Props {
    open: boolean;
    onClose: () => void;
    onSelect: (tab: NavTab) => void;
  }

  let { open, onClose, onSelect }: Props = $props();
  let query = $state('');

  const actions: { id: NavTab; title: string; subtitle: string }[] = [
    { id: 'dashboard', title: 'Dashboard', subtitle: 'KPI overview, carrier queue, and live SSE stream' },
    { id: 'consignments', title: 'Consignments', subtitle: 'Search, create, transition, and export shipping documents' },
    { id: 'customers', title: 'Customers', subtitle: 'Browse customer companies, addresses, and their orders' },
    { id: 'packing', title: 'Packing & HU', subtitle: 'Handling unit trees, packages, and serial items' },
    { id: 'carrier', title: 'Carrier Bridge', subtitle: 'Dispatch DHL/FedEx/UPS labels, archive, and queue' },
    { id: 'masterdata', title: 'Master Data', subtitle: 'Addresses, parts, and commodity codes' },
    { id: 'routing', title: 'Forwarder Routing', subtitle: 'Country/ZIP routing matrix and zone costs' },
    { id: 'prefcalc', title: 'Preference Calculation', subtitle: 'BOM origin rollup and customs preference rules' },
    { id: 'migration', title: 'Database Migration', subtitle: 'MSSQL -> SQLite sync, SHA-256 verify, cutover, CSV archive' },
    { id: 'audit', title: 'Audit & Scheduler', subtitle: 'Background jobs and security audit status' },
    { id: 'settings', title: 'Settings', subtitle: 'Toggle read-only safety mode and display preferences' }
  ];

  const filtered = $derived(
    actions.filter((a) => {
      const q = query.trim().toLowerCase();
      if (!q) return true;
      return a.title.toLowerCase().includes(q) || a.subtitle.toLowerCase().includes(q);
    })
  );

  function choose(tab: NavTab): void {
    onSelect(tab);
    query = '';
    onClose();
  }
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 flex items-start justify-center bg-black/60 pt-24"
    role="dialog"
    aria-modal="true"
    aria-label="Command palette"
  >
    <div
      class="w-full max-w-lg rounded-xl border p-3 shadow-2xl"
      style="background: var(--bg-main); border-color: var(--border-color);"
    >
      <input
        type="text"
        bind:value={query}
        placeholder="Jump to view…"
        class="mb-2 w-full"
        onkeydown={(e) => {
          if (e.key === 'Escape') onClose();
          if (e.key === 'Enter' && filtered.length > 0) choose(filtered[0].id);
        }}
      />
      <div class="max-h-72 space-y-1 overflow-y-auto">
        {#each filtered as action}
          <button
            type="button"
            onclick={() => choose(action.id)}
            class="flex w-full flex-col rounded-md px-3 py-2 text-left hover:opacity-90"
            style="background: var(--bg-card);"
          >
            <span class="text-sm font-semibold">{action.title}</span>
            <span class="text-xs" style="color: var(--text-muted);">{action.subtitle}</span>
          </button>
        {/each}
        {#if filtered.length === 0}
          <div class="px-3 py-6 text-center text-xs" style="color: var(--text-muted);">
            No matching destinations.
          </div>
        {/if}
      </div>
      <div class="mt-2 flex justify-end">
        <button
          type="button"
          onclick={onClose}
          class="rounded px-2.5 py-1 text-xs"
          style="background: var(--bg-hover);"
        >
          Close (Esc)
        </button>
      </div>
    </div>
  </div>
{/if}
