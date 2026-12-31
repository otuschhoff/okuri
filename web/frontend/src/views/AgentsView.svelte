<script lang="ts">
  import { onMount } from 'svelte';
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
      { key: 'actions', header: t('agents.col.actions'), align: 'right', kind: 'number' },
      { key: 'consignments', header: t('agents.col.consignments'), align: 'right', kind: 'number' },
      { key: 'first_action', header: t('agents.col.firstActive'), align: 'left', kind: 'date' },
      { key: 'last_action', header: t('agents.col.lastActive'), align: 'left', kind: 'date' }
    ],
    rows: agents.map((a) => [
      a.username,
      String(a.action_count),
      String(a.consignment_count),
      formatDateTime(a.first_action_at),
      formatDateTime(a.last_action_at)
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
  </div>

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
          <ul class="space-y-2">
            {#each agentActions as act}
              <li class="rounded-md border p-2.5" style="border-color: var(--border-color); background: var(--bg-card);">
                <div class="flex items-start justify-between gap-2">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <StatusBadge
                      label={formatAuditAction(act.action_type, act.info).title}
                      tone={formatAuditAction(act.action_type, act.info).tone}
                    />
                    {#if formatAuditAction(act.action_type, act.info).detail}
                      <span class="font-mono text-[11px] font-semibold">
                        {formatAuditAction(act.action_type, act.info).detail}
                      </span>
                    {/if}
                  </div>
                  {#if act.consignment_id > 0}
                    <a
                      href={`/consignments/${act.consignment_id}`}
                      onclick={(e) => {
                        if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                          e.preventDefault();
                          onNavigate?.('consignments', String(act.consignment_id));
                        }
                      }}
                      class="shrink-0 select-text font-mono text-[11px] font-bold underline-offset-2 hover:underline"
                      style="color: var(--accent);"
                    >
                      #{act.consignment_number || act.consignment_id}
                    </a>
                  {/if}
                </div>
                <div class="mt-1 flex flex-wrap items-center gap-2 text-[11px]" style="color: var(--text-muted);">
                  <span>{formatDateTime(act.logged_at)}</span>
                  {#if act.company_code}
                    <span>· {formatCompany(act.company_code, companyNames)}</span>
                  {/if}
                  {#if act.destination_country}
                    <span>· {formatCountry(act.destination_country)}</span>
                  {/if}
                </div>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>
