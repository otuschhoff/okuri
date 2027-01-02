<script lang="ts">
  import { getSenderCountry } from '../companyOrigins.svelte';
  import { resolveDisplayFlag } from '../countryFlag';

  interface Props {
    /** Destination country (ISO2 such as "FR" or formatted string such as "France (FR)"). */
    country?: string;
    /** Optional explicit sender ISO2 country; overrides senderCompany lookup when provided. */
    senderCountry?: string;
    /** Optional sender company code (e.g. "318") resolved via company_origins. */
    senderCompany?: string;
    /** Optional destination postal code for UCC Art. 4 territory exclusions (e.g. Ceuta/Livigno/Heligoland). */
    postalCode?: string;
    /** Pixel width of the flag icon (height scales 3:2). */
    width?: number;
  }

  let { country, senderCountry, senderCompany, postalCode, width = 18 }: Props = $props();

  const resolvedOrigin = $derived(senderCountry?.trim() || getSenderCountry(senderCompany));
  const resolved = $derived(resolveDisplayFlag(country, resolvedOrigin, postalCode));
  const height = $derived(Math.round((width * 2) / 3));

  // 12 EU stars positioned around a circle centered at (12, 8) with radius 4.7.
  const EU_STARS = Array.from({ length: 12 }, (_, i) => {
    const angle = (i * Math.PI * 2) / 12 - Math.PI / 2;
    return {
      cx: +(12 + 4.7 * Math.cos(angle)).toFixed(2),
      cy: +(8 + 4.7 * Math.sin(angle)).toFixed(2)
    };
  });
</script>

{#if resolved}
  <span
    class="inline-flex shrink-0 items-center align-middle"
    title={resolved.tooltip}
    aria-label={resolved.tooltip}
  >
    <svg
      {width}
      {height}
      viewBox="0 0 24 16"
      class="block shrink-0 overflow-hidden rounded-[2px]"
      style="box-shadow: 0 0 0 0.5px rgba(15, 23, 42, 0.22);"
      role="img"
      aria-hidden="true"
    >
      <g>
        {#if resolved.flagCode === 'EU'}
          <rect width="24" height="16" fill="#003399" />
          {#each EU_STARS as st}
            <circle cx={st.cx} cy={st.cy} r="0.82" fill="#FFCC00" />
          {/each}
        {:else if resolved.flagCode === 'DE'}
          <rect width="24" height="5.34" y="0" fill="#18181B" />
          <rect width="24" height="5.34" y="5.33" fill="#DD0000" />
          <rect width="24" height="5.34" y="10.66" fill="#FFCE00" />
        {:else if resolved.flagCode === 'FR'}
          <rect width="8" height="16" x="0" fill="#002395" />
          <rect width="8" height="16" x="8" fill="#FFFFFF" />
          <rect width="8" height="16" x="16" fill="#ED2939" />
        {:else if resolved.flagCode === 'AT'}
          <rect width="24" height="5.34" y="0" fill="#ED2939" />
          <rect width="24" height="5.34" y="5.33" fill="#FFFFFF" />
          <rect width="24" height="5.34" y="10.66" fill="#ED2939" />
        {:else if resolved.flagCode === 'NL'}
          <rect width="24" height="5.34" y="0" fill="#AE1C28" />
          <rect width="24" height="5.34" y="5.33" fill="#FFFFFF" />
          <rect width="24" height="5.34" y="10.66" fill="#21468B" />
        {:else if resolved.flagCode === 'BE'}
          <rect width="8" height="16" x="0" fill="#18181B" />
          <rect width="8" height="16" x="8" fill="#FDDA24" />
          <rect width="8" height="16" x="16" fill="#EF3340" />
        {:else if resolved.flagCode === 'IT'}
          <rect width="8" height="16" x="0" fill="#009246" />
          <rect width="8" height="16" x="8" fill="#FFFFFF" />
          <rect width="8" height="16" x="16" fill="#CE2B37" />
        {:else if resolved.flagCode === 'ES'}
          <rect width="24" height="4" y="0" fill="#AA151B" />
          <rect width="24" height="8" y="4" fill="#F1BF00" />
          <rect width="24" height="4" y="12" fill="#AA151B" />
          <rect width="2.4" height="3.2" x="5.5" y="6.4" rx="0.5" fill="#AA151B" />
        {:else if resolved.flagCode === 'PL'}
          <rect width="24" height="8" y="0" fill="#FFFFFF" />
          <rect width="24" height="8" y="8" fill="#DC143C" />
        {:else if resolved.flagCode === 'CZ'}
          <rect width="24" height="8" y="0" fill="#FFFFFF" />
          <rect width="24" height="8" y="8" fill="#D7141A" />
          <polygon points="0,0 11,8 0,16" fill="#11457E" />
        {:else if resolved.flagCode === 'HU'}
          <rect width="24" height="5.34" y="0" fill="#CD2A3E" />
          <rect width="24" height="5.34" y="5.33" fill="#FFFFFF" />
          <rect width="24" height="5.34" y="10.66" fill="#436F4D" />
        {:else if resolved.flagCode === 'SE'}
          <rect width="24" height="16" fill="#006AA7" />
          <rect width="3.2" height="16" x="7" fill="#FECC00" />
          <rect width="24" height="3.2" y="6.4" fill="#FECC00" />
        {:else if resolved.flagCode === 'DK'}
          <rect width="24" height="16" fill="#C60C30" />
          <rect width="2.6" height="16" x="7" fill="#FFFFFF" />
          <rect width="24" height="2.6" y="6.7" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'FI'}
          <rect width="24" height="16" fill="#FFFFFF" />
          <rect width="3.2" height="16" x="7" fill="#003580" />
          <rect width="24" height="3.2" y="6.4" fill="#003580" />
        {:else if resolved.flagCode === 'IE'}
          <rect width="8" height="16" x="0" fill="#169B62" />
          <rect width="8" height="16" x="8" fill="#FFFFFF" />
          <rect width="8" height="16" x="16" fill="#FF883E" />
        {:else if resolved.flagCode === 'PT'}
          <rect width="9.5" height="16" x="0" fill="#006600" />
          <rect width="14.5" height="16" x="9.5" fill="#FF0000" />
          <circle cx="9.5" cy="8" r="2.6" fill="#FFCC00" />
        {:else if resolved.flagCode === 'RO'}
          <rect width="8" height="16" x="0" fill="#002B7F" />
          <rect width="8" height="16" x="8" fill="#FCD116" />
          <rect width="8" height="16" x="16" fill="#CE1126" />
        {:else if resolved.flagCode === 'BG'}
          <rect width="24" height="5.34" y="0" fill="#FFFFFF" />
          <rect width="24" height="5.34" y="5.33" fill="#00966E" />
          <rect width="24" height="5.34" y="10.66" fill="#D62612" />
        {:else if resolved.flagCode === 'LU'}
          <rect width="24" height="5.34" y="0" fill="#ED2939" />
          <rect width="24" height="5.34" y="5.33" fill="#FFFFFF" />
          <rect width="24" height="5.34" y="10.66" fill="#00A1DE" />
        {:else if resolved.flagCode === 'CH'}
          <rect width="24" height="16" fill="#D52B1E" />
          <rect width="3.2" height="10" x="10.4" y="3" fill="#FFFFFF" />
          <rect width="10" height="3.2" x="7" y="6.4" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'GB'}
          <rect width="24" height="16" fill="#012169" />
          <path d="M0,0 L24,16 M24,0 L0,16" stroke="#FFFFFF" stroke-width="3.2" />
          <path d="M0,0 L24,16 M24,0 L0,16" stroke="#C8102E" stroke-width="1.4" />
          <path d="M12,0 V16 M0,8 H24" stroke="#FFFFFF" stroke-width="4.8" />
          <path d="M12,0 V16 M0,8 H24" stroke="#C8102E" stroke-width="2.6" />
        {:else if resolved.flagCode === 'US'}
          <rect width="24" height="16" fill="#FFFFFF" />
          <rect width="24" height="1.4" y="0" fill="#B22234" />
          <rect width="24" height="1.4" y="2.8" fill="#B22234" />
          <rect width="24" height="1.4" y="5.6" fill="#B22234" />
          <rect width="24" height="1.4" y="8.4" fill="#B22234" />
          <rect width="24" height="1.4" y="11.2" fill="#B22234" />
          <rect width="24" height="1.8" y="14.2" fill="#B22234" />
          <rect width="10.5" height="8.6" x="0" y="0" fill="#3C3B6E" />
          <circle cx="2.2" cy="2" r="0.6" fill="#FFFFFF" />
          <circle cx="5.2" cy="2" r="0.6" fill="#FFFFFF" />
          <circle cx="8.2" cy="2" r="0.6" fill="#FFFFFF" />
          <circle cx="3.7" cy="4.3" r="0.6" fill="#FFFFFF" />
          <circle cx="6.7" cy="4.3" r="0.6" fill="#FFFFFF" />
          <circle cx="2.2" cy="6.6" r="0.6" fill="#FFFFFF" />
          <circle cx="5.2" cy="6.6" r="0.6" fill="#FFFFFF" />
          <circle cx="8.2" cy="6.6" r="0.6" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'JP'}
          <rect width="24" height="16" fill="#FFFFFF" />
          <circle cx="12" cy="8" r="4.5" fill="#BC002D" />
        {:else if resolved.flagCode === 'CN'}
          <rect width="24" height="16" fill="#DE2910" />
          <circle cx="5.2" cy="4.8" r="2.0" fill="#FFDE00" />
          <circle cx="9.2" cy="2.5" r="0.65" fill="#FFDE00" />
          <circle cx="10.4" cy="4.3" r="0.65" fill="#FFDE00" />
          <circle cx="10.2" cy="6.4" r="0.65" fill="#FFDE00" />
          <circle cx="8.8" cy="7.8" r="0.65" fill="#FFDE00" />
        {:else if resolved.flagCode === 'KR'}
          <rect width="24" height="16" fill="#FFFFFF" />
          <path d="M12,4 A4,4 0 0,1 12,12 A2,2 0 0,1 12,8 A2,2 0 0,0 12,4 Z" fill="#CD2E3A" />
          <path d="M12,12 A4,4 0 0,1 12,4 A2,2 0 0,1 12,8 A2,2 0 0,0 12,12 Z" fill="#0047A0" />
          <line x1="3.5" y1="5" x2="6" y2="2.5" stroke="#18181B" stroke-width="1.1" />
          <line x1="18" y1="2.5" x2="20.5" y2="5" stroke="#18181B" stroke-width="1.1" />
          <line x1="3.5" y1="11" x2="6" y2="13.5" stroke="#18181B" stroke-width="1.1" />
          <line x1="18" y1="13.5" x2="20.5" y2="11" stroke="#18181B" stroke-width="1.1" />
        {:else if resolved.flagCode === 'TW'}
          <rect width="24" height="16" fill="#FE0000" />
          <rect width="12" height="8" fill="#000095" />
          <circle cx="6" cy="4" r="2.1" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'SG'}
          <rect width="24" height="8" y="0" fill="#EF3340" />
          <rect width="24" height="8" y="8" fill="#FFFFFF" />
          <circle cx="5.2" cy="4" r="2.4" fill="#FFFFFF" />
          <circle cx="6.2" cy="4" r="2.0" fill="#EF3340" />
          <circle cx="8.6" cy="3.2" r="0.55" fill="#FFFFFF" />
          <circle cx="8.6" cy="4.9" r="0.55" fill="#FFFFFF" />
          <circle cx="10.0" cy="4" r="0.55" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'HK'}
          <rect width="24" height="16" fill="#DE2910" />
          <circle cx="12" cy="8" r="3.4" fill="none" stroke="#FFFFFF" stroke-width="1.3" stroke-dasharray="2.6 1.5" />
          <circle cx="12" cy="8" r="1.1" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'IN'}
          <rect width="24" height="5.34" y="0" fill="#FF9933" />
          <rect width="24" height="5.34" y="5.33" fill="#FFFFFF" />
          <rect width="24" height="5.34" y="10.66" fill="#138808" />
          <circle cx="12" cy="8" r="1.9" fill="none" stroke="#000080" stroke-width="0.9" />
        {:else if resolved.flagCode === 'CA'}
          <rect width="6" height="16" x="0" fill="#D80621" />
          <rect width="12" height="16" x="6" fill="#FFFFFF" />
          <rect width="6" height="16" x="18" fill="#D80621" />
          <polygon points="12,3.5 13.5,6.8 15.8,6.2 14.3,9.2 15.4,10.2 12.6,10.2 12.6,12.5 11.4,12.5 11.4,10.2 8.6,10.2 9.7,9.2 8.2,6.2 10.5,6.8" fill="#D80621" />
        {:else if resolved.flagCode === 'MX'}
          <rect width="8" height="16" x="0" fill="#006847" />
          <rect width="8" height="16" x="8" fill="#FFFFFF" />
          <rect width="8" height="16" x="16" fill="#CE1126" />
          <circle cx="12" cy="8" r="1.6" fill="#8C5A2B" />
        {:else if resolved.flagCode === 'BR'}
          <rect width="24" height="16" fill="#009C3B" />
          <polygon points="12,2.2 21.5,8 12,13.8 2.5,8" fill="#FFDF00" />
          <circle cx="12" cy="8" r="3.1" fill="#002776" />
          <path d="M9.1,7.6 Q12,6.8 14.9,8.4" fill="none" stroke="#FFFFFF" stroke-width="0.7" />
        {:else if resolved.flagCode === 'NO'}
          <rect width="24" height="16" fill="#BA0C2F" />
          <rect width="4.4" height="16" x="6.2" fill="#FFFFFF" />
          <rect width="24" height="4.4" y="5.8" fill="#FFFFFF" />
          <rect width="2.4" height="16" x="7.2" fill="#00205B" />
          <rect width="24" height="2.4" y="6.8" fill="#00205B" />
        {:else if resolved.flagCode === 'IS'}
          <rect width="24" height="16" fill="#02529C" />
          <rect width="4.4" height="16" x="6.2" fill="#FFFFFF" />
          <rect width="24" height="4.4" y="5.8" fill="#FFFFFF" />
          <rect width="2.4" height="16" x="7.2" fill="#DC1E35" />
          <rect width="24" height="2.4" y="6.8" fill="#DC1E35" />
        {:else if resolved.flagCode === 'TR'}
          <rect width="24" height="16" fill="#E30A17" />
          <circle cx="9.6" cy="8" r="3.8" fill="#FFFFFF" />
          <circle cx="10.8" cy="8" r="3.0" fill="#E30A17" />
          <circle cx="14.5" cy="8" r="1.2" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'IL'}
          <rect width="24" height="16" fill="#FFFFFF" />
          <rect width="24" height="2.2" y="1.6" fill="#0038B8" />
          <rect width="24" height="2.2" y="12.2" fill="#0038B8" />
          <polygon points="12,5 14.6,9.5 9.4,9.5" fill="none" stroke="#0038B8" stroke-width="0.9" />
          <polygon points="12,11 14.6,6.5 9.4,6.5" fill="none" stroke="#0038B8" stroke-width="0.9" />
        {:else if resolved.flagCode === 'AU' || resolved.flagCode === 'NZ'}
          <rect width="24" height="16" fill="#012169" />
          <path d="M0,0 L11,7.5 M11,0 L0,7.5" stroke="#FFFFFF" stroke-width="1.4" />
          <path d="M5.5,0 V7.5 M0,3.75 H11" stroke="#FFFFFF" stroke-width="2.2" />
          <path d="M5.5,0 V7.5 M0,3.75 H11" stroke="#C8102E" stroke-width="1.1" />
          <circle cx="18" cy="4.2" r="0.9" fill={resolved.flagCode === 'NZ' ? '#CC142B' : '#FFFFFF'} />
          <circle cx="20.2" cy="7.5" r="0.8" fill={resolved.flagCode === 'NZ' ? '#CC142B' : '#FFFFFF'} />
          <circle cx="18" cy="11.8" r="1.0" fill={resolved.flagCode === 'NZ' ? '#CC142B' : '#FFFFFF'} />
          <circle cx="15.5" cy="7.8" r="0.8" fill={resolved.flagCode === 'NZ' ? '#CC142B' : '#FFFFFF'} />
        {:else if resolved.flagCode === 'AE'}
          <rect width="6" height="16" x="0" fill="#FF0000" />
          <rect width="18" height="5.34" x="6" y="0" fill="#00732F" />
          <rect width="18" height="5.34" x="6" y="5.33" fill="#FFFFFF" />
          <rect width="18" height="5.34" x="6" y="10.66" fill="#18181B" />
        {:else if resolved.flagCode === 'TH'}
          <rect width="24" height="2.7" y="0" fill="#A51931" />
          <rect width="24" height="2.7" y="2.7" fill="#FFFFFF" />
          <rect width="24" height="5.2" y="5.4" fill="#2D2A4A" />
          <rect width="24" height="2.7" y="10.6" fill="#FFFFFF" />
          <rect width="24" height="2.7" y="13.3" fill="#A51931" />
        {:else if resolved.flagCode === 'MY'}
          <rect width="24" height="16" fill="#FFFFFF" />
          <rect width="24" height="1.6" y="0" fill="#CC0001" />
          <rect width="24" height="1.6" y="3.2" fill="#CC0001" />
          <rect width="24" height="1.6" y="6.4" fill="#CC0001" />
          <rect width="24" height="1.6" y="9.6" fill="#CC0001" />
          <rect width="24" height="1.6" y="12.8" fill="#CC0001" />
          <rect width="11.5" height="9" fill="#010066" />
          <circle cx="5.2" cy="4.5" r="2.4" fill="#FFCC00" />
          <circle cx="6.2" cy="4.5" r="2.0" fill="#010066" />
          <circle cx="8.4" cy="4.5" r="1.0" fill="#FFCC00" />
        {:else if resolved.flagCode === 'VN'}
          <rect width="24" height="16" fill="#DA251D" />
          <polygon points="12,3.5 13.3,7.3 17.3,7.3 14.1,9.7 15.3,13.5 12,11.1 8.7,13.5 9.9,9.7 6.7,7.3 10.7,7.3" fill="#FFFF00" />
        {:else if resolved.flagCode === 'ID' || resolved.flagCode === 'MC'}
          <rect width="24" height="8" y="0" fill="#CE1126" />
          <rect width="24" height="8" y="8" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'UA'}
          <rect width="24" height="8" y="0" fill="#0057B7" />
          <rect width="24" height="8" y="8" fill="#FFD700" />
        {:else if resolved.flagCode === 'ZA'}
          <rect width="24" height="8" y="0" fill="#E03C31" />
          <rect width="24" height="8" y="8" fill="#001489" />
          <polygon points="0,0 10,8 0,16" fill="#18181B" />
          <path d="M0,1.5 L9.5,8 L0,14.5 M9.5,8 H24" fill="none" stroke="#FFFFFF" stroke-width="4.2" />
          <path d="M0,1.5 L9.5,8 L0,14.5 M9.5,8 H24" fill="none" stroke="#007749" stroke-width="2.6" />
        {:else if resolved.flagCode === 'FO'}
          <rect width="24" height="16" fill="#FFFFFF" />
          <rect width="4.2" height="16" x="6.3" fill="#005EB8" />
          <rect width="24" height="4.2" y="5.9" fill="#005EB8" />
          <rect width="2.2" height="16" x="7.3" fill="#EF3340" />
          <rect width="24" height="2.2" y="6.9" fill="#EF3340" />
        {:else if resolved.flagCode === 'GL'}
          <rect width="24" height="8" y="0" fill="#FFFFFF" />
          <rect width="24" height="8" y="8" fill="#C8102E" />
          <path d="M5,8 A4.2,4.2 0 0,1 13.4,8 Z" fill="#C8102E" />
          <path d="M5,8 A4.2,4.2 0 0,0 13.4,8 Z" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'LI'}
          <rect width="24" height="8" y="0" fill="#002B7F" />
          <rect width="24" height="8" y="8" fill="#CE1126" />
          <circle cx="5.5" cy="4.3" r="1.5" fill="#FFD83D" />
        {:else if resolved.flagCode === 'MA'}
          <rect width="24" height="16" fill="#C1272D" />
          <circle cx="12" cy="8" r="2.8" fill="none" stroke="#006233" stroke-width="1.1" />
        {:else if resolved.flagCode === 'TN'}
          <rect width="24" height="16" fill="#E70013" />
          <circle cx="12" cy="8" r="4.2" fill="#FFFFFF" />
          <circle cx="11.6" cy="8" r="2.4" fill="#E70013" />
          <circle cx="12.5" cy="8" r="1.9" fill="#FFFFFF" />
          <circle cx="13.4" cy="8" r="0.8" fill="#E70013" />
        {:else if resolved.flagCode === 'AR'}
          <rect width="24" height="5.34" y="0" fill="#74ACDF" />
          <rect width="24" height="5.34" y="5.33" fill="#FFFFFF" />
          <rect width="24" height="5.34" y="10.66" fill="#74ACDF" />
          <circle cx="12" cy="8" r="1.6" fill="#F6B40E" />
        {:else if resolved.flagCode === 'CL'}
          <rect width="24" height="8" y="0" fill="#FFFFFF" />
          <rect width="24" height="8" y="8" fill="#D52B1E" />
          <rect width="8" height="8" x="0" y="0" fill="#0039A6" />
          <circle cx="4" cy="4" r="1.4" fill="#FFFFFF" />
        {:else if resolved.flagCode === 'PH'}
          <rect width="24" height="8" y="0" fill="#0038A8" />
          <rect width="24" height="8" y="8" fill="#CE1126" />
          <polygon points="0,0 10.5,8 0,16" fill="#FFFFFF" />
          <circle cx="3.8" cy="8" r="1.7" fill="#FCD116" />
        {:else}
          <rect width="24" height="16" fill="#475569" />
          <text
            x="12"
            y="11.2"
            text-anchor="middle"
            font-size="8.5"
            font-weight="700"
            font-family="ui-monospace, SFMono-Regular, Menlo, monospace"
            fill="#F8FAFC"
          >{resolved.flagCode}</text>
        {/if}
      </g>
    </svg>
  </span>
{/if}
