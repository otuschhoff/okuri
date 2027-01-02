<script lang="ts">
  import { BookOpen, X } from '@lucide/svelte';
  import { apiRequest } from '../api';
  import { renderSafeMarkdown } from '../markdown';

  interface HelpArticle {
    slug: string;
    title: string;
    summary: string;
    markdown?: string;
  }

  interface Props {
    open: boolean;
    initialSlug?: string;
    onClose: () => void;
  }

  let { open, initialSlug = 'shipping-and-carrier-dispatch', onClose }: Props = $props();

  let articles = $state<HelpArticle[]>([]);
  let activeArticle = $state<HelpArticle | null>(null);
  let loading = $state(false);
  let error = $state('');

  const renderedHTML = $derived(activeArticle?.markdown ? renderSafeMarkdown(activeArticle.markdown) : '');

  async function loadArticles(): Promise<void> {
    loading = true;
    error = '';
    try {
      const list = (await apiRequest<HelpArticle[]>('/api/help')) ?? [];
      articles = list;
      const targetSlug = list.find((a) => a.slug === initialSlug)?.slug ?? list[0]?.slug;
      if (targetSlug) {
        await selectArticle(targetSlug);
      }
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load help documentation';
    } finally {
      loading = false;
    }
  }

  async function selectArticle(slug: string): Promise<void> {
    loading = true;
    error = '';
    try {
      activeArticle = await apiRequest<HelpArticle>(`/api/help/${encodeURIComponent(slug)}`);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load help article';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    if (open && articles.length === 0) {
      void loadArticles();
    }
  });

  $effect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  });
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-[1px]"
    role="dialog"
    aria-modal="true"
    aria-label="okuri User Guide"
    tabindex="-1"
    onclick={(e) => {
      if (e.target === e.currentTarget) onClose();
    }}
    onkeydown={(e) => {
      if (e.key === 'Escape') onClose();
    }}
  >
    <div
      class="flex h-[85vh] w-full max-w-5xl flex-col overflow-hidden rounded-2xl border shadow-2xl"
      style="background: var(--bg-main); border-color: var(--border-color); color: var(--text-main);"
    >
      <div
        class="flex shrink-0 items-center justify-between gap-3 border-b px-5 py-3.5"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        <div class="flex items-center gap-2">
          <BookOpen class="h-4 w-4" style="color: var(--accent);" />
          <h2 class="text-sm font-bold">okuri Help &amp; Operator Guides</h2>
        </div>
        <button
          type="button"
          onclick={onClose}
          class="rounded-md p-1 opacity-75 hover:opacity-100"
          aria-label="Close help"
        >
          <X class="h-4 w-4" />
        </button>
      </div>

      <div class="flex min-h-0 flex-1">
        {#if articles.length > 1}
          <aside class="w-60 shrink-0 overflow-y-auto border-r p-3" style="border-color: var(--border-color); background: var(--bg-card);">
            <div class="mb-2 text-[10px] font-bold uppercase tracking-wider" style="color: var(--text-muted);">
              Guides
            </div>
            <ul class="space-y-1 text-xs">
              {#each articles as art (art.slug)}
                <li>
                  <button
                    type="button"
                    onclick={() => void selectArticle(art.slug)}
                    class="w-full rounded-md px-2.5 py-1.5 text-left font-medium transition-colors"
                    style={activeArticle?.slug === art.slug
                      ? 'background: var(--accent-strong); color: #ffffff;'
                      : 'color: var(--text-main);'}
                  >
                    {art.title}
                  </button>
                </li>
              {/each}
            </ul>
          </aside>
        {/if}

        <div class="min-h-0 flex-1 overflow-y-auto px-6 py-5">
          {#if error}
            <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
              {error}
            </div>
          {:else if loading && !activeArticle}
            <p class="text-xs" style="color: var(--text-muted);">Loading help guide…</p>
          {:else if activeArticle}
            <article class="okuri-help-article text-xs leading-relaxed">
              <!-- eslint-disable-next-line svelte/no-at-html-tags -->
              {@html renderedHTML}
            </article>
          {/if}
        </div>
      </div>
    </div>
  </div>
{/if}

<style>
  .okuri-help-article :global(.okuri-md-h1) {
    font-size: 1.25rem;
    font-weight: 700;
    margin-bottom: 0.75rem;
  }
  .okuri-help-article :global(.okuri-md-h2) {
    font-size: 1rem;
    font-weight: 700;
    margin-top: 1.35rem;
    margin-bottom: 0.5rem;
    padding-bottom: 0.25rem;
    border-bottom: 1px solid var(--border-color);
  }
  .okuri-help-article :global(.okuri-md-h3),
  .okuri-help-article :global(.okuri-md-h4) {
    font-size: 0.85rem;
    font-weight: 700;
    margin-top: 1rem;
    margin-bottom: 0.35rem;
  }
  .okuri-help-article :global(.okuri-md-p) {
    margin-bottom: 0.65rem;
    color: var(--text-main);
  }
  .okuri-help-article :global(.okuri-md-ul),
  .okuri-help-article :global(.okuri-md-ol) {
    margin: 0.4rem 0 0.75rem 1.25rem;
    padding: 0;
  }
  .okuri-help-article :global(.okuri-md-ul) {
    list-style-type: disc;
  }
  .okuri-help-article :global(.okuri-md-ol) {
    list-style-type: decimal;
  }
  .okuri-help-article :global(li) {
    margin-bottom: 0.35rem;
  }
  .okuri-help-article :global(.okuri-md-li-cont) {
    margin-top: 0.25rem;
    color: var(--text-muted);
  }
  .okuri-help-article :global(li > .okuri-md-ul),
  .okuri-help-article :global(li > .okuri-md-ol) {
    margin-top: 0.35rem;
    margin-bottom: 0.35rem;
  }
  .okuri-help-article :global(.okuri-md-flow) {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.45rem;
    margin: 0.75rem 0 1rem;
    padding: 0.75rem;
    border-radius: 0.65rem;
    background: var(--bg-card);
    border: 1px solid var(--border-color);
  }
  .okuri-help-article :global(.okuri-md-flow-node) {
    flex: 1 1 128px;
    min-width: 120px;
    padding: 0.5rem 0.65rem;
    border-radius: 0.5rem;
    background: var(--bg-main);
    border: 1px solid var(--border-color);
  }
  .okuri-help-article :global(.okuri-md-flow-title) {
    font-weight: 700;
    font-size: 0.73rem;
    color: var(--text-main);
  }
  .okuri-help-article :global(.okuri-md-flow-sub) {
    margin-top: 0.15rem;
    font-size: 0.66rem;
    color: var(--text-muted);
  }
  .okuri-help-article :global(.okuri-md-flow-arrow) {
    font-weight: 700;
    color: var(--accent);
    flex-shrink: 0;
  }
  .okuri-help-article :global(.okuri-md-code) {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 0.7rem;
    padding: 0.1rem 0.3rem;
    border-radius: 0.25rem;
    background: var(--bg-card);
    border: 1px solid var(--border-color);
  }
  .okuri-help-article :global(.okuri-md-pre),
  .okuri-help-article :global(.okuri-md-formula) {
    margin: 0.65rem 0;
    padding: 0.75rem;
    border-radius: 0.5rem;
    overflow-x: auto;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 0.7rem;
    background: var(--bg-card);
    border: 1px solid var(--border-color);
  }
  .okuri-help-article :global(.okuri-md-quote) {
    margin: 0.65rem 0;
    padding: 0.5rem 0.75rem;
    border-left: 3px solid var(--accent);
    background: var(--bg-card);
    border-radius: 0 0.375rem 0.375rem 0;
    color: var(--text-muted);
  }
  .okuri-help-article :global(.okuri-md-hr) {
    margin: 1rem 0;
    border: 0;
    border-top: 1px solid var(--border-color);
  }
  .okuri-help-article :global(.okuri-md-table-wrap) {
    overflow-x: auto;
    margin: 0.65rem 0;
    border: 1px solid var(--border-color);
    border-radius: 0.5rem;
  }
  .okuri-help-article :global(.okuri-md-table) {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.72rem;
  }
  .okuri-help-article :global(.okuri-md-table th),
  .okuri-help-article :global(.okuri-md-table td) {
    padding: 0.45rem 0.65rem;
    text-align: left;
    border-bottom: 1px solid var(--border-color);
  }
  .okuri-help-article :global(.okuri-md-table th) {
    background: var(--bg-card);
    font-weight: 700;
    color: var(--text-muted);
  }
</style>
