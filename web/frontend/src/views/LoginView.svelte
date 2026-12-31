<script lang="ts">
  import OkuriLogo from '../lib/components/OkuriLogo.svelte';
  import type { ThemePreference } from '../lib/theme.svelte';

  interface Props {
    themePref: ThemePreference;
    onToggleTheme: () => void;
    errorMessage?: string;
  }

  let { themePref, onToggleTheme, errorMessage = '' }: Props = $props();
</script>

<main class="flex min-h-screen items-center justify-center p-6" style="background: var(--bg-canvas);">
  <div
    class="w-full max-w-md rounded-2xl border p-8 shadow-xl"
    style="background: var(--bg-main); border-color: var(--border-color);"
  >
    <div class="mb-6 flex items-center justify-between">
      <div class="flex items-center gap-3.5">
        <OkuriLogo size={56} />
        <div>
          <h1 class="text-2xl font-bold tracking-tight">okuri</h1>
          <p class="text-xs" style="color: var(--text-muted);">送り · Dispatch, Packing &amp; Carrier Bridge</p>
        </div>
      </div>
      <button
        type="button"
        onclick={onToggleTheme}
        class="rounded-md border px-2.5 py-1 text-xs font-medium"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        Theme: {themePref}
      </button>
    </div>

    {#if errorMessage}
      <div
        class="mb-4 rounded-lg px-3 py-2 text-xs font-medium"
        style="background: var(--status-err-bg); color: var(--status-err-fg);"
      >
        {errorMessage}
      </div>
    {/if}

    <p class="mb-5 text-sm" style="color: var(--text-muted);">
      Sign in with your organization identity provider. Local passwords are disabled by policy.
    </p>

    <div class="space-y-3">
      <a
        href="/auth/login"
        class="block w-full rounded-lg px-4 py-2.5 text-center text-sm font-semibold text-white"
        style="background: var(--accent-strong);"
      >
        Sign in with Entra ID (OIDC)
      </a>
      <a
        href="/auth/negotiate"
        class="block w-full rounded-lg border px-4 py-2.5 text-center text-sm font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card); color: var(--text-main);"
      >
        Sign in with Kerberos (SPNEGO)
      </a>
    </div>
  </div>
</main>
