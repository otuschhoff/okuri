<script lang="ts">
  import { onMount } from 'svelte';
  import { RefreshCw, UserCheck, Link2, Unlink } from '@lucide/svelte';
  import { apiRequest, apiRequestWithMeta } from '../lib/api';
  import {
    formatAuditAction,
    formatCompany,
    formatCountry,
    formatDateTime
  } from '../lib/labels';
  import { t } from '../lib/i18n.svelte';
  import { appendVisibilityParam, getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import type { GUITablePayload } from '../lib/tblx';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import TblxTable from '../lib/components/TblxTable.svelte';

  interface Props {
    selectedId?: string;
    onSelectId?: (id?: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { selectedId, onSelectId, onNavigate }: Props = $props();

  interface AgentSummary {
    username: string;
    action_count: number;
    consignment_count: number;
    first_action_at: string;
    last_action_at: string;
    ad_display_name?: string;
    ad_upn?: string;
    ad_email?: string;
    ad_sam_account_name?: string;
    ad_department?: string;
    ad_enabled?: boolean;
    match_method?: string;
    match_confidence?: string;
    directory_synced_at?: string;
  }

  interface DirectoryUser {
    sam_account_name: string;
    user_principal_name: string;
    display_name: string;
    email: string;
    department: string;
    distinguished_name: string;
    enabled: boolean;
  }

  interface DirectorySyncSummary {
    total_agents: number;
    matched: number;
    unmatched: number;
    skipped_manual: number;
    errors: number;
  }

  interface AgentAction {
    id: number;
    consignment_id: number;
    consignment_number: number;
    company_code: string;
    destination_country: string;
    logged_at: string;
    action_type: number;
    info: string;
    username: string;
  }

  const PAGE_SIZE = 100;

  let agents = $state<AgentSummary[]>([]);
  let totalAgents = $state<number | undefined>(undefined);
  let matchedAgents = $state<number | undefined>(undefined);
  let companyNames = $state<Record<string, string>>({});
  let query = $state('');
  let loading = $state(false);
  let loadingMore = $state(false);
  let hasMore = $state(false);
  let nextOffset = $state(0);
  let error = $state('');

  let selectedAgent = $state<AgentSummary | null>(null);
  let agentActions = $state<AgentAction[]>([]);
  let loadingActions = $state(false);

  const formattedAgentActions = $derived(
    agentActions.map((act) => ({ act, fmt: formatAuditAction(act.action_type, act.info) }))
  );
  let syncingDir = $state(false);
  let dirNotice = $state('');

  let pickerOpen = $state(false);
  let dirQuery = $state('');
  let dirResults = $state<DirectoryUser[]>([]);
  let searchingDir = $state(false);
  let savingLink = $state(false);

  function matchBadge(a: AgentSummary): { label: string; tone: 'ok' | 'warn' | 'err' | 'neutral' } {
    if (!a.ad_sam_account_name && !a.ad_upn) {
      return { label: a.match_method === 'unmatched' ? 'Unmatched' : 'Pending', tone: 'neutral' };
    }
    if (a.ad_enabled === false) {
      return { label: 'Disabled', tone: 'warn' };
    }
    if (a.match_confidence === 'manual') return { label: 'Manual', tone: 'ok' };
    if (a.match_confidence === 'exact' || a.match_confidence === 'high') return { label: 'Matched', tone: 'ok' };
    if (a.match_confidence === 'medium') return { label: 'Inferred', tone: 'warn' };
    return { label: a.match_confidence || 'Matched', tone: 'neutral' };
  }

  async function syncDirectory(): Promise<void> {
    if (syncingDir) return;
    syncingDir = true;
    dirNotice = '';
    error = '';
    try {
      const sum = await apiRequest<DirectorySyncSummary>('/api/agents/sync-directory', { method: 'POST' });
      dirNotice = `Directory sync complete: ${sum.matched} matched, ${sum.unmatched} unmatched, ${sum.skipped_manual} manual preserved.`;
      await load(true);
      if (selectedAgent) {
        const refreshed = await apiRequest<AgentSummary>(
          withVisibilityQuery(`/api/agents/${encodeURIComponent(selectedAgent.username)}`)
        ).catch(() => null);
        if (refreshed) selectedAgent = refreshed;
      }
    } catch (e) {
      error = e instanceof Error ? e.message : 'AD/Entra directory sync failed';
    } finally {
      syncingDir = false;
    }
  }

  async function searchDirectory(): Promise<void> {
    const q = dirQuery.trim();
    if (!q) {
      dirResults = [];
      return;
    }
    searchingDir = true;
    try {
      dirResults =
        (await apiRequest<DirectoryUser[]>(
          `/api/directory/users?q=${encodeURIComponent(q)}&limit=15`
        )) ?? [];
    } catch {
      dirResults = [];
    } finally {
      searchingDir = false;
    }
  }

  async function assignDirectoryUser(agentUsername: string, user: DirectoryUser): Promise<void> {
    savingLink = true;
    error = '';
    try {
      const updated = await apiRequest<AgentSummary>(
        `/api/agents/${encodeURIComponent(agentUsername)}/directory-link`,
        {
          method: 'PUT',
          body: JSON.stringify(user)
        }
      );
      selectedAgent = updated;
      pickerOpen = false;
      dirQuery = '';
      dirResults = [];
      await load(true);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to save directory link';
    } finally {
      savingLink = false;
    }
  }

  async function clearDirectoryLink(agentUsername: string): Promise<void> {
    savingLink = true;
    error = '';
    try {
      await apiRequest(`/api/agents/${encodeURIComponent(agentUsername)}/directory-link`, {
        method: 'DELETE'
      });
      await load(true);
      const refreshed = await apiRequest<AgentSummary>(
        withVisibilityQuery(`/api/agents/${encodeURIComponent(agentUsername)}`)
      ).catch(() => null);
      if (refreshed) selectedAgent = refreshed;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to clear directory link';
    } finally {
      savingLink = false;
    }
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
        apiRequestWithMeta<AgentSummary[]>(`/api/agents?${qs.toString()}`),
        reset
          ? apiRequest<Record<string, string>>(withVisibilityQuery('/api/companies')).catch(() => ({}))
          : Promise.resolve(companyNames)
      ]);
      const added = listResp.data ?? [];
      if (listResp.totalCount !== undefined) totalAgents = listResp.totalCount;
      if (listResp.filteredCount !== undefined) matchedAgents = listResp.filteredCount;
      if (reset) {
        agents = added;
      } else {
        const seen = new Set(agents.map((a) => a.username.toLowerCase()));
        const fresh = added.filter((a) => !seen.has(a.username.toLowerCase()));
        agents = [...agents, ...fresh];
      }
      if (reset) companyNames = names ?? {};
      nextOffset = offset + added.length;
      hasMore = added.length >= PAGE_SIZE;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load agents';
    } finally {
      loading = false;
      loadingMore = false;
    }
  }

  async function selectAgent(a: AgentSummary, updateURL = true): Promise<void> {
    selectedAgent = a;
    pickerOpen = false;
    dirQuery = '';
    dirResults = [];
    if (updateURL) onSelectId?.(a.username);
    agentActions = [];
    loadingActions = true;
    const qs = appendVisibilityParam(new URLSearchParams({ limit: '200' }));
    try {
      agentActions =
        (await apiRequest<AgentAction[]>(
          `/api/agents/${encodeURIComponent(a.username)}/actions?${qs.toString()}`
        )) ?? [];
    } catch {
      agentActions = [];
    } finally {
      loadingActions = false;
    }
  }

  async function selectAgentByUsername(username: string): Promise<void> {
    const lower = username.toLowerCase();
    const local = agents.find((a) => a.username.toLowerCase() === lower);
    if (local) {
      await selectAgent(local, false);
      return;
    }
    try {
      const fetched = await apiRequest<AgentSummary>(
        withVisibilityQuery(`/api/agents/${encodeURIComponent(username)}`)
      );
      if (fetched) {
        await selectAgent(fetched, false);
      }
    } catch {
      // Ignore missing agent username.
    }
  }

  $effect(() => {
    const target = selectedId?.trim();
    if (!target) {
      if (selectedAgent !== null) selectedAgent = null;
      return;
    }
    if (selectedAgent && selectedAgent.username.toLowerCase() === target.toLowerCase()) {
      return;
    }
    void selectAgentByUsername(target);
  });

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      void load(true);
      if (selectedAgent) void selectAgent(selectedAgent, false);
    }
    lastIncludeHidden = cur;
  });

  const agentTable = $derived<GUITablePayload>({
    version: 1,
    title: t('agents.title'),
    columns: [
      { key: 'username', header: t('agents.col.agent'), align: 'left', kind: 'text' },
      { key: 'ad_user', header: 'AD / Entra User', align: 'left', kind: 'text' },
      { key: 'ad_upn', header: 'UPN / Email', align: 'left', kind: 'text' },
      { key: 'ad_dept', header: 'Department', align: 'left', kind: 'text' },
      { key: 'match', header: 'Match', align: 'left', kind: 'text' },
      { key: 'actions', header: t('agents.col.actions'), align: 'right', kind: 'number' },
      { key: 'consignments', header: t('agents.col.consignments'), align: 'right', kind: 'number' },
      { key: 'last_action', header: t('agents.col.lastActive'), align: 'right', kind: 'date' }
    ],
    rows: agents.map((a) => [
      a.username,
      a.ad_display_name || (a.ad_sam_account_name ? a.ad_sam_account_name : '—'),
      a.ad_upn || a.ad_email || '—',
      a.ad_department || '—',
      matchBadge(a).label,
      String(a.action_count),
      String(a.consignment_count),
      formatDateTime(a.last_action_at)
    ]),
    cellLinks: agents.map((a) => [
      a.username ? `/agents/${encodeURIComponent(a.username)}` : '',
      '',
      '',
      '',
      '',
      '',
      '',
      ''
    ]),
    stats: { totalRows: agents.length }
  });

  onMount(() => {
    void load(true);
  });
</script>

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">{t('agents.title')}</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        {t('agents.subtitle')}
      </p>
    </div>
    <button
      type="button"
      disabled={syncingDir}
      onclick={() => void syncDirectory()}
      class="inline-flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-semibold disabled:opacity-50"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      <RefreshCw class="h-3.5 w-3.5 {syncingDir ? 'animate-spin' : ''}" />
      {syncingDir ? 'Syncing Directory…' : 'Sync AD / Entra Directory'}
    </button>
  </div>

  {#if dirNotice}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-ok-bg); color: var(--status-ok-fg);">
      {dirNotice}
    </div>
  {/if}

  {#if error}
    <div class="shrink-0 rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <TblxTable
    payload={agentTable}
    searchValue={query}
    searchPlaceholder={t('agents.searchPlaceholder')}
    onSearch={(q) => {
      query = q;
      void load(true);
    }}
    emptyMessage={t('agents.empty')}
    totalEstimate={totalAgents}
    filteredEstimate={query.trim() ? matchedAgents : undefined}
    hasMore={hasMore}
    loadingMore={loading || loadingMore}
    onLoadMore={() => void load(false)}
    onRowClick={(rowIdx) => {
      const a = agents[rowIdx];
      if (a) void selectAgent(a);
    }}
    {onNavigate}
  />
</div>

<DetailPane
  title={selectedAgent ? selectedAgent.username : t('agents.title')}
  open={selectedAgent !== null}
  onClose={() => {
    selectedAgent = null;
    onSelectId?.(undefined);
  }}
>
  {#if selectedAgent}
    <div class="space-y-4 text-xs">
      <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
        <div class="mb-2 flex items-center justify-between gap-2">
          <div class="flex items-center gap-1.5 font-bold uppercase" style="color: var(--text-muted);">
            <UserCheck class="h-3.5 w-3.5" style="color: var(--accent);" />
            <span>AD / Entra Identity</span>
          </div>
          <div class="flex items-center gap-1.5">
            <StatusBadge label={matchBadge(selectedAgent).label} tone={matchBadge(selectedAgent).tone} />
            <button
              type="button"
              onclick={() => (pickerOpen = !pickerOpen)}
              class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-semibold"
              style="border-color: var(--border-color); background: var(--bg-main);"
            >
              <Link2 class="h-3 w-3" />
              {selectedAgent.ad_sam_account_name ? 'Change' : 'Assign'}
            </button>
            {#if selectedAgent.match_method === 'manual'}
              <button
                type="button"
                disabled={savingLink}
                onclick={() => selectedAgent && void clearDirectoryLink(selectedAgent.username)}
                title="Remove manual override"
                class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-semibold disabled:opacity-50"
                style="border-color: var(--border-color); background: var(--bg-main);"
              >
                <Unlink class="h-3 w-3" />
                Reset
              </button>
            {/if}
          </div>
        </div>

        {#if selectedAgent.ad_sam_account_name || selectedAgent.ad_upn}
          <dl class="space-y-1.5">
            <div class="flex items-center justify-between gap-2">
              <dt style="color: var(--text-muted);">Display Name</dt>
              <dd class="select-text font-semibold">{selectedAgent.ad_display_name || '—'}</dd>
            </div>
            <div class="flex items-center justify-between gap-2">
              <dt style="color: var(--text-muted);">UPN (Entra ID)</dt>
              <dd class="select-text font-mono font-semibold">{selectedAgent.ad_upn || '—'}</dd>
            </div>
            <div class="flex items-center justify-between gap-2">
              <dt style="color: var(--text-muted);">sAMAccountName</dt>
              <dd class="select-text font-mono">{selectedAgent.ad_sam_account_name || '—'}</dd>
            </div>
            {#if selectedAgent.ad_email}
              <div class="flex items-center justify-between gap-2">
                <dt style="color: var(--text-muted);">Email</dt>
                <dd>
                  <a
                    href={`mailto:${selectedAgent.ad_email}`}
                    class="select-text underline-offset-2 hover:underline"
                    style="color: var(--accent);"
                  >
                    {selectedAgent.ad_email}
                  </a>
                </dd>
              </div>
            {/if}
            {#if selectedAgent.ad_department}
              <div class="flex items-center justify-between gap-2">
                <dt style="color: var(--text-muted);">Department</dt>
                <dd class="select-text">{selectedAgent.ad_department}</dd>
              </div>
            {/if}
            <div class="flex items-center justify-between gap-2 text-[11px]" style="color: var(--text-muted);">
              <dt>Match Rule</dt>
              <dd class="font-mono">{selectedAgent.match_method || '—'}</dd>
            </div>
          </dl>
        {:else}
          <p style="color: var(--text-muted);">
            No active AD/Entra user matched automatically (likely a legacy, service, or departed account). Click <strong>Assign</strong> to map manually.
          </p>
        {/if}

        {#if pickerOpen}
          <div class="mt-3 space-y-2 border-t pt-3" style="border-color: var(--border-color);">
            <form
              class="flex gap-1.5"
              onsubmit={(e) => {
                e.preventDefault();
                void searchDirectory();
              }}
            >
              <input
                type="text"
                bind:value={dirQuery}
                placeholder="Search AD/Entra user (name, UPN, sAM)…"
                class="min-w-0 flex-1 rounded border px-2 py-1 text-xs"
                style="border-color: var(--border-color); background: var(--bg-main);"
              />
              <button
                type="submit"
                disabled={searchingDir}
                class="rounded px-2.5 py-1 text-xs font-semibold text-white disabled:opacity-50"
                style="background: var(--accent-strong);"
              >
                {searchingDir ? '…' : 'Search'}
              </button>
            </form>
            {#if dirResults.length > 0}
              <ul class="max-h-48 space-y-1 overflow-y-auto">
                {#each dirResults as u}
                  <li class="flex items-center justify-between gap-2 rounded border px-2 py-1.5" style="border-color: var(--border-color); background: var(--bg-main);">
                    <div class="min-w-0">
                      <div class="truncate font-semibold">
                        {u.display_name || u.sam_account_name}
                        {#if !u.enabled}
                          <span class="ml-1 text-[10px]" style="color: var(--status-warn-fg);">(disabled)</span>
                        {/if}
                      </div>
                      <div class="truncate font-mono text-[10px]" style="color: var(--text-muted);">
                        {u.user_principal_name || u.email || u.sam_account_name}{u.department ? ` · ${u.department}` : ''}
                      </div>
                    </div>
                    <button
                      type="button"
                      disabled={savingLink}
                      onclick={() => selectedAgent && void assignDirectoryUser(selectedAgent.username, u)}
                      class="shrink-0 rounded border px-2 py-0.5 text-[11px] font-semibold disabled:opacity-50"
                      style="border-color: var(--border-color); background: var(--bg-card);"
                    >
                      Select
                    </button>
                  </li>
                {/each}
              </ul>
            {:else if !searchingDir && dirQuery.trim()}
              <p class="text-[11px]" style="color: var(--text-muted);">No matching AD users found.</p>
            {/if}
          </div>
        {/if}
      </div>

      <div class="grid grid-cols-2 gap-2 rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
        <div><span style="color: var(--text-muted);">{t('agents.col.actions')}:</span> <strong class="font-mono">{selectedAgent.action_count.toLocaleString()}</strong></div>
        <div><span style="color: var(--text-muted);">{t('agents.col.consignments')}:</span> <strong class="font-mono">{selectedAgent.consignment_count.toLocaleString()}</strong></div>
        <div><span style="color: var(--text-muted);">{t('agents.col.firstActive')}:</span> <strong>{formatDateTime(selectedAgent.first_action_at)}</strong></div>
        <div><span style="color: var(--text-muted);">{t('agents.col.lastActive')}:</span> <strong>{formatDateTime(selectedAgent.last_action_at)}</strong></div>
      </div>

      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">
          {t('agents.recentActions')} ({loadingActions ? '…' : agentActions.length})
        </h3>
        {#if loadingActions}
          <p style="color: var(--text-muted);">{t('app.loading')}</p>
        {:else if agentActions.length === 0}
          <p style="color: var(--text-muted);">{t('agents.noActions')}</p>
        {:else}
          <ul
            class="divide-y overflow-hidden rounded-lg border"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            {#each formattedAgentActions as { act, fmt }}
              <li
                class="flex items-center justify-between gap-2 px-2.5 py-1.5"
                style="border-color: var(--border-color);"
                title={[
                  fmt.title,
                  fmt.detail,
                  act.company_code ? formatCompany(act.company_code, companyNames) : '',
                  act.destination_country ? formatCountry(act.destination_country) : '',
                  formatDateTime(act.logged_at)
                ]
                  .filter(Boolean)
                  .join(' · ')}
              >
                <span class="flex min-w-0 items-center gap-1.5">
                  <StatusBadge label={fmt.title} tone={fmt.tone} />
                  {#if fmt.detail}
                    <span class="select-text truncate font-mono text-[11px]">{fmt.detail}</span>
                  {/if}
                </span>
                <span class="flex shrink-0 items-center gap-1.5 whitespace-nowrap text-[10px]" style="color: var(--text-muted);">
                  {#if act.consignment_id > 0}
                    <a
                      href={`/consignments/${act.consignment_id}`}
                      onclick={(e) => {
                        if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                          e.preventDefault();
                          onNavigate?.('consignments', String(act.consignment_id));
                        }
                      }}
                      class="select-text font-mono font-bold underline-offset-2 hover:underline"
                      style="color: var(--accent);"
                    >
                      #{act.consignment_number || act.consignment_id}
                    </a>
                    <span>·</span>
                  {/if}
                  <span class="font-mono">{formatDateTime(act.logged_at)}</span>
                </span>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>
