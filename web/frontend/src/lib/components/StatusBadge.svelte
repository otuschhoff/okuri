<script lang="ts">
  interface Props {
    label: string;
    tone?: 'ok' | 'warn' | 'err' | 'neutral';
  }

  let { label, tone = 'neutral' }: Props = $props();

  const styleMap: Record<NonNullable<Props['tone']>, string> = {
    ok: 'background: var(--status-ok-bg); color: var(--status-ok-fg);',
    warn: 'background: var(--status-warn-bg); color: var(--status-warn-fg);',
    err: 'background: var(--status-err-bg); color: var(--status-err-fg);',
    neutral: 'background: var(--bg-hover); color: var(--text-main);'
  };
</script>

<span
  class="inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-semibold tracking-wide"
  style={styleMap[tone]}
>
  {label}
</span>
