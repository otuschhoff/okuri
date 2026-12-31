<script lang="ts">
  import { apiRequest } from '../api';
  import { t } from '../i18n.svelte';

  export interface CustomerAddressFormValue {
    name: string;
    street: string;
    zip: string;
    city: string;
    country: string;
  }

  interface AddressSuggestion {
    street: string;
    zip: string;
    city: string;
    state?: string;
    country: string;
    label: string;
    local_label?: string;
  }

  interface AddressLookupResponse {
    provider: string;
    suggestions: AddressSuggestion[];
  }

  interface Props {
    initial?: CustomerAddressFormValue;
    submitLabel?: string;
    readOnly?: boolean;
    saving?: boolean;
    error?: string;
    onSave: (val: CustomerAddressFormValue) => void | Promise<void>;
    onCancel: () => void;
  }

  const COUNTRY_OPTIONS: Array<{ code: string; label: string; hint: string }> = [
    { code: 'DE', label: 'Germany (DE)', hint: 'OpenPLZ' },
    { code: 'JP', label: 'Japan (JP)', hint: 'JP Postal + Photon' },
    { code: 'IT', label: 'Italy (IT)', hint: 'Zippopotam + Photon' },
    { code: 'FR', label: 'France (FR)', hint: 'BAN FR' },
    { code: 'GB', label: 'United Kingdom (GB)', hint: 'Postcodes.io + Photon' },
    { code: 'KR', label: 'South Korea (KR)', hint: 'Photon' },
    { code: 'AT', label: 'Austria (AT)', hint: 'OpenPLZ' },
    { code: 'CH', label: 'Switzerland (CH)', hint: 'OpenPLZ' },
    { code: 'LI', label: 'Liechtenstein (LI)', hint: 'OpenPLZ' },
    { code: 'NL', label: 'Netherlands (NL)', hint: 'Photon' },
    { code: 'BE', label: 'Belgium (BE)', hint: 'Photon' },
    { code: 'ES', label: 'Spain (ES)', hint: 'Photon' },
    { code: 'PL', label: 'Poland (PL)', hint: 'Photon' },
    { code: 'CZ', label: 'Czechia (CZ)', hint: 'Photon' },
    { code: 'SE', label: 'Sweden (SE)', hint: 'Photon' },
    { code: 'US', label: 'United States (US)', hint: 'Photon' },
    { code: 'CN', label: 'China (CN)', hint: 'Photon' },
    { code: 'TW', label: 'Taiwan (TW)', hint: 'Photon' },
    { code: 'SG', label: 'Singapore (SG)', hint: 'Photon' },
    { code: 'IN', label: 'India (IN)', hint: 'Photon' }
  ];

  const PROVIDER_LABELS: Record<string, string> = {
    openplz: 'OpenPLZ',
    'jp-postal': 'JP Postal',
    'ban-fr': 'BAN FR',
    'postcodes.io': 'Postcodes.io',
    zippopotam: 'Zippopotam',
    photon: 'Photon OSM'
  };

  let {
    initial,
    submitLabel = t('common.save'),
    readOnly = false,
    saving = false,
    error = '',
    onSave,
    onCancel
  }: Props = $props();

  let name = $state('');
  let country = $state('DE');
  let zip = $state('');
  let city = $state('');
  let street = $state('');

  let suggestions = $state<AddressSuggestion[]>([]);
  let provider = $state('');
  let lookingUp = $state(false);
  let activeField = $state<'zip' | 'street' | null>(null);
  let activeIdx = $state(0);

  let lookupTimer: ReturnType<typeof setTimeout> | null = null;
  let lookupSeq = 0;

  $effect(() => {
    name = initial?.name ?? '';
    country = (initial?.country || 'DE').toUpperCase();
    zip = initial?.zip ?? '';
    city = initial?.city ?? '';
    street = initial?.street ?? '';
    suggestions = [];
    provider = '';
    activeField = null;
  });

  function scheduleLookup(field: 'zip' | 'street'): void {
    activeField = field;
    if (lookupTimer) clearTimeout(lookupTimer);

    const trimmedZip = zip.trim();
    const trimmedStreet = street.trim();
    const minLen = field === 'zip' ? 3 : 2;
    const target = field === 'zip' ? trimmedZip : trimmedStreet;
    if (target.length < minLen) {
      suggestions = [];
      provider = '';
      lookingUp = false;
      return;
    }

    const seq = ++lookupSeq;
    lookingUp = true;
    lookupTimer = setTimeout(() => {
      void runLookup(seq, field, trimmedZip, trimmedStreet);
    }, 220);
  }

  async function runLookup(
    seq: number,
    field: 'zip' | 'street',
    postalCode: string,
    streetQuery: string
  ): Promise<void> {
    const qs = new URLSearchParams();
    if (country.trim()) qs.set('country', country.trim().toUpperCase());
    if (postalCode) qs.set('postal_code', postalCode);
    if (field === 'street' && streetQuery) qs.set('street', streetQuery);

    try {
      const resp = await apiRequest<AddressLookupResponse>(`/api/address/lookup?${qs.toString()}`);
      if (seq !== lookupSeq) return;
      suggestions = resp?.suggestions ?? [];
      provider = resp?.provider ?? '';
      activeIdx = 0;
    } catch {
      if (seq !== lookupSeq) return;
      suggestions = [];
      provider = '';
    } finally {
      if (seq === lookupSeq) lookingUp = false;
    }
  }

  function applySuggestion(s: AddressSuggestion): void {
    if (s.street) street = s.street;
    if (s.zip) zip = s.zip;
    if (s.city) city = s.city;
    if (s.country) country = s.country.toUpperCase();
    suggestions = [];
    activeField = null;
  }

  function handleLookupKeydown(e: KeyboardEvent): void {
    if (suggestions.length === 0) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      activeIdx = (activeIdx + 1) % suggestions.length;
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      activeIdx = (activeIdx - 1 + suggestions.length) % suggestions.length;
    } else if (e.key === 'Enter' && activeIdx >= 0 && activeIdx < suggestions.length) {
      e.preventDefault();
      applySuggestion(suggestions[activeIdx]);
    } else if (e.key === 'Escape') {
      suggestions = [];
      activeField = null;
    }
  }

  function handleSubmit(e: SubmitEvent): void {
    e.preventDefault();
    if (readOnly || saving || !name.trim()) return;
    void onSave({
      name: name.trim(),
      street: street.trim(),
      zip: zip.trim(),
      city: city.trim(),
      country: country.trim().toUpperCase()
    });
  }

  const providerHint = $derived(
    COUNTRY_OPTIONS.find((c) => c.code === country.toUpperCase())?.hint ?? 'Photon'
  );
</script>

<form onsubmit={handleSubmit} class="space-y-3 text-xs">
  {#if error}
    <div class="rounded-md px-3 py-2" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  {#if readOnly}
    <div class="rounded-md border px-3 py-2" style="border-color: var(--status-warn-fg); background: var(--status-warn-bg); color: var(--status-warn-fg);">
      {t('customers.readOnlyHint')}
    </div>
  {/if}

  <div>
    <label for="addr-name" class="mb-1 block font-semibold">{t('customers.col.company')} *</label>
    <input
      id="addr-name"
      type="text"
      required
      bind:value={name}
      placeholder="e.g. Acme GmbH"
      class="w-full"
    />
  </div>

  <div>
    <div class="mb-1 flex items-center justify-between">
      <label for="addr-country" class="font-semibold">{t('customers.col.country')}</label>
      <span class="rounded px-1.5 py-0.5 text-[10px] font-medium" style="background: var(--bg-card); color: var(--text-muted);">
        {t('customers.lookupVia')}: {providerHint}
      </span>
    </div>
    <select
      id="addr-country"
      bind:value={country}
      onchange={() => {
        suggestions = [];
        provider = '';
        if (zip.trim().length >= 3) scheduleLookup('zip');
      }}
      class="w-full"
    >
      {#each COUNTRY_OPTIONS as opt}
        <option value={opt.code}>{opt.label}</option>
      {/each}
      {#if country && !COUNTRY_OPTIONS.some((o) => o.code === country)}
        <option value={country}>{country}</option>
      {/if}
    </select>
  </div>

  <div class="grid grid-cols-3 gap-2">
    <div class="relative col-span-1">
      <label for="addr-zip" class="mb-1 block font-semibold">{t('customers.col.zip')}</label>
      <input
        id="addr-zip"
        type="text"
        bind:value={zip}
        oninput={() => scheduleLookup('zip')}
        onkeydown={handleLookupKeydown}
        placeholder={country === 'JP' ? '222-0033' : country === 'GB' ? 'SW1A 1AA' : '63225'}
        autocomplete="off"
        class="w-full font-mono"
      />
    </div>
    <div class="col-span-2">
      <label for="addr-city" class="mb-1 block font-semibold">{t('customers.col.city')}</label>
      <input
        id="addr-city"
        type="text"
        bind:value={city}
        placeholder={country === 'JP' ? 'Kouhoku-ku, Yokohama-shi' : 'Langen'}
        class="w-full"
      />
    </div>
  </div>

  <div class="relative">
    <div class="mb-1 flex items-center justify-between">
      <label for="addr-street" class="font-semibold">{t('customers.col.street')}</label>
      {#if lookingUp}
        <span class="text-[10px]" style="color: var(--text-muted);">{t('customers.lookingUp')}</span>
      {:else if provider && suggestions.length > 0}
        <span class="rounded px-1.5 py-0.5 text-[10px] font-semibold" style="background: var(--bg-card); color: var(--accent);">
          {PROVIDER_LABELS[provider] ?? provider}
        </span>
      {/if}
    </div>
    <input
      id="addr-street"
      type="text"
      bind:value={street}
      oninput={() => scheduleLookup('street')}
      onkeydown={handleLookupKeydown}
      placeholder={t('customers.streetPlaceholder')}
      autocomplete="off"
      class="w-full"
    />

    {#if suggestions.length > 0 && activeField !== null}
      <ul
        role="listbox"
        class="mt-1 max-h-56 overflow-y-auto rounded-md border shadow-md"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        {#each suggestions as s, idx}
          <li role="option" aria-selected={idx === activeIdx}>
            <button
              type="button"
              onclick={() => applySuggestion(s)}
              onmouseenter={() => (activeIdx = idx)}
              class="flex w-full flex-col items-start px-3 py-2 text-left transition-colors"
              style={idx === activeIdx ? 'background: var(--bg-hover);' : ''}
            >
              <span class="font-medium">{s.label}</span>
              {#if s.local_label}
                <span class="text-[11px]" style="color: var(--text-muted);">{s.local_label}</span>
              {/if}
            </button>
          </li>
        {/each}
      </ul>
    {/if}
  </div>

  <div class="flex items-center justify-end gap-2 pt-2">
    <button
      type="button"
      onclick={onCancel}
      class="rounded-md border px-3 py-1.5 text-xs font-semibold"
      style="border-color: var(--border-color); background: var(--bg-card);"
    >
      {t('common.cancel')}
    </button>
    <button
      type="submit"
      disabled={readOnly || saving || !name.trim()}
      class="rounded-md px-3 py-1.5 text-xs font-semibold text-white disabled:opacity-50"
      style="background: var(--accent);"
    >
      {saving ? '…' : submitLabel}
    </button>
  </div>
</form>
