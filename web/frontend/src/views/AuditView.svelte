<script lang="ts">
  import { onMount } from 'svelte';
  import { apiRequest, type JobStatus } from '../lib/api';
  import StatusBadge from '../lib/components/StatusBadge.svelte';

  let health = $state<Record<string, unknown> | null>(null);
  let ready = $state<Record<string, unknown> | null>(null);
  let jobs = $state<JobStatus[]>([]);
  let error = $state('');

  async function load(): Promise<void> {
    error = '';
    try {
      const [h, r] = await Promise.all([
        apiRequest<Record<string, unknown>>('/healthz'),
        apiRequest<Record<string, unknown>>('/readyz')
      ]);
      health = h;
      ready = r;
      if (Array.isArray(r.jobs)) {
        jobs = r.jobs as JobStatus[];
      }
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to query runtime health';
    }
  }

  onMount(() => {
    void load();
  });
</script>

<div class="space-y-4">
  <div class="flex items-center justify-between">
    <div>
      <h1 class="text-xl font-bold">Audit &amp; Background Jobs</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        Runtime liveness, readiness, SQLite WAL maintenance, and security posture.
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

  <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
    <div class="okuri-surface rounded-xl p-4">
      <h2 class="mb-2 text-sm font-bold">Liveness (/healthz)</h2>
      <pre class="font-mono text-xs">{JSON.stringify(health, null, 2)}</pre>
    </div>
    <div class="okuri-surface rounded-xl p-4">
      <h2 class="mb-2 text-sm font-bold">Readiness (/readyz)</h2>
      <pre class="font-mono text-xs">{JSON.stringify(ready, null, 2)}</pre>
    </div>
  </div>

  {#if jobs.length > 0}
    <div class="okuri-surface rounded-xl p-4">
      <h2 class="mb-3 text-sm font-bold">Scheduled Jobs</h2>
      <ul class="space-y-2 text-xs">
        {#each jobs as job}
          <li class="flex items-center justify-between rounded p-2" style="background: var(--bg-card);">
            <div>
              <span class="font-semibold">{job.name}</span>
              <span class="ml-2" style="color: var(--text-muted);">runs: {job.run_count}</span>
            </div>
            <StatusBadge label={job.last_error ? 'ERROR' : 'OK'} tone={job.last_error ? 'err' : 'ok'} />
          </li>
        {/each}
      </ul>
    </div>
  {/if}
</div>
