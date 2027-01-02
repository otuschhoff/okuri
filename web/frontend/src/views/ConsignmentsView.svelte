<script lang="ts">
  import { onMount } from 'svelte';
  import { FileText, ExternalLink, MapPin, Building2, RefreshCw, Plus, X } from '@lucide/svelte';
  import { apiRequest, apiRequestWithMeta, type Consignment, type ConsignmentLog } from '../lib/api';
  import { computeBarPct, parseCellMagnitude } from '../lib/bars';
  import { computeDecimalColumnLayout } from '../lib/decimalAlign';
  import { extractCountryCode } from '../lib/countryFlag';
  import { extractCompanyCode, shouldAutoHydrate } from '../lib/tableSort';
  import CountryFlag from '../lib/components/CountryFlag.svelte';
  import DecimalNumber from '../lib/components/DecimalNumber.svelte';
  import { formatAuditAction, formatCompany, formatCountry, formatDate, formatDateTime, formatMoney, formatNumber, formatState, formatUnit, googleMapsUrl, osmMapUrl, stateTone, stripDateTimePrefix } from '../lib/labels';
  import { t } from '../lib/i18n.svelte';
  import { appendVisibilityParam, getIncludeHidden, withVisibilityQuery } from '../lib/visibility.svelte';
  import { matchesColumnFilter, type ColumnFilterState } from '../lib/filter';
  import type { NavTab } from '../lib/components/Sidebar.svelte';
  import MultiFilterPicker from '../lib/components/MultiFilterPicker.svelte';
  import DetailPane from '../lib/components/DetailPane.svelte';
  import StatusBadge from '../lib/components/StatusBadge.svelte';
  import CarrierBadge from '../lib/components/CarrierBadge.svelte';
  import FileTypeIcon from '../lib/components/FileTypeIcon.svelte';
  import IncotermBadge from '../lib/components/IncotermBadge.svelte';
  import PackingTree from '../lib/components/PackingTree.svelte';
  import ShipmentDispatchPanel from '../lib/components/ShipmentDispatchPanel.svelte';
  import ColumnFilterPopover, { type DistinctOption } from '../lib/components/ColumnFilterPopover.svelte';
  import { countHandlingUnits, totalGrossWeightKg, type PackingNode, type PackingSummary, type PackingTypeSummary } from '../lib/packing';

  interface Props {
    isAdmin?: boolean;
    readOnly?: boolean;
    selectedId?: string;
    onSelectId?: (id?: string) => void;
    onNavigate?: (tab: NavTab, objectId?: string) => void;
  }

  let { isAdmin = false, readOnly = false, selectedId, onSelectId, onNavigate }: Props = $props();

  interface LinkedCustomer {
    id?: number;
    name: string;
    street: string;
    zip: string;
    city: string;
    country: string;
    record_count: number;
  }

  interface ConsignmentDocument {
    id: number;
    guid: string;
    company: string;
    document_type: string;
    doc_number: string;
    doc_date?: string;
    order_number?: string;
    customer_order_nr?: string;
    delivery_note_number?: string;
    invoice_number?: string;
    reference_number?: string;
    incoterm?: string;
    currency?: string;
    total_sum?: string;
    gross_weight?: string;
    forwarder?: string;
    forwarder_name?: string;
    sales_executive?: string;
    printed?: boolean;
  }

  interface StoredFile {
    id: number;
    file_name: string;
    category?: string;
    size_bytes: number;
    created_at?: string;
  }

  const DOC_TYPE_LABELS: Record<string, string> = {
    LS: 'Delivery Note',
    RE: 'Commercial Invoice',
    RF: 'Proforma Invoice',
    LL: 'Packing List',
    KS: 'Consignment Sheet',
    AB: 'Order Confirmation',
    LF: 'Delivery Note',
    LR: 'Return Delivery',
    ZLF: 'Customs Delivery'
  };

  function docTypeLabel(code: string | undefined): string {
    const c = (code ?? '').trim().toUpperCase();
    return DOC_TYPE_LABELS[c] ? `${DOC_TYPE_LABELS[c]} (${c})` : (c || 'Document');
  }

  function docPdfPath(consignmentId: number, docType: string | undefined): string {
    const c = (docType ?? '').trim().toUpperCase();
    if (c === 'RE' || c === 'RF') return `/api/consignments/${consignmentId}/pdf/commercial_invoice`;
    if (c === 'LL') return `/api/consignments/${consignmentId}/pdf/packing_list`;
    if (c === 'KS') return `/api/consignments/${consignmentId}/pdf/consignment_manifest`;
    return `/api/consignments/${consignmentId}/pdf/delivery_note`;
  }

  function transitionButtonStyle(code: string, isCurrent: boolean): string {
    const opacity = isCurrent ? 'opacity: 0.45;' : '';
    switch (code) {
      case 'R':
        return `${opacity} background: var(--status-warn-bg); color: var(--status-warn-fg); border-color: var(--status-warn-fg);`;
      case 'S':
      case 'D':
        return `${opacity} background: var(--status-ok-bg); color: var(--status-ok-fg); border-color: var(--status-ok-fg);`;
      case 'C':
        return `${opacity} background: var(--bg-card); color: var(--accent); border-color: var(--accent);`;
      case 'X':
        return `${opacity} background: var(--status-err-bg); color: var(--status-err-fg); border-color: var(--status-err-fg);`;
      default:
        return `${opacity} background: var(--bg-card); color: var(--text-main); border-color: var(--border-color);`;
    }
  }

  function hasNonZeroNumber(raw: string | undefined): boolean {
    const n = Number.parseFloat((raw ?? '').trim());
    return Number.isFinite(n) && n !== 0;
  }

  function formatBytes(bytes: number): string {
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${formatNumber(bytes / 1024, 1)} KB`;
    return `${formatNumber(bytes / (1024 * 1024), 1)} MB`;
  }

  interface DocumentItem {
    id: number;
    item_number?: string;
    part: string;
    description1?: string;
    description2?: string;
    quantity?: string;
    quantity_unit?: string;
  }

  type ColKey = 'number' | 'date' | 'recipient' | 'company' | 'dest' | 'state' | 'docs';

  const ALL_COLS: { key: ColKey; label: string }[] = [
    { key: 'number', label: 'Number' },
    { key: 'date', label: 'Date' },
    { key: 'recipient', label: 'Recipient' },
    { key: 'company', label: 'Sender' },
    { key: 'dest', label: 'Destination' },
    { key: 'state', label: 'Status' },
    { key: 'docs', label: 'Docs' }
  ];

  const PREFS_KEY = 'okuri_consignments_cols_v2';
  const PAGE_SIZE = 100;
  const ROW_HEIGHT = 36;
  const OVERSCAN = 12;

  interface FacetBucket {
    code: string;
    name?: string;
    count: number;
  }

  interface ConsignmentFacets {
    companies: FacetBucket[];
    countries: FacetBucket[];
    states: FacetBucket[];
  }

  let items = $state<Consignment[]>([]);
  let totalConsignments = $state<number | undefined>(undefined);
  let matchedConsignments = $state<number | undefined>(undefined);
  let companyNames = $state<Record<string, string>>({});
  let facets = $state<ConsignmentFacets | null>(null);
  let selectedStates = $state<string[]>([]);
  let dateFrom = $state('');
  let dateTo = $state('');
  let search = $state('');
  let colFilters = $state<Record<string, ColumnFilterState>>({});
  let sortKey = $state<ColKey>('date');
  let sortDir = $state<'asc' | 'desc'>('desc');
  let colOrder = $state<ColKey[]>(ALL_COLS.map((c) => c.key));
  let hiddenCols = $state<ColKey[]>(['company']);
  let showColMenu = $state(false);
  let dragKey = $state<ColKey | ''>('');
  let loading = $state(false);
  let loadingMore = $state(false);
  let hasMore = $state(true);
  let nextOffset = $state(0);
  let scrollTop = $state(0);
  let viewportHeight = $state(520);
  let scrollEl = $state<HTMLDivElement | null>(null);
  let sentinelEl = $state<HTMLDivElement | null>(null);
  let scrollRAF = 0;
  let error = $state('');

  let company = $state('318');
  let consignmentNumber = $state(1001);
  let destCountry = $state('DE');

  let activeConsignment = $state<Consignment | null>(null);
  let activeCustomer = $state<LinkedCustomer | null>(null);
  let activeLogs = $state<ConsignmentLog[]>([]);
  let activeDocs = $state<ConsignmentDocument[]>([]);
  interface VoucherBlob {
    id: number;
    sha256: string;
    entity_type: string;
    entity_id: string;
    doc_type: string;
    file_name: string;
    display_name?: string;
    doc_label?: string;
    carrier?: string;
    event_time?: string;
    size_bytes: number;
    created_at: string;
  }

  interface CarrierInfo {
    carrier?: string;
    service?: string;
    tracking_ids?: string[];
    carrier_order?: string;
    gross_weight_kg?: number;
    freight_cost?: string;
    freight_currency?: string;
  }

  interface TrackingEventRow {
    id: number;
    tracking_id: string;
    carrier: string;
    event_time: string;
    status_code: string;
    description: string;
    location: string;
  }

  type TimelineEntry =
    | {
        kind: 'audit';
        sortMs: number;
        log: ConsignmentLog;
        act: ReturnType<typeof formatAuditAction>;
      }
    | {
        kind: 'carrier';
        sortMs: number;
        ev: TrackingEventRow;
      };

  let activeFiles = $state<StoredFile[]>([]);
  let activeWormBlobs = $state<VoucherBlob[]>([]);
  let activeGeneratedPDFs = $state<Record<string, VoucherBlob>>({});
  let regeneratingDocType = $state<string>('');
  let activeCarrierInfo = $state<CarrierInfo | null>(null);
  let activeItems = $state<DocumentItem[]>([]);
  let activePacking = $state<PackingNode[]>([]);
  let activePackingCount = $state(0);
  const activePackingTotalKg = $derived(totalGrossWeightKg(activePacking));
  const activeItemsQtyLayout = $derived(
    computeDecimalColumnLayout(
      activeItems.map(
        (it) => `${formatNumber(it.quantity) || '—'}${formatUnit(it.quantity_unit) ? ` ${formatUnit(it.quantity_unit)}` : ''}`
      )
    )
  );

  const activeItemsMaxQty = $derived.by(() => {
    let maxQty = 0;
    let positiveCount = 0;
    for (const it of activeItems) {
      const mag = parseCellMagnitude(it.quantity);
      if (mag !== null && mag > 0) {
        positiveCount++;
        if (mag > maxQty) maxQty = mag;
      }
    }
    return positiveCount >= 2 ? maxQty : 0;
  });

  // Bench-friendly packing editor & New Shipment modal state
  let newShipmentOpen = $state(false);
  let creatingShipment = $state(false);
  let addBoxOpen = $state(false);
  let addingBox = $state(false);
  let boxError = $state('');
  let packingCatalog = $state<PackingTypeSummary[]>([]);
  let boxType = $state('Karton');
  let boxLabel = $state('');
  let boxGrossKg = $state('1.0');
  let boxTareKg = $state('0.15');
  let boxLengthMM = $state('380');
  let boxWidthMM = $state('310');
  let boxHeightMM = $state('195');
  let ratesRefreshNonce = $state(0);

  async function ensurePackingCatalog(): Promise<void> {
    if (packingCatalog.length > 0) return;
    try {
      const resp = await apiRequest<PackingSummary>(withVisibilityQuery('/api/packing/summary'));
      packingCatalog = resp?.types ?? [];
    } catch {
      // Catalog defaults remain usable offline.
    }
  }

  function openAddBoxEditor(): void {
    addBoxOpen = !addBoxOpen;
    boxError = '';
    if (addBoxOpen) {
      void ensurePackingCatalog();
      const nextNum = activePackingCount + 1;
      boxLabel = `${boxType} ${nextNum}`;
    }
  }

  function applyCatalogPreset(pkgType: string): void {
    boxType = pkgType;
    const nextNum = activePackingCount + 1;
    boxLabel = `${pkgType} ${nextNum}`;
    const preset = packingCatalog.find((p) => p.package_type === pkgType);
    if (preset) {
      if (preset.avg_length_mm > 0) boxLengthMM = String(Math.round(preset.avg_length_mm));
      if (preset.avg_width_mm > 0) boxWidthMM = String(Math.round(preset.avg_width_mm));
      if (preset.avg_height_mm > 0) boxHeightMM = String(Math.round(preset.avg_height_mm));
      if (preset.avg_gross_weight_kg > 0) boxGrossKg = String(preset.avg_gross_weight_kg);
    }
  }

  async function submitNewBox(): Promise<void> {
    if (!activeConsignment || readOnly || addingBox) return;
    addingBox = true;
    boxError = '';
    try {
      await apiRequest('/api/packing', {
        method: 'POST',
        body: JSON.stringify({
          company: activeConsignment.company,
          owner_guid: activeConsignment.guid,
          level: 0,
          packing_code: boxType.trim() || 'Karton',
          numeration: activePackingCount + 1,
          is_part: false,
          count: 1,
          gross_weight: boxGrossKg.trim() || '0',
          tare: boxTareKg.trim() || '0',
          length: boxLengthMM.trim() || '0',
          width: boxWidthMM.trim() || '0',
          height: boxHeightMM.trim() || '0',
          description: boxLabel.trim() || `${boxType.trim() || 'Karton'} ${activePackingCount + 1}`
        })
      });
      addBoxOpen = false;
      ratesRefreshNonce++;
      await inspect(activeConsignment, false);
    } catch (e) {
      boxError = e instanceof Error ? e.message : 'Failed to add handling unit';
    } finally {
      addingBox = false;
    }
  }

  const SELF_PRODUCED_PDFS: { key: string; label: string; subtitle?: string }[] = [
    { key: 'commercial_invoice', label: 'Commercial Invoice.pdf', subtitle: 'ZUGFeRD PDF/A-3' },
    { key: 'delivery_note', label: 'Delivery Note.pdf' },
    { key: 'packing_list', label: 'Packing List.pdf' },
    { key: 'consignment_manifest', label: 'Shipment Manifest.pdf' }
  ];

  const hasCarrierBox = $derived(
    Boolean(
      activeCarrierInfo &&
        (activeCarrierInfo.carrier ||
          activeCarrierInfo.service ||
          (activeCarrierInfo.tracking_ids?.length ?? 0) > 0 ||
          activeCarrierInfo.carrier_order ||
          (activeCarrierInfo.gross_weight_kg ?? 0) > 0 ||
          activeCarrierInfo.freight_cost)
    )
  );

  const isShipmentFinalized = $derived.by(() => {
    const st = activeConsignment ? displayState(activeConsignment).trim().toUpperCase() : '';
    return st === 'D' || st === 'E' || st === 'V' || st === 'S' || st === 'C';
  });

  interface UnifiedDocRow {
    key: string;
    name: string;
    href: string;
    sourceLabel: string;
    sourceTone: 'ok' | 'warn' | 'neutral' | 'carrier';
    sizeText: string;
    timeText: string;
    tooltip: string;
    regenerableDocType?: string;
  }

  const unifiedDocuments = $derived.by<UnifiedDocRow[]>(() => {
    if (!activeConsignment) return [];
    const cid = activeConsignment.id;
    const rows: UnifiedDocRow[] = [];

    const legacyInvoice = activeFiles.find((f) => f.category?.trim().toLowerCase() === 'invoicedoc');

    // 1. Self-produced okuri PDFs (preserving legacy invoices verbatim; ZUGFeRD PDF/A-3 only for new invoices)
    for (const def of SELF_PRODUCED_PDFS) {
      if (def.key === 'commercial_invoice' && legacyInvoice) {
        rows.push({
          key: `legacy-invoice-${legacyInvoice.id}`,
          name: legacyInvoice.file_name || def.label,
          href: `/api/consignments/${cid}/pdf/commercial_invoice`,
          sourceLabel: 'Legacy Archive · Immutable',
          sourceTone: 'ok',
          sizeText: formatBytes(legacyInvoice.size_bytes),
          timeText: legacyInvoice.created_at ? formatDateTime(legacyInvoice.created_at) : '—',
          tooltip: `Preserved original legacy invoice (${legacyInvoice.file_name}) — served verbatim and immutable under GoBD`
        });
        continue;
      }
      const stored = activeGeneratedPDFs[def.key];
      if (stored) {
        rows.push({
          key: `gen-${def.key}`,
          name: def.label,
          href: `/api/consignments/${cid}/pdf/${def.key}`,
          sourceLabel: def.subtitle ? `okuri · ${def.subtitle} · Stored` : 'okuri · Stored',
          sourceTone: 'ok',
          sizeText: formatBytes(stored.size_bytes),
          timeText: formatDateTime(stored.created_at),
          tooltip: `Stored PDF${def.subtitle ? ` (${def.subtitle})` : ''} · ${stored.file_name} · sha256:${stored.sha256}`,
          regenerableDocType: def.key
        });
      } else {
        rows.push({
          key: `gen-${def.key}`,
          name: def.label,
          href: `/api/consignments/${cid}/pdf/${def.key}`,
          sourceLabel: def.subtitle
            ? `okuri · ${def.subtitle}`
            : isShipmentFinalized
              ? 'okuri · Generate'
              : 'okuri · Dynamic',
          sourceTone: isShipmentFinalized ? 'neutral' : 'warn',
          sizeText: '—',
          timeText: isShipmentFinalized ? 'on first open' : 'live preview',
          tooltip: isShipmentFinalized
            ? `Not generated yet — opening will render${def.subtitle ? ` ${def.subtitle}` : ''} once and store permanently`
            : `Draft shipment — rendered dynamically${def.subtitle ? ` (${def.subtitle})` : ''} until dispatched`,
          regenerableDocType: def.key
        });
      }
    }

    // 2. Legacy archive files (dFile from tEx; legacy InvoiceDoc already surfaced as immutable primary invoice above)
    for (const f of activeFiles) {
      if (legacyInvoice && f.id === legacyInvoice.id) continue;
      rows.push({
        key: `file-${f.id}`,
        name: f.file_name,
        href: `/api/files/${f.id}`,
        sourceLabel: f.category ? `Legacy · ${f.category}` : 'Legacy Archive',
        sourceTone: 'neutral',
        sizeText: formatBytes(f.size_bytes),
        timeText: f.created_at ? formatDateTime(f.created_at) : '—',
        tooltip: `Legacy archived attachment (${f.category || 'dFile'}) · ${f.file_name}`
      });
    }

    // 3. Carrier documents (shipping labels, export customs declarations, handover manifests)
    for (const b of activeWormBlobs) {
      const display = b.display_name || b.file_name;
      rows.push({
        key: `blob-${b.id}`,
        name: stripDateTimePrefix(display),
        href: `/api/archive/blobs/${b.id}/download`,
        sourceLabel: b.carrier ? `${b.carrier} Archive` : 'Carrier Archive',
        sourceTone: 'carrier',
        sizeText: formatBytes(b.size_bytes),
        timeText: b.event_time ? formatDateTime(b.event_time) : '—',
        tooltip: `${display} · sha256:${b.sha256} · Original: ${b.file_name}`
      });
    }

    return rows;
  });

  function docSourceStyle(tone: UnifiedDocRow['sourceTone']): string {
    switch (tone) {
      case 'ok':
        return 'background: var(--status-ok-bg); color: var(--status-ok-fg);';
      case 'warn':
        return 'background: var(--status-warn-bg); color: var(--status-warn-fg);';
      case 'carrier':
        return 'background: var(--bg-hover); color: var(--accent);';
      default:
        return 'background: var(--bg-hover); color: var(--text-muted);';
    }
  }

  async function regeneratePDF(docType: string): Promise<void> {
    if (!activeConsignment || !isAdmin || regeneratingDocType) return;
    regeneratingDocType = docType;
    error = '';
    try {
      const stored = await apiRequest<VoucherBlob>(
        `/api/consignments/${activeConsignment.id}/pdf/${docType}/regenerate`,
        { method: 'POST' }
      );
      activeGeneratedPDFs = { ...activeGeneratedPDFs, [docType]: stored };
    } catch (e) {
      error = e instanceof Error ? e.message : 'PDF regeneration failed';
    } finally {
      regeneratingDocType = '';
    }
  }

  async function refreshGeneratedPDFs(): Promise<void> {
    if (!activeConsignment) return;
    try {
      const resp = await apiRequest<{ generated_pdfs?: Record<string, VoucherBlob> }>(
        `/api/consignments/${activeConsignment.id}/documents`
      );
      if (resp?.generated_pdfs) {
        activeGeneratedPDFs = resp.generated_pdfs;
      }
    } catch {
      // Ignore refresh error.
    }
  }

  let showCarrierTrail = $state(false);
  let loadingCarrierTrail = $state(false);
  let carrierTrailLoaded = $state(false);
  let activeTrackingEvents = $state<TrackingEventRow[]>([]);
  let auditFilter = $state('');

  function parseTimestampMs(raw: string | undefined): number {
    if (!raw) return 0;
    const norm = raw.includes('T') ? raw : raw.replace(' ', 'T');
    const ms = Date.parse(norm);
    return Number.isFinite(ms) ? ms : 0;
  }

  function carrierDotColor(code: string, desc: string): string {
    const c = (code || '').trim().toUpperCase();
    const d = (desc || '').toLowerCase();
    if (c === 'DL' || c === 'OK' || d.includes('delivered')) return '#22c55e';
    if (c === 'DE' || c === 'SE' || c === 'EX' || d.includes('exception') || d.includes('delay')) return '#ef4444';
    if (c === 'OD' || c === 'WC' || c === 'CC' || c === 'CR') return '#f59e0b';
    return 'var(--accent)';
  }

  async function toggleCarrierTrail(): Promise<void> {
    showCarrierTrail = !showCarrierTrail;
    if (!showCarrierTrail || carrierTrailLoaded) return;
    const tids = activeCarrierInfo?.tracking_ids ?? [];
    if (tids.length === 0) {
      carrierTrailLoaded = true;
      return;
    }
    loadingCarrierTrail = true;
    try {
      const results = await Promise.all(
        tids.map((tid) =>
          apiRequest<{ events: TrackingEventRow[] }>(
            `/api/tracking-ids/${encodeURIComponent(tid)}/events`
          )
            .then((r) => r.events ?? [])
            .catch(() => [] as TrackingEventRow[])
        )
      );
      activeTrackingEvents = results.flat();
      carrierTrailLoaded = true;
    } finally {
      loadingCarrierTrail = false;
    }
  }

  const combinedAuditTimeline = $derived.by<TimelineEntry[]>(() => {
    const entries: TimelineEntry[] = activeLogs.map((log) => ({
      kind: 'audit',
      sortMs: parseTimestampMs(log.date),
      log,
      act: formatAuditAction(log.action_type, log.info)
    }));
    if (showCarrierTrail) {
      for (const ev of activeTrackingEvents) {
        entries.push({
          kind: 'carrier',
          sortMs: parseTimestampMs(ev.event_time),
          ev
        });
      }
      entries.sort((a, b) => b.sortMs - a.sortMs);
    }
    return entries;
  });

  const filteredAuditTimeline = $derived.by<TimelineEntry[]>(() => {
    const q = auditFilter.trim().toLowerCase();
    if (!q) return combinedAuditTimeline;
    return combinedAuditTimeline.filter((entry) => {
      if (entry.kind === 'audit') {
        const hay = [
          entry.act.title,
          entry.act.detail,
          entry.log.user,
          entry.log.date,
          formatDateTime(entry.log.date)
        ]
          .filter(Boolean)
          .join(' ')
          .toLowerCase();
        return hay.includes(q);
      }
      const hay = [
        entry.ev.carrier,
        entry.ev.description,
        entry.ev.location,
        entry.ev.status_code,
        entry.ev.tracking_id,
        entry.ev.event_time,
        formatDateTime(entry.ev.event_time)
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase();
      return hay.includes(q);
    });
  });

  const stateOptions = $derived([
    { value: 'D', label: formatState('D') },
    { value: 'V', label: formatState('V') },
    { value: 'E', label: formatState('E') },
    { value: 'O', label: formatState('O') },
    { value: 'F', label: formatState('F') },
    { value: 'R', label: formatState('R') },
    { value: 'S', label: formatState('S') },
    { value: 'C', label: formatState('C') },
    { value: 'X', label: formatState('X') }
  ]);

  function displayState(c: Consignment): string {
    return c.effective_state || c.state;
  }

  // Only flag a legacy state when it genuinely contradicts the derived status
  // (e.g. Cancelled vs active, or Closed vs Open) — never for normal Open -> Shipped/Delivered drift.
  function isStatusContradiction(raw: string | undefined, eff: string | undefined): boolean {
    const r = (raw ?? '').trim().toUpperCase();
    const e = (eff ?? '').trim().toUpperCase();
    if (!r || !e || r === e) return false;
    if (r === 'X' && e !== 'X') return true;
    if (r === 'C' && (e === 'O' || e === 'F' || e === 'R')) return true;
    return false;
  }

  function allowedNextStates(current: string | undefined): string[] {
    const s = (current ?? '').trim().toUpperCase();
    switch (s) {
      case 'O':
      case '':
        return ['R', 'X'];
      case 'F':
        return ['R', 'S', 'X'];
      case 'R':
        return ['O', 'S', 'X'];
      case 'S':
      case 'V':
      case 'E':
        return ['D', 'C'];
      case 'D':
      case 'C':
      case 'X':
      default:
        return [];
    }
  }

  const activeAllowedTransitions = $derived(
    activeConsignment ? allowedNextStates(displayState(activeConsignment)) : []
  );

  function cellText(c: Consignment, key: ColKey): string {
    switch (key) {
      case 'number':
        return String(c.consignment_number);
      case 'date':
        return formatDate(c.consignment_date);
      case 'recipient':
        return c.recipient_name || '—';
      case 'company':
        return formatCompany(c.company, companyNames);
      case 'dest':
        return formatCountry(c.destination_country);
      case 'state':
        return formatState(displayState(c));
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

  const distinctByCol = $derived.by(() => {
    const map: Record<string, DistinctOption[]> = {};
    for (const col of visibleCols) {
      if (facets && col.key === 'company' && facets.companies.length > 0) {
        map[col.key] = facets.companies.map((b) => ({
          value: b.name ? `${b.name} (${b.code})` : formatCompany(b.code, companyNames),
          count: b.count
        }));
        continue;
      }
      if (facets && col.key === 'dest' && facets.countries.length > 0) {
        map[col.key] = facets.countries.map((b) => ({
          value: formatCountry(b.code),
          count: b.count
        }));
        continue;
      }
      if (facets && col.key === 'state' && facets.states.length > 0) {
        map[col.key] = facets.states.map((b) => ({
          value: formatState(b.code),
          count: b.count
        }));
        continue;
      }
      const counts = new Map<string, number>();
      for (const c of items) {
        const val = cellText(c, col.key);
        counts.set(val, (counts.get(val) ?? 0) + 1);
      }
      map[col.key] = [...counts.entries()]
        .map(([value, count]) => ({ value, count }))
        .sort((a, b) => b.count - a.count || a.value.localeCompare(b.value));
    }
    return map;
  });

  const stateLabelToCode = $derived.by(() => {
    const map = new Map<string, string>();
    const known = new Set<string>(['O', 'F', 'R', 'S', 'V', 'E', 'D', 'C', 'X']);
    for (const b of facets?.states ?? []) {
      if (b.code) known.add(b.code.trim().toUpperCase());
    }
    for (const code of known) {
      map.set(formatState(code), code);
      map.set(code, code);
    }
    return map;
  });

  const countryLabelToCode = $derived.by(() => {
    const map = new Map<string, string>();
    for (const b of facets?.countries ?? []) {
      const code = (b.code ?? '').trim().toUpperCase();
      if (!code) continue;
      map.set(formatCountry(code), code);
      map.set(code, code);
    }
    return map;
  });

  const serverQueryFilter = $derived.by(() => {
    // Combine top-bar State multi-picker + Status column filter into canonical effective_state codes.
    const colStateSelected = (colFilters.state?.selected ?? [])
      .map((lbl) => stateLabelToCode.get(lbl) ?? lbl.trim().toUpperCase())
      .filter(Boolean);
    let states: string[] = [];
    let impossible = false;
    if (selectedStates.length > 0 && colStateSelected.length > 0) {
      const colSet = new Set(colStateSelected);
      states = selectedStates.filter((s) => colSet.has(s));
      if (states.length === 0) impossible = true;
    } else if (selectedStates.length > 0) {
      states = [...selectedStates];
    } else if (colStateSelected.length > 0) {
      states = colStateSelected;
    }

    const countries = (colFilters.dest?.selected ?? [])
      .map((lbl) => countryLabelToCode.get(lbl) ?? (extractCountryCode(lbl) || lbl.trim().toUpperCase()))
      .filter((code) => Boolean(code) && code !== '—' && code !== '-');
    const companies = (colFilters.company?.selected ?? [])
      .map((lbl) => extractCompanyCode(lbl))
      .filter(Boolean);

    return {
      impossible,
      states: [...new Set(states)].sort(),
      countries: [...new Set(countries)].sort(),
      companies: [...new Set(companies)].sort(),
      dateFrom: dateFrom.trim(),
      dateTo: dateTo.trim(),
      sortBy: sortKey,
      sortDir
    };
  });

  const hasClientOnlyFilter = $derived.by(() => {
    for (const [k, f] of Object.entries(colFilters)) {
      if (!f) continue;
      if (f.pattern?.trim()) return true;
      if (f.selected && f.selected.length > 0 && k !== 'state' && k !== 'dest' && k !== 'company') {
        return true;
      }
    }
    return false;
  });

  const filtered = $derived.by(() => {
    const list = items.filter((c) => {
      if (selectedStates.length > 0 && !selectedStates.includes(displayState(c).trim().toUpperCase())) {
        return false;
      }
      for (const col of visibleCols) {
        if (!matchesColumnFilter(cellText(c, col.key), colFilters[col.key])) return false;
      }
      return true;
    });

    const mult = sortDir === 'asc' ? 1 : -1;
    return [...list].sort((a, b) => {
      if (sortKey === 'number') return (a.consignment_number - b.consignment_number) * mult;
      if (sortKey === 'docs') return (a.document_count - b.document_count) * mult;
      if (sortKey === 'date') {
        const cmp = (a.consignment_date || '').localeCompare(b.consignment_date || '');
        return cmp !== 0 ? cmp * mult : (a.id - b.id) * mult;
      }
      return cellText(a, sortKey).localeCompare(cellText(b, sortKey), undefined, { numeric: true, sensitivity: 'base' }) * mult;
    });
  });

  // Virtual row windowing keeps the browser DOM under ~45 <tr> nodes regardless of hydrated row count.
  const virtualWindow = $derived.by(() => {
    const total = filtered.length;
    if (total <= 60) {
      return { slice: filtered, padTop: 0, padBottom: 0 };
    }
    const start = Math.max(0, Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN);
    const visibleCount = Math.ceil(viewportHeight / ROW_HEIGHT) + OVERSCAN * 2;
    const end = Math.min(total, start + visibleCount);
    return {
      slice: filtered.slice(start, end),
      padTop: start * ROW_HEIGHT,
      padBottom: Math.max(0, (total - end) * ROW_HEIGHT)
    };
  });

  function handleScroll(e: Event): void {
    const el = e.currentTarget as HTMLDivElement;
    if (scrollRAF) return;
    scrollRAF = requestAnimationFrame(() => {
      scrollRAF = 0;
      scrollTop = el.scrollTop;
      viewportHeight = el.clientHeight || 520;
    });
  }

  function resetScrollTop(): void {
    scrollTop = 0;
    if (scrollEl) {
      scrollEl.scrollTop = 0;
    }
  }

  $effect(() => {
    if (!sentinelEl || !scrollEl || !hasMore || typeof IntersectionObserver === 'undefined') return;
    const obs = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting) && hasMore && !loadingMore && !loading) {
          void loadNextPage();
        }
      },
      { root: scrollEl, rootMargin: '160px' }
    );
    obs.observe(sentinelEl);
    return () => obs.disconnect();
  });

  // Auto-hydrate additional pages when a client-only column filter leaves the viewport short
  // or empty, so IntersectionObserver never stalls while sentinelEl stays visible.
  $effect(() => {
    const minViewportRows = Math.max(12, Math.ceil((viewportHeight || 520) / ROW_HEIGHT) + 2);
    if (
      !loading &&
      shouldAutoHydrate({
        hasMore,
        loadingMore,
        loadedCount: items.length,
        visibleCount: filtered.length,
        minViewportRows,
        hasActiveSort: false,
        hasActiveFilter: hasClientOnlyFilter
      })
    ) {
      void loadNextPage();
    }
  });

  let lastServerFilterSig: string | undefined;
  $effect(() => {
    const sig = JSON.stringify(serverQueryFilter);
    if (lastServerFilterSig !== undefined && sig !== lastServerFilterSig) {
      resetScrollTop();
      void load();
    }
    lastServerFilterSig = sig;
  });

  let lastClientFilterSig: string | undefined;
  $effect(() => {
    const sig = JSON.stringify(colFilters);
    if (lastClientFilterSig !== undefined && sig !== lastClientFilterSig) {
      resetScrollTop();
    }
    lastClientFilterSig = sig;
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
      sortDir = key === 'date' ? 'desc' : 'asc';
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

  function buildListURL(offset: number): string {
    const f = serverQueryFilter;
    const qs = appendVisibilityParam(
      new URLSearchParams({
        limit: String(PAGE_SIZE),
        offset: String(offset),
        sort_by: f.sortBy,
        sort_dir: f.sortDir
      })
    );
    if (search.trim()) qs.set('q', search.trim());
    if (f.states.length > 0) qs.set('state', f.states.join(','));
    if (f.countries.length > 0) qs.set('country', f.countries.join(','));
    if (f.companies.length > 0) qs.set('company', f.companies.join(','));
    if (dateFrom) qs.set('date_from', dateFrom);
    if (dateTo) qs.set('date_to', dateTo);
    return `/api/consignments?${qs.toString()}`;
  }

  let loadSeq = 0;

  let searchDebounce: ReturnType<typeof setTimeout> | null = null;
  function onSearchInput(): void {
    if (searchDebounce) clearTimeout(searchDebounce);
    searchDebounce = setTimeout(() => {
      resetScrollTop();
      void load();
    }, 220);
  }

  let lastIncludeHidden: boolean | undefined;
  $effect(() => {
    const cur = getIncludeHidden();
    if (lastIncludeHidden !== undefined && cur !== lastIncludeHidden) {
      resetScrollTop();
      void load(true);
    }
    lastIncludeHidden = cur;
  });

  async function load(refreshMeta = false): Promise<void> {
    const seq = ++loadSeq;
    if (serverQueryFilter.impossible) {
      items = [];
      matchedConsignments = 0;
      nextOffset = 0;
      hasMore = false;
      loading = false;
      return;
    }
    loading = true;
    error = '';
    nextOffset = 0;
    hasMore = true;
    try {
      const [cResp, namesResp, facetsResp] = await Promise.all([
        apiRequestWithMeta<Consignment[]>(buildListURL(0)),
        refreshMeta || Object.keys(companyNames).length === 0
          ? apiRequest<Record<string, string>>(withVisibilityQuery('/api/companies')).catch(() => ({}))
          : Promise.resolve(companyNames),
        refreshMeta || facets === null
          ? apiRequest<ConsignmentFacets>(withVisibilityQuery('/api/consignments/facets')).catch(() => null)
          : Promise.resolve(facets)
      ]);
      if (seq !== loadSeq) return;
      items = cResp.data ?? [];
      if (cResp.totalCount !== undefined) totalConsignments = cResp.totalCount;
      if (cResp.filteredCount !== undefined) matchedConsignments = cResp.filteredCount;
      companyNames = namesResp ?? {};
      facets = facetsResp;
      nextOffset = items.length;
      hasMore = items.length >= PAGE_SIZE;
    } catch (e) {
      if (seq !== loadSeq) return;
      error = e instanceof Error ? e.message : 'Failed to load consignments';
    } finally {
      if (seq === loadSeq) {
        loading = false;
      }
    }
  }

  async function loadNextPage(): Promise<void> {
    if (loadingMore || loading || !hasMore) return;
    const seq = loadSeq;
    loadingMore = true;
    try {
      const chunk = await apiRequest<Consignment[]>(buildListURL(nextOffset));
      if (seq !== loadSeq) return;
      const added = chunk ?? [];
      if (added.length > 0) {
        const seen = new Set(items.map((i) => i.id));
        const fresh = added.filter((c) => !seen.has(c.id));
        items = [...items, ...fresh];
        nextOffset += added.length;
      }
      hasMore = added.length >= PAGE_SIZE;
    } catch {
      if (seq === loadSeq) {
        hasMore = false;
      }
    } finally {
      if (seq === loadSeq) {
        loadingMore = false;
      }
    }
  }

  async function createConsignment(): Promise<void> {
    if (readOnly || creatingShipment) return;
    creatingShipment = true;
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
      newShipmentOpen = false;
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Create failed';
    } finally {
      creatingShipment = false;
    }
  }

  async function inspect(c: Consignment, updateURL = true): Promise<void> {
    activeConsignment = c;
    if (updateURL) onSelectId?.(String(c.id));
    activeCustomer = null;
    activeCarrierInfo = null;
    activeLogs = [];
    activeDocs = [];
    activeFiles = [];
    activeWormBlobs = [];
    activeGeneratedPDFs = {};
    regeneratingDocType = '';
    activeItems = [];
    activePacking = [];
    activePackingCount = 0;
    showCarrierTrail = false;
    loadingCarrierTrail = false;
    carrierTrailLoaded = false;
    activeTrackingEvents = [];
    auditFilter = '';
    try {
      const [detail, docsResp, wormBlobs] = await Promise.all([
        apiRequest<{ consignment: Consignment; logs: ConsignmentLog[] }>(`/api/consignments/${c.id}`),
        apiRequest<{
          customer?: LinkedCustomer | null;
          carrier_info?: CarrierInfo | null;
          generated_pdfs?: Record<string, VoucherBlob> | null;
          documents: ConsignmentDocument[];
          files?: StoredFile[];
          items: DocumentItem[];
          packing: PackingNode[];
          handling_unit_count?: number;
        }>(`/api/consignments/${c.id}/documents`),
        apiRequest<VoucherBlob[]>(`/api/archive/blobs?consignment_id=${c.id}`).catch(() => [])
      ]);
      activeConsignment = detail.consignment ?? c;
      activeCustomer = docsResp.customer ?? null;
      activeCarrierInfo = docsResp.carrier_info ?? null;
      activeGeneratedPDFs = docsResp.generated_pdfs ?? {};
      activeLogs = detail.logs ?? [];
      activeDocs = docsResp.documents ?? [];
      activeFiles = docsResp.files ?? [];
      activeWormBlobs = wormBlobs ?? [];
      activeItems = docsResp.items ?? [];
      activePacking = docsResp.packing ?? [];
      activePackingCount =
        typeof docsResp.handling_unit_count === 'number'
          ? docsResp.handling_unit_count
          : countHandlingUnits(activePacking);
    } catch {
      // Partial details remain visible.
    }
  }

  async function inspectByRef(ref: string): Promise<void> {
    const num = Number.parseInt(ref, 10);
    if (!Number.isFinite(num) || num <= 0) return;
    // Fast path: match already-loaded list by primary key or consignment number.
    const local = items.find((c) => c.id === num || c.consignment_number === num);
    if (local) {
      await inspect(local, false);
      return;
    }
    // Try direct primary-key lookup first, then fall back to consignment number lookup.
    try {
      const detail = await apiRequest<{ consignment: Consignment; logs: ConsignmentLog[] }>(`/api/consignments/${num}`);
      if (detail?.consignment) {
        await inspect(detail.consignment, false);
        return;
      }
    } catch {
      // Fallback to consignment number query below.
    }
    try {
      const matches = await apiRequest<Consignment[]>(`/api/consignments?number=${num}&limit=1`);
      if (matches && matches.length > 0) {
        await inspect(matches[0], false);
      }
    } catch {
      // Ignore missing deep-link ID.
    }
  }

  $effect(() => {
    const target = selectedId?.trim();
    if (!target) {
      if (activeConsignment !== null) activeConsignment = null;
      return;
    }
    if (
      activeConsignment &&
      (String(activeConsignment.id) === target || String(activeConsignment.consignment_number) === target)
    ) {
      return;
    }
    void inspectByRef(target);
  });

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

<div class="flex min-h-0 flex-1 flex-col gap-4">
  <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-bold">{t('consignments.title')}</h1>
      <p class="text-xs" style="color: var(--text-muted);">
        {#if selectedStates.length > 0 || Object.keys(colFilters).length > 0}
          {filtered.length.toLocaleString()} / {(totalConsignments ?? items.length).toLocaleString()}
        {:else if (search.trim() || dateFrom || dateTo) && matchedConsignments !== undefined && totalConsignments !== undefined}
          {matchedConsignments.toLocaleString()} / {totalConsignments.toLocaleString()}
        {:else}
          {(totalConsignments ?? items.length).toLocaleString()}
        {/if}
      </p>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <a
        href="/api/consignments/export.xlsx"
        class="rounded-md border px-2.5 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        {t('consignments.exportXLSX')}
      </a>
      <a
        href="/api/consignments/export.csv"
        class="rounded-md border px-2.5 py-1.5 text-xs font-semibold"
        style="border-color: var(--border-color); background: var(--bg-card);"
      >
        {t('consignments.exportCSV')}
      </a>
      <button
        type="button"
        onclick={() => (newShipmentOpen = true)}
        class="inline-flex items-center gap-1 rounded-md px-3 py-1.5 text-xs font-semibold text-white"
        style="background: var(--accent-strong);"
      >
        <Plus class="h-3.5 w-3.5" />
        <span>{t('consignments.new')}</span>
      </button>
    </div>
  </div>

  {#if newShipmentOpen}
    <div
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-[1px]"
      role="dialog"
      aria-modal="true"
      aria-label={t('consignments.new')}
      tabindex="-1"
      onclick={(e) => {
        if (e.target === e.currentTarget) newShipmentOpen = false;
      }}
      onkeydown={(e) => {
        if (e.key === 'Escape') newShipmentOpen = false;
      }}
    >
      <div
        class="w-full max-w-md rounded-xl border p-5 shadow-2xl"
        style="background: var(--bg-main); border-color: var(--border-color);"
      >
        <div class="mb-4 flex items-center justify-between">
          <h2 class="text-sm font-bold">{t('consignments.new')}</h2>
          <button type="button" onclick={() => (newShipmentOpen = false)} class="rounded p-1 opacity-75 hover:opacity-100" aria-label="Close">
            <X class="h-4 w-4" />
          </button>
        </div>
        {#if readOnly}
          <div class="mb-3 rounded-lg px-3 py-2 text-xs" style="background: var(--status-warn-bg); color: var(--status-warn-fg);">
            Read-only preparation mode is active — creating new shipments is disabled until cutover.
          </div>
        {/if}
        <div class="space-y-3 text-xs">
          <div>
            <label class="mb-1 block font-medium" for="ns-sender">Sender</label>
            {#if Object.keys(companyNames).length > 0}
              <select id="ns-sender" bind:value={company} disabled={readOnly} class="w-full text-xs">
                {#each Object.entries(companyNames) as [code, name]}
                  <option value={code}>{name ? `${name} (${code})` : code}</option>
                {/each}
              </select>
            {:else}
              <input id="ns-sender" type="text" bind:value={company} disabled={readOnly} class="w-full text-xs" />
            {/if}
          </div>
          <div class="grid grid-cols-2 gap-3">
            <div>
              <label class="mb-1 block font-medium" for="ns-num">Shipment #</label>
              <input id="ns-num" type="number" min="1" bind:value={consignmentNumber} disabled={readOnly} class="w-full font-mono text-xs" />
            </div>
            <div>
              <label class="mb-1 block font-medium" for="ns-iso">Destination (ISO2)</label>
              <input id="ns-iso" type="text" maxlength={2} bind:value={destCountry} disabled={readOnly} class="w-full font-mono text-xs uppercase" />
              {#if destCountry.trim().length === 2}
                <div class="mt-0.5 text-[10px]" style="color: var(--text-muted);">{formatCountry(destCountry)}</div>
              {/if}
            </div>
          </div>
          <div class="flex items-center justify-end gap-2 pt-2">
            <button
              type="button"
              onclick={() => (newShipmentOpen = false)}
              class="rounded-md border px-3 py-1.5 text-xs font-semibold"
              style="border-color: var(--border-color); background: var(--bg-card);"
            >
              Cancel
            </button>
            <button
              type="button"
              disabled={readOnly || creatingShipment}
              onclick={() => void createConsignment()}
              class="rounded-md px-3.5 py-1.5 text-xs font-semibold text-white disabled:cursor-not-allowed disabled:opacity-50"
              style="background: var(--accent-strong);"
            >
              {creatingShipment ? 'Creating…' : 'Create Shipment'}
            </button>
          </div>
        </div>
      </div>
    </div>
  {/if}

  {#if error}
    <div class="rounded-lg px-3 py-2 text-xs" style="background: var(--status-err-bg); color: var(--status-err-fg);">
      {error}
    </div>
  {/if}

  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="flex flex-wrap items-center gap-3">
      <MultiFilterPicker
        label="State"
        options={stateOptions}
        selected={selectedStates}
        onChange={(next) => (selectedStates = next)}
      />
      <div class="flex items-center gap-1.5 text-xs">
        <label style="color: var(--text-muted);" for="c-from">From:</label>
        <input
          id="c-from"
          type="date"
          value={dateFrom}
          max={dateTo || undefined}
          onchange={(e) => {
            const val = (e.currentTarget as HTMLInputElement).value;
            dateFrom = val;
            const prev = colFilters.date ?? { pattern: '', selected: [] };
            colFilters = { ...colFilters, date: { ...prev, dateFrom: val, dateTo } };
          }}
          class="px-2 py-1 text-xs"
        />
        <label style="color: var(--text-muted);" for="c-to">To:</label>
        <input
          id="c-to"
          type="date"
          value={dateTo}
          min={dateFrom || undefined}
          onchange={(e) => {
            const val = (e.currentTarget as HTMLInputElement).value;
            dateTo = val;
            const prev = colFilters.date ?? { pattern: '', selected: [] };
            colFilters = { ...colFilters, date: { ...prev, dateFrom, dateTo: val } };
          }}
          class="px-2 py-1 text-xs"
        />
        {#if dateFrom || dateTo}
          <button
            type="button"
            onclick={() => {
              dateFrom = '';
              dateTo = '';
              const prev = colFilters.date ?? { pattern: '', selected: [] };
              colFilters = { ...colFilters, date: { ...prev, dateFrom: '', dateTo: '' } };
            }}
            class="rounded border px-2 py-1 text-xs"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            Clear
          </button>
        {/if}
      </div>
    </div>
    <div class="relative flex items-center gap-2">
      <input
        type="search"
        bind:value={search}
        oninput={onSearchInput}
        onkeydown={(e) => e.key === 'Enter' && load()}
        placeholder="Search all consignments…"
        class="w-56"
      />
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

  <div
    bind:this={scrollEl}
    class="min-h-0 flex-1 overflow-auto rounded-lg border"
    style="border-color: var(--border-color); overflow-anchor: none;"
    onscroll={handleScroll}
  >
    <table class="w-full border-collapse text-left text-xs">
      <thead class="sticky top-0 z-10">
        <tr style="background: var(--bg-card); border-bottom: 1px solid var(--border-color);">
          {#each visibleCols as col}
            <th
              draggable="true"
              ondragstart={() => (dragKey = col.key)}
              ondragover={(e) => e.preventDefault()}
              ondrop={() => dropCol(col.key)}
              onclick={() => toggleSort(col.key)}
              class="cursor-pointer select-none px-3 py-2 font-semibold uppercase {col.key === 'date' || col.key === 'number' ? 'text-right' : ''}"
              style="color: var(--text-muted);"
              title="Click to sort; drag to reorder"
            >
              <span class="inline-flex items-center">
                {col.label}
                {#if sortKey === col.key}
                  <span class="ml-1">{sortDir === 'asc' ? '▲' : '▼'}</span>
                {/if}
                <ColumnFilterPopover
                  label={col.label}
                  options={distinctByCol[col.key] ?? []}
                  filter={col.key === 'date'
                    ? { ...(colFilters[col.key] ?? { pattern: '', selected: [] }), dateFrom, dateTo }
                    : (colFilters[col.key] ?? { pattern: '', selected: [] })}
                  isDate={col.key === 'date'}
                  onChange={(next) => {
                    colFilters = { ...colFilters, [col.key]: next };
                    if (col.key === 'date') {
                      dateFrom = next.dateFrom ?? '';
                      dateTo = next.dateTo ?? '';
                    }
                  }}
                />
              </span>
            </th>
          {/each}
          <th class="px-3 py-2 font-semibold uppercase" style="color: var(--text-muted);">Actions</th>
        </tr>
      </thead>
      <tbody>
        {#if virtualWindow.padTop > 0}
          <tr aria-hidden="true"><td colspan={visibleCols.length + 1} style={`height: ${virtualWindow.padTop}px; padding: 0; border: 0;`}></td></tr>
        {/if}
        {#each virtualWindow.slice as c}
          <tr
            class="cursor-pointer border-b transition-colors hover:opacity-90"
            style="border-color: var(--border-color); height: {ROW_HEIGHT}px;"
            onclick={() => inspect(c)}
          >
            {#each visibleCols as col}
              <td class="px-3 py-1.5 whitespace-nowrap {col.key === 'number' || col.key === 'date' ? 'text-right font-mono tabular-nums' : ''}">
                {#if col.key === 'state'}
                  <StatusBadge label={formatState(displayState(c))} tone={stateTone(displayState(c))} />
                {:else if col.key === 'number'}
                  <a
                    href={`/shipments/${c.id}`}
                    onclick={(e) => {
                      e.stopPropagation();
                      if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                        e.preventDefault();
                        void inspect(c);
                      }
                    }}
                    class="select-text font-semibold underline-offset-2 hover:underline"
                    style="color: var(--accent);"
                  >
                    {c.consignment_number}
                  </a>
                {:else if col.key === 'recipient' && c.recipient_name}
                  <a
                    href={`/recipients/${encodeURIComponent(c.recipient_id ? String(c.recipient_id) : c.recipient_name)}`}
                    onclick={(e) => {
                      e.stopPropagation();
                      if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                        e.preventDefault();
                        onNavigate?.('customers', c.recipient_id ? String(c.recipient_id) : c.recipient_name);
                      }
                    }}
                    class="select-text font-medium underline-offset-2 hover:underline"
                    style="color: var(--accent);"
                  >
                    {c.recipient_name}
                  </a>
                {:else if col.key === 'dest'}
                  <span class="inline-flex items-center gap-1.5">
                    <CountryFlag country={c.destination_country} senderCompany={c.company} width={16} />
                    <span>{cellText(c, col.key)}</span>
                  </span>
                {:else}
                  {cellText(c, col.key)}
                {/if}
              </td>
            {/each}
            <td class="px-3 py-1.5 whitespace-nowrap">
              <div class="flex flex-wrap gap-1.5">
                <button
                  type="button"
                  onclick={(e) => {
                    e.stopPropagation();
                    void inspect(c);
                  }}
                  class="rounded border px-2 py-0.5 text-xs"
                  style="border-color: var(--border-color); background: var(--bg-card);"
                >
                  {t('consignments.docsInspect')}
                </button>
                <a
                  href={`/api/consignments/${c.id}/pdf/delivery_note`}
                  target="_blank"
                  rel="noreferrer"
                  onclick={(e) => e.stopPropagation()}
                  class="rounded border px-2 py-0.5 text-xs"
                  style="border-color: var(--border-color); background: var(--bg-card);"
                >
                  PDF
                </a>
              </div>
            </td>
          </tr>
        {/each}
        {#if virtualWindow.padBottom > 0}
          <tr aria-hidden="true"><td colspan={visibleCols.length + 1} style={`height: ${virtualWindow.padBottom}px; padding: 0; border: 0;`}></td></tr>
        {/if}
        {#if !loading && filtered.length === 0}
          <tr>
            <td colspan={visibleCols.length + 1} class="px-3 py-8 text-center text-xs" style="color: var(--text-muted);">
              No consignments match the current filter.
            </td>
          </tr>
        {/if}
      </tbody>
    </table>
    {#if hasMore}
      <div bind:this={sentinelEl} class="flex items-center justify-center py-3 text-xs" style="color: var(--text-muted);">
        <button
          type="button"
          disabled={loadingMore}
          onclick={loadNextPage}
          class="rounded-md border px-3 py-1 font-semibold disabled:opacity-50"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          {loadingMore ? 'Hydrating next 100 consignments…' : 'Load next 100 consignments'}
        </button>
      </div>
    {/if}
  </div>
</div>

<DetailPane
  title={activeConsignment ? `Shipment #${activeConsignment.consignment_number}` : 'Shipment'}
  open={activeConsignment !== null}
  onClose={() => {
    activeConsignment = null;
    onSelectId?.(undefined);
  }}
>
  {#if activeConsignment}
    <div class="space-y-5 text-xs">
      <div class="grid grid-cols-2 gap-2 rounded-lg p-3" style="background: var(--bg-card);">
        <div><span style="color: var(--text-muted);">Sender:</span> <strong>{formatCompany(activeConsignment.company, companyNames)}</strong></div>
        <div class="flex items-center gap-1.5">
          <span style="color: var(--text-muted);">Destination:</span>
          <CountryFlag
            country={activeConsignment.destination_country}
            senderCompany={activeConsignment.company}
            postalCode={activeCustomer?.zip}
            width={16}
          />
          <strong>{formatCountry(activeConsignment.destination_country)}</strong>
        </div>
        <div class="flex flex-wrap items-center gap-1.5">
          <span style="color: var(--text-muted);">Status:</span>
          <StatusBadge label={formatState(displayState(activeConsignment))} tone={stateTone(displayState(activeConsignment))} />
          {#if isStatusContradiction(activeConsignment.state, activeConsignment.effective_state)}
            <span
              class="text-[10px]"
              style="color: var(--status-warn-fg);"
              title={`Legacy sState "${activeConsignment.state}" conflicts with derived status "${activeConsignment.effective_state}"`}
            >
              (legacy: {formatState(activeConsignment.state)})
            </span>
          {/if}
        </div>
        <div><span style="color: var(--text-muted);">Handling Units:</span> <strong>{activePackingCount}</strong></div>
      </div>

      {#if activeCustomer || hasCarrierBox}
        <div
          class="grid grid-cols-1 gap-2.5 {activeCustomer && hasCarrierBox ? 'sm:grid-cols-2' : ''}"
        >
          {#if activeCustomer}
            <div class="flex flex-col justify-between rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
              <div class="min-w-0">
                <div class="mb-2 flex items-center justify-between gap-2 border-b pb-1.5" style="border-color: var(--border-color);">
                  <span class="text-[11px] font-bold uppercase" style="color: var(--text-muted);">Recipient &amp; Destination</span>
                </div>
                <a
                  href={`/recipients/${encodeURIComponent(activeCustomer.id ? String(activeCustomer.id) : activeCustomer.name)}`}
                  onclick={(e) => {
                    if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                      e.preventDefault();
                      onNavigate?.(
                        'customers',
                        activeCustomer?.id ? String(activeCustomer.id) : activeCustomer?.name
                      );
                    }
                  }}
                  class="inline-flex max-w-full select-text items-center gap-1.5 text-left text-xs font-bold underline-offset-2 hover:underline"
                  style="color: var(--accent);"
                >
                  <Building2 class="h-3.5 w-3.5 shrink-0" />
                  <span class="truncate">{activeCustomer.name}</span>
                </a>
                <div class="mt-1 text-[11px] leading-snug" style="color: var(--text-muted);">
                  {[
                    activeCustomer.street,
                    [activeCustomer.zip, activeCustomer.city].filter(Boolean).join(' '),
                    formatCountry(activeCustomer.country || activeConsignment.destination_country)
                  ]
                    .filter((v) => v && v !== '—')
                    .join(', ')}
                </div>
              </div>
              {#if osmMapUrl(activeCustomer)}
                <div class="mt-2.5 flex flex-wrap items-center gap-1.5">
                  <a
                    href={osmMapUrl(activeCustomer)}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[10px] font-semibold transition-colors hover:opacity-85"
                    style="border-color: var(--border-color); background: var(--bg-main);"
                  >
                    <MapPin class="h-3 w-3" />
                    {t('customers.mapOsm')}
                    <ExternalLink class="h-2.5 w-2.5 opacity-60" />
                  </a>
                  <a
                    href={googleMapsUrl(activeCustomer)}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[10px] font-semibold transition-colors hover:opacity-85"
                    style="border-color: var(--border-color); background: var(--bg-main);"
                  >
                    <MapPin class="h-3 w-3" />
                    {t('customers.mapGoogle')}
                    <ExternalLink class="h-2.5 w-2.5 opacity-60" />
                  </a>
                </div>
              {/if}
            </div>
          {/if}

          {#if hasCarrierBox && activeCarrierInfo}
            <div class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
              <div class="mb-2 flex items-center justify-between gap-2 border-b pb-1.5" style="border-color: var(--border-color);">
                <span class="text-[11px] font-bold uppercase" style="color: var(--text-muted);">Carrier</span>
                {#if activeCarrierInfo.carrier}
                  <CarrierBadge carrier={activeCarrierInfo.carrier} compact />
                {/if}
              </div>
              <dl class="space-y-1.5 text-[11px]">
                {#if activeCarrierInfo.tracking_ids && activeCarrierInfo.tracking_ids.length > 0}
                  <div class="flex items-baseline justify-between gap-2">
                    <dt class="shrink-0" style="color: var(--text-muted);">Tracking</dt>
                    <dd class="min-w-0 text-right">
                      {#each activeCarrierInfo.tracking_ids as tid, idx}
                        {#if idx > 0}<span class="mx-1" style="color: var(--text-muted);">,</span>{/if}
                        <a
                          href={`/tracking-ids/${encodeURIComponent(tid)}`}
                          onclick={(e) => {
                            if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                              e.preventDefault();
                              onNavigate?.('tracking-ids', tid);
                            }
                          }}
                          class="select-text font-mono font-semibold tabular-nums underline-offset-2 hover:underline"
                          style="color: var(--accent);"
                        >
                          {tid}
                        </a>
                      {/each}
                    </dd>
                  </div>
                {/if}
                {#if activeCarrierInfo.carrier_order}
                  <div class="flex items-baseline justify-between gap-2">
                    <dt class="shrink-0" style="color: var(--text-muted);">Order</dt>
                    <dd class="min-w-0 truncate text-right">
                      <a
                        href={`/carrier-orders/${encodeURIComponent(activeCarrierInfo.carrier_order)}`}
                        onclick={(e) => {
                          if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                            e.preventDefault();
                            onNavigate?.('carrier-orders', activeCarrierInfo?.carrier_order);
                          }
                        }}
                        class="select-text font-mono font-semibold tabular-nums underline-offset-2 hover:underline"
                        style="color: var(--accent);"
                      >
                        {activeCarrierInfo.carrier_order}
                      </a>
                    </dd>
                  </div>
                {/if}
                {#if activeCarrierInfo.service}
                  <div class="flex items-baseline justify-between gap-2">
                    <dt class="shrink-0" style="color: var(--text-muted);">Service</dt>
                    <dd class="min-w-0 truncate text-right font-medium" style="color: var(--text-main);" title={activeCarrierInfo.service}>
                      {activeCarrierInfo.service}
                    </dd>
                  </div>
                {/if}
                {#if (activeCarrierInfo.gross_weight_kg ?? 0) > 0}
                  <div class="flex items-baseline justify-between gap-2">
                    <dt class="shrink-0" style="color: var(--text-muted);">Weight</dt>
                    <dd class="select-text font-mono font-semibold tabular-nums" style="color: var(--text-main);">
                      {formatNumber(activeCarrierInfo.gross_weight_kg, 3)} kg
                    </dd>
                  </div>
                {/if}
                {#if activeCarrierInfo.freight_cost}
                  <div class="flex items-baseline justify-between gap-2">
                    <dt class="shrink-0" style="color: var(--text-muted);">Shipping Cost</dt>
                    <dd class="select-text font-mono font-semibold tabular-nums" style="color: var(--text-main);">
                      {formatMoney(activeCarrierInfo.freight_cost, activeCarrierInfo.freight_currency || 'EUR')}
                    </dd>
                  </div>
                {/if}
              </dl>
            </div>
          {/if}
        </div>
      {/if}

      {#if activeDocs.length > 0}
        <div>
          <h3 class="mb-1.5 text-xs font-bold uppercase" style="color: var(--text-muted);">
            Commercial Reference ({activeDocs.length})
          </h3>
          <ul class="space-y-1.5">
            {#each activeDocs as doc}
              <li class="rounded-lg border p-3" style="border-color: var(--border-color); background: var(--bg-card);">
                <div class="mb-2 flex items-center justify-between gap-2 border-b pb-1.5" style="border-color: var(--border-color);">
                  <a
                    href={docPdfPath(activeConsignment.id, doc.document_type)}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="inline-flex items-center gap-1.5 font-semibold underline-offset-2 hover:underline"
                    style="color: var(--accent);"
                    title={`Open ${docTypeLabel(doc.document_type)} #${doc.doc_number || doc.id} PDF`}
                  >
                    <FileText class="h-3.5 w-3.5 shrink-0" />
                    <span>{docTypeLabel(doc.document_type)}</span>
                    <span class="select-text font-mono">#{doc.doc_number || doc.id}</span>
                    <ExternalLink class="h-2.5 w-2.5 opacity-65" />
                  </a>
                  {#if doc.doc_date}
                    <span class="font-mono text-[11px] tabular-nums" style="color: var(--text-muted);">{formatDate(doc.doc_date)}</span>
                  {/if}
                </div>
                <dl class="grid grid-cols-2 gap-x-6 gap-y-1.5 text-[11px]">
                  {#if doc.invoice_number && doc.invoice_number.trim() !== (doc.doc_number ?? '').trim()}
                    <div class="flex items-baseline justify-between gap-2">
                      <dt style="color: var(--text-muted);">External Invoice</dt>
                      <dd class="select-text font-mono font-semibold" style="color: var(--text-main);">{doc.invoice_number}</dd>
                    </div>
                  {/if}
                  {#if hasNonZeroNumber(doc.total_sum)}
                    <div class="flex items-baseline justify-between gap-2">
                      <dt style="color: var(--text-muted);">Value</dt>
                      <dd class="select-text font-mono font-semibold tabular-nums" style="color: var(--text-main);">{formatMoney(doc.total_sum, doc.currency)}</dd>
                    </div>
                  {/if}
                  {#if doc.incoterm}
                    <div class="flex items-baseline justify-between gap-2">
                      <dt style="color: var(--text-muted);">Incoterm</dt>
                      <dd><IncotermBadge code={doc.incoterm} /></dd>
                    </div>
                  {/if}
                  {#if hasNonZeroNumber(doc.gross_weight)}
                    <div class="flex items-baseline justify-between gap-2">
                      <dt style="color: var(--text-muted);">Gross Weight</dt>
                      <dd class="select-text font-mono font-semibold tabular-nums" style="color: var(--text-main);">{formatNumber(doc.gross_weight, 3)} kg</dd>
                    </div>
                  {/if}
                  {#if doc.forwarder}
                    <div class="flex items-baseline justify-between gap-2">
                      <dt style="color: var(--text-muted);">Forwarder</dt>
                      <dd>
                        <a
                          href={`/routing/${encodeURIComponent(doc.forwarder)}`}
                          onclick={(e) => {
                            if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                              e.preventDefault();
                              onNavigate?.('routing', doc.forwarder);
                            }
                          }}
                          class="select-text font-semibold underline-offset-2 hover:underline"
                          style="color: var(--accent);"
                          title="Inspect forwarder tariffs and linked shipments"
                        >
                          {doc.forwarder_name ? `${doc.forwarder_name} (${doc.forwarder})` : doc.forwarder}
                        </a>
                      </dd>
                    </div>
                  {/if}
                  {#if doc.sales_executive}
                    <div class="flex items-baseline justify-between gap-2">
                      <dt style="color: var(--text-muted);">Contact</dt>
                      <dd>
                        <a
                          href={`/agents/${encodeURIComponent(doc.sales_executive)}`}
                          onclick={(e) => {
                            if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                              e.preventDefault();
                              onNavigate?.('agents', doc.sales_executive);
                            }
                          }}
                          class="select-text font-semibold underline-offset-2 hover:underline"
                          style="color: var(--accent);"
                        >
                          {doc.sales_executive}
                        </a>
                      </dd>
                    </div>
                  {/if}
                  {#if doc.order_number}
                    <div class="flex items-baseline justify-between gap-2">
                      <dt style="color: var(--text-muted);">Order</dt>
                      <dd>
                        <a
                          href={`/purchase-orders/${encodeURIComponent(doc.order_number)}`}
                          onclick={(e) => {
                            if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                              e.preventDefault();
                              onNavigate?.('customer-orders', doc.order_number);
                            }
                          }}
                          class="select-text font-mono font-semibold underline-offset-2 hover:underline"
                          style="color: var(--accent);"
                        >
                          {doc.order_number}
                        </a>
                      </dd>
                    </div>
                  {/if}
                  {#if doc.customer_order_nr}
                    <div class="flex items-baseline justify-between gap-2">
                      <dt style="color: var(--text-muted);">Purchase Order</dt>
                      <dd>
                        <a
                          href={`/purchase-orders/${encodeURIComponent(doc.customer_order_nr)}`}
                          onclick={(e) => {
                            if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                              e.preventDefault();
                              onNavigate?.('customer-orders', doc.customer_order_nr);
                            }
                          }}
                          class="select-text font-mono font-semibold underline-offset-2 hover:underline"
                          style="color: var(--accent);"
                        >
                          {doc.customer_order_nr}
                        </a>
                      </dd>
                    </div>
                  {/if}
                  {#if doc.reference_number}
                    <div class="flex items-baseline justify-between gap-2">
                      <dt style="color: var(--text-muted);">Reference</dt>
                      <dd class="select-text font-mono font-semibold" style="color: var(--text-main);">{doc.reference_number}</dd>
                    </div>
                  {/if}
                </dl>
              </li>
            {/each}
          </ul>
        </div>
      {/if}

      <div>
        <h3 class="mb-1.5 text-xs font-bold uppercase" style="color: var(--text-muted);">
          Documents ({unifiedDocuments.length})
        </h3>
        <div
          class="overflow-x-auto rounded-lg border"
          style="border-color: var(--border-color); background: var(--bg-card);"
        >
          <table class="w-full border-collapse text-[11px]">
            <tbody class="divide-y" style="border-color: var(--border-color);">
              {#each unifiedDocuments as docRow (docRow.key)}
                <tr
                  class="transition-colors hover:opacity-90"
                  style="border-color: var(--border-color);"
                  title={docRow.tooltip}
                >
                  <td class="w-full max-w-0 py-1.5 pl-2.5 pr-2">
                    <a
                      href={docRow.href}
                      target="_blank"
                      rel="noopener noreferrer"
                      onclick={() => {
                        if (docRow.regenerableDocType && !activeGeneratedPDFs[docRow.regenerableDocType] && isShipmentFinalized) {
                          setTimeout(() => void refreshGeneratedPDFs(), 900);
                        }
                      }}
                      class="flex min-w-0 items-center gap-2 font-medium"
                      style="color: inherit; text-decoration: none;"
                    >
                      <FileTypeIcon filename={docRow.name} size={18} />
                      <span class="truncate">{docRow.name}</span>
                    </a>
                  </td>
                  <td class="whitespace-nowrap px-1.5 py-1.5">
                    <span
                      class="inline-block rounded px-1.5 py-0.5 text-[9.5px] font-semibold"
                      style={docSourceStyle(docRow.sourceTone)}
                    >
                      {docRow.sourceLabel}
                    </span>
                  </td>
                  <td
                    class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-[10px] tabular-nums"
                    style="color: var(--text-muted);"
                  >
                    {docRow.sizeText}
                  </td>
                  <td
                    class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-[10px] tabular-nums"
                    style="color: var(--text-muted);"
                  >
                    {docRow.timeText}
                  </td>
                  <td class="whitespace-nowrap py-1.5 pl-1 pr-2.5 text-right">
                    <span class="inline-flex items-center gap-1.5">
                      {#if isAdmin && docRow.regenerableDocType}
                        <button
                          type="button"
                          disabled={regeneratingDocType !== ''}
                          onclick={() => docRow.regenerableDocType && void regeneratePDF(docRow.regenerableDocType)}
                          title="Admin: regenerate and store a fresh PDF with current template styling"
                          aria-label={`Regenerate ${docRow.name}`}
                          class="rounded p-0.5 opacity-70 transition-opacity hover:opacity-100 disabled:opacity-40"
                          style="color: var(--accent);"
                        >
                          <RefreshCw class="h-3 w-3 {regeneratingDocType === docRow.regenerableDocType ? 'animate-spin' : ''}" />
                        </button>
                      {/if}
                      <a
                        href={docRow.href}
                        target="_blank"
                        rel="noopener noreferrer"
                        aria-label={`Open ${docRow.name}`}
                        style="color: var(--text-muted);"
                      >
                        <ExternalLink class="inline h-3 w-3 opacity-65" />
                      </a>
                    </span>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </div>

      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">Document Line Items ({activeItems.length})</h3>
        {#if activeItems.length === 0}
          <p style="color: var(--text-muted);">No document line items recorded.</p>
        {:else}
          <div class="overflow-x-auto rounded-lg border" style="border-color: var(--border-color); background: var(--bg-card);">
            <table class="w-full border-collapse text-left text-xs">
              <thead>
                <tr class="border-b text-[11px] uppercase" style="border-color: var(--border-color); color: var(--text-muted);">
                  <th class="px-2.5 py-1.5 font-semibold">#</th>
                  <th class="px-2.5 py-1.5 font-semibold">Part</th>
                  <th class="px-2.5 py-1.5 font-semibold">Description</th>
                  <th class="px-2.5 py-1.5 text-right font-semibold">Qty</th>
                </tr>
              </thead>
              <tbody>
                {#each activeItems as it, idx}
                  <tr class="border-b last:border-b-0" style="border-color: var(--border-color);">
                    <td class="whitespace-nowrap px-2.5 py-1.5 font-mono text-[11px]" style="color: var(--text-muted);">
                      {formatNumber(it.item_number) || idx + 1}
                    </td>
                    <td class="whitespace-nowrap px-2.5 py-1.5 font-mono font-semibold">
                      {#if it.part}
                        <a
                          href={`/products/${encodeURIComponent(it.part)}`}
                          onclick={(e) => {
                            if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                              e.preventDefault();
                              onNavigate?.('products', it.part);
                            }
                          }}
                          class="select-text underline-offset-2 hover:underline"
                          style="color: var(--accent);"
                        >
                          {it.part}
                        </a>
                      {:else}
                        Item #{it.id}
                      {/if}
                    </td>
                    <td class="px-2.5 py-1.5" style="color: var(--text-muted);">
                      {[it.description1, it.description2].filter(Boolean).join(' · ') || '—'}
                    </td>
                    <td class="whitespace-nowrap px-2.5 py-1.5 text-right font-mono font-semibold tabular-nums">
                      {#if activeItemsMaxQty > 0 && parseCellMagnitude(it.quantity) !== null}
                        <div class="ml-auto inline-flex min-w-[68px] flex-col items-end">
                          <span class="leading-tight">
                            <DecimalNumber
                              value={`${formatNumber(it.quantity) || '—'}${formatUnit(it.quantity_unit) ? ` ${formatUnit(it.quantity_unit)}` : ''}`}
                              layout={activeItemsQtyLayout}
                            />
                          </span>
                          <div
                            class="mt-0.5 h-[2px] w-full overflow-hidden rounded-full"
                            style="background: var(--bg-subtle);"
                            aria-hidden="true"
                          >
                            <div
                              class="h-full rounded-full"
                              style={`width: ${computeBarPct(parseCellMagnitude(it.quantity) ?? 0, activeItemsMaxQty)}%; background: var(--accent); opacity: 0.78;`}
                            ></div>
                          </div>
                        </div>
                      {:else}
                        <DecimalNumber
                          value={`${formatNumber(it.quantity) || '—'}${formatUnit(it.quantity_unit) ? ` ${formatUnit(it.quantity_unit)}` : ''}`}
                          layout={activeItemsQtyLayout}
                        />
                      {/if}
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>

      {#if activePacking.length > 0 || !isShipmentFinalized}
        <div>
          <div class="mb-2 flex items-center justify-between gap-2">
            <h3 class="text-xs font-bold uppercase" style="color: var(--text-muted);">
              Handling Units ({activePackingCount})
            </h3>
            <div class="flex items-center gap-2">
              {#if activePackingTotalKg > 0}
                <span class="font-mono text-[11px] tabular-nums" style="color: var(--text-muted);">
                  Total {formatNumber(activePackingTotalKg, 3)} kg
                </span>
              {/if}
              {#if !isShipmentFinalized}
                <button
                  type="button"
                  onclick={openAddBoxEditor}
                  class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[10.5px] font-semibold"
                  style="border-color: var(--border-color); background: var(--bg-card); color: var(--accent);"
                >
                  <Plus class="h-3 w-3" />
                  <span>Add Box</span>
                </button>
              {/if}
            </div>
          </div>

          {#if addBoxOpen}
            <div class="mb-2.5 space-y-2 rounded-lg border p-3 text-[11px]" style="border-color: var(--border-color); background: var(--bg-card);">
              {#if readOnly}
                <div class="rounded px-2 py-1 text-[10.5px]" style="background: var(--status-warn-bg); color: var(--status-warn-fg);">
                  Read-only mode active — preview packaging presets below; saving is disabled until cutover.
                </div>
              {/if}
              {#if boxError}
                <div class="rounded px-2 py-1 text-[10.5px]" style="background: var(--status-err-bg); color: var(--status-err-fg);">
                  {boxError}
                </div>
              {/if}
              <div class="grid grid-cols-2 gap-2">
                <div>
                  <label class="mb-0.5 block text-[10px]" style="color: var(--text-muted);" for="bx-type">Packaging Type</label>
                  {#if packingCatalog.length > 0}
                    <select
                      id="bx-type"
                      value={boxType}
                      onchange={(e) => applyCatalogPreset((e.currentTarget as HTMLSelectElement).value)}
                      class="w-full text-xs"
                    >
                      {#each packingCatalog as preset (preset.package_type)}
                        <option value={preset.package_type}>{preset.package_type}</option>
                      {/each}
                    </select>
                  {:else}
                    <input id="bx-type" type="text" bind:value={boxType} class="w-full text-xs" />
                  {/if}
                </div>
                <div>
                  <label class="mb-0.5 block text-[10px]" style="color: var(--text-muted);" for="bx-lbl">Label</label>
                  <input id="bx-lbl" type="text" bind:value={boxLabel} class="w-full text-xs" />
                </div>
              </div>
              <div class="grid grid-cols-5 gap-2">
                <div>
                  <label class="mb-0.5 block text-[10px]" style="color: var(--text-muted);" for="bx-gross">Gross (kg)</label>
                  <input id="bx-gross" type="text" bind:value={boxGrossKg} class="w-full font-mono text-xs" />
                </div>
                <div>
                  <label class="mb-0.5 block text-[10px]" style="color: var(--text-muted);" for="bx-tare">Tare (kg)</label>
                  <input id="bx-tare" type="text" bind:value={boxTareKg} class="w-full font-mono text-xs" />
                </div>
                <div>
                  <label class="mb-0.5 block text-[10px]" style="color: var(--text-muted);" for="bx-l">L (mm)</label>
                  <input id="bx-l" type="text" bind:value={boxLengthMM} class="w-full font-mono text-xs" />
                </div>
                <div>
                  <label class="mb-0.5 block text-[10px]" style="color: var(--text-muted);" for="bx-w">W (mm)</label>
                  <input id="bx-w" type="text" bind:value={boxWidthMM} class="w-full font-mono text-xs" />
                </div>
                <div>
                  <label class="mb-0.5 block text-[10px]" style="color: var(--text-muted);" for="bx-h">H (mm)</label>
                  <input id="bx-h" type="text" bind:value={boxHeightMM} class="w-full font-mono text-xs" />
                </div>
              </div>
              <div class="flex items-center justify-end gap-2 pt-1">
                <button
                  type="button"
                  onclick={() => (addBoxOpen = false)}
                  class="rounded border px-2.5 py-1 text-[11px] font-semibold"
                  style="border-color: var(--border-color); background: var(--bg-main);"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  disabled={readOnly || addingBox}
                  onclick={() => void submitNewBox()}
                  class="rounded px-2.5 py-1 text-[11px] font-semibold text-white disabled:cursor-not-allowed disabled:opacity-45"
                  style="background: var(--accent-strong);"
                >
                  {addingBox ? 'Saving…' : 'Save Box'}
                </button>
              </div>
            </div>
          {/if}

          <PackingTree nodes={activePacking} {onNavigate} />
        </div>
      {/if}

      {#key ratesRefreshNonce}
        <ShipmentDispatchPanel
          consignmentId={activeConsignment.id}
          isFinalized={isShipmentFinalized}
          {readOnly}
          recipientName={activeCustomer?.name}
          street={activeCustomer?.street}
          zip={activeCustomer?.zip}
          city={activeCustomer?.city}
          country={activeCustomer?.country || activeConsignment.destination_country}
          {onNavigate}
        />
      {/key}

      <div>
        <h3 class="mb-2 text-xs font-bold uppercase" style="color: var(--text-muted);">Status Transitions</h3>
        {#if activeAllowedTransitions.length === 0}
          <p class="text-[11px]" style="color: var(--text-muted);">
            <strong>{formatState(displayState(activeConsignment))}</strong> is a final status — no further transitions available.
          </p>
        {:else}
          <div class="flex flex-wrap gap-1.5">
            {#each activeAllowedTransitions as nextState}
              <button
                type="button"
                onclick={() => activeConsignment && transition(activeConsignment.id, nextState)}
                title={`Transition to ${formatState(nextState)}`}
                class="min-w-[84px] rounded border px-2.5 py-1 text-center text-[11px] font-semibold transition-opacity hover:opacity-85"
                style={transitionButtonStyle(nextState, false)}
              >
                {formatState(nextState)}
              </button>
            {/each}
          </div>
        {/if}
      </div>

      <div>
        <div class="mb-1.5 flex flex-wrap items-center justify-between gap-2">
          <h3 class="text-xs font-bold uppercase" style="color: var(--text-muted);">
            Audit Trail ({auditFilter.trim()
              ? `${filteredAuditTimeline.length} / ${combinedAuditTimeline.length}`
              : combinedAuditTimeline.length})
          </h3>
          <div class="flex flex-wrap items-center gap-1.5">
            {#if activeCarrierInfo?.tracking_ids && activeCarrierInfo.tracking_ids.length > 0}
              <button
                type="button"
                aria-pressed={showCarrierTrail}
                disabled={loadingCarrierTrail}
                onclick={() => void toggleCarrierTrail()}
                class="rounded-full border px-2 py-0.5 text-[10px] font-semibold transition-colors disabled:opacity-60"
                style={showCarrierTrail
                  ? 'border-color: var(--accent); background: var(--accent-strong); color: #ffffff;'
                  : 'border-color: var(--border-color); background: var(--bg-card); color: var(--text-muted);'}
                title="Include carrier tracking milestones chronologically in the audit trail"
              >
                {#if loadingCarrierTrail}
                  Loading tracking…
                {:else if showCarrierTrail}
                  Carrier tracking ({activeTrackingEvents.length})
                {:else}
                  + Carrier tracking
                {/if}
              </button>
            {/if}
            <input
              type="search"
              bind:value={auditFilter}
              placeholder="Filter events…"
              aria-label="Filter audit trail events"
              class="w-36 rounded border px-2 py-0.5 text-[11px]"
              style="border-color: var(--border-color); background: var(--bg-card);"
            />
          </div>
        </div>
        {#if combinedAuditTimeline.length === 0}
          <p style="color: var(--text-muted);">No log entries recorded.</p>
        {:else if filteredAuditTimeline.length === 0}
          <p style="color: var(--text-muted);">No audit events match "{auditFilter.trim()}".</p>
        {:else}
          <ul
            class="divide-y overflow-hidden rounded-lg border"
            style="border-color: var(--border-color); background: var(--bg-card);"
          >
            {#each filteredAuditTimeline as entry}
              {#if entry.kind === 'audit'}
                <li
                  class="flex items-center justify-between gap-2 px-2.5 py-1.5"
                  style="border-color: var(--border-color);"
                  title={[entry.act.title, entry.act.detail, entry.log.user, formatDateTime(entry.log.date)].filter(Boolean).join(' · ')}
                >
                  <span class="flex min-w-0 items-center gap-1.5">
                    <StatusBadge label={entry.act.title} tone={entry.act.tone} />
                    {#if entry.act.detail}
                      {#if entry.log.action_type === 20}
                        <a
                          href={`/carrier-orders/${encodeURIComponent(entry.act.detail)}`}
                          onclick={(e) => {
                            if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                              e.preventDefault();
                              onNavigate?.('carrier-orders', entry.act.detail);
                            }
                          }}
                          class="select-text truncate font-mono text-[11px] font-semibold underline-offset-2 hover:underline"
                          style="color: var(--accent);"
                        >
                          {entry.act.detail}
                        </a>
                      {:else if entry.log.action_type === 17 && entry.act.detail.length >= 8}
                        <a
                          href={`/tracking-ids/${encodeURIComponent(entry.act.detail)}`}
                          onclick={(e) => {
                            if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                              e.preventDefault();
                              onNavigate?.('tracking-ids', entry.act.detail);
                            }
                          }}
                          class="select-text truncate font-mono text-[11px] font-semibold underline-offset-2 hover:underline"
                          style="color: var(--accent);"
                        >
                          {entry.act.detail}
                        </a>
                      {:else}
                        <span class="select-text truncate font-mono text-[11px]">
                          {entry.act.detail}
                        </span>
                      {/if}
                    {/if}
                  </span>
                  <span class="flex shrink-0 items-center gap-1.5 whitespace-nowrap text-[10px]" style="color: var(--text-muted);">
                    {#if entry.log.user}
                      <a
                        href={`/agents/${encodeURIComponent(entry.log.user)}`}
                        onclick={(e) => {
                          if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
                            e.preventDefault();
                            onNavigate?.('agents', entry.log.user);
                          }
                        }}
                        class="select-text font-semibold underline-offset-2 hover:underline"
                        style="color: var(--accent);"
                      >
                        {entry.log.user}
                      </a>
                      <span>·</span>
                    {/if}
                    <span class="font-mono">{formatDateTime(entry.log.date)}</span>
                  </span>
                </li>
              {:else}
                <li
                  class="flex items-center justify-between gap-2 px-2.5 py-1.5"
                  style="border-color: var(--border-color); background: var(--bg-main);"
                  title={[
                    entry.ev.carrier || 'Carrier',
                    entry.ev.description || 'Milestone',
                    entry.ev.status_code ? `Carrier code: ${entry.ev.status_code}` : '',
                    entry.ev.location,
                    formatDateTime(entry.ev.event_time)
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                >
                  <span class="flex min-w-0 items-center gap-1.5">
                    <span
                      class="h-1.5 w-1.5 shrink-0 rounded-full"
                      style={`background: ${carrierDotColor(entry.ev.status_code, entry.ev.description)};`}
                    ></span>
                    <span
                      class="shrink-0 rounded px-1 py-0.5 text-[9px] font-bold uppercase"
                      style="background: var(--bg-hover); color: var(--text-muted);"
                    >
                      {entry.ev.carrier || 'Carrier'}
                    </span>
                    <span class="select-text truncate text-[11px] font-medium">
                      {entry.ev.description || entry.ev.status_code || 'Milestone'}
                    </span>
                    {#if entry.ev.location}
                      <span class="hidden shrink-0 truncate text-[10px] sm:inline" style="color: var(--text-muted);">
                        · {entry.ev.location}
                      </span>
                    {/if}
                  </span>
                  <span
                    class="shrink-0 whitespace-nowrap font-mono text-[10px]"
                    style="color: var(--text-muted);"
                  >
                    {formatDateTime(entry.ev.event_time)}
                  </span>
                </li>
              {/if}
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</DetailPane>
