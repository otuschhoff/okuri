import { formatNumber } from './labels';

export interface PackingNode {
  guid: string;
  company: string;
  owner_guid: string;
  parent_guid?: string;
  level: number;
  packing_code: string;
  numeration: number;
  is_part: boolean;
  part?: string;
  quantity: string;
  count: number;
  gross_weight: string;
  tare?: string;
  content_weight?: string;
  length?: string;
  width?: string;
  height?: string;
  quantity_unit?: string;
  description?: string;
  tracking_number?: string;
  nve?: string;
}

export interface PackingTreeNode {
  node: PackingNode;
  containers: PackingTreeNode[];
  items: PackingNode[];
}

export interface PackingTypeSummary {
  package_type: string;
  unit_count: number;
  shipment_count: number;
  avg_gross_weight_kg: number;
  total_gross_weight_kg: number;
  avg_length_mm: number;
  avg_width_mm: number;
  avg_height_mm: number;
  last_used_date?: string;
}

export interface PackingSummary {
  types: PackingTypeSummary[];
  total_units: number;
  total_shipments: number;
  total_gross_weight_kg: number;
}

export interface HandlingUnitRow {
  guid: string;
  owner_guid: string;
  consignment_id: number;
  consignment_number: number;
  consignment_date: string;
  company: string;
  destination_country: string;
  state: string;
  effective_state?: string;
  recipient_id?: number;
  recipient_name?: string;
  package_type: string;
  description?: string;
  numeration: number;
  level: number;
  gross_weight: string;
  tare?: string;
  length?: string;
  width?: string;
  height?: string;
  tracking_number?: string;
  nve?: string;
  packed_item_count: number;
  packed_parts_summary?: string;
}

export type PackageIconKind =
  | 'esd_carton'
  | 'envelope'
  | 'bag'
  | 'pallet'
  | 'crate'
  | 'case'
  | 'white_carton'
  | 'brown_carton'
  | 'heavy_box'
  | 'carton';

export interface PackageVisualMeta {
  kind: PackageIconKind;
  label: string;
  accent: string;
  fill: string;
  stroke: string;
  badgeText?: string;
}

/**
 * Classifies a raw `dPacking.sPacking` packaging type string into a visual icon
 * category and cohesive color palette for tables and handling-unit trees.
 */
export function classifyPackageType(raw?: string): PackageVisualMeta {
  const s = (raw ?? '').trim().toLowerCase();
  if (!s) {
    return { kind: 'carton', label: 'Carton', accent: '#B45309', fill: '#FEF3C7', stroke: '#D97706' };
  }
  if (s.includes('esd') || s.includes('antistat') || s.includes('blau')) {
    return { kind: 'esd_carton', label: 'ESD Carton', accent: '#1D4ED8', fill: '#DBEAFE', stroke: '#2563EB' };
  }
  if (s.includes('palet') || s.includes('pallet')) {
    return { kind: 'pallet', label: 'Pallet', accent: '#92400E', fill: '#FDE68A', stroke: '#B45309' };
  }
  if (s.includes('kiste') || s.includes('crate') || s.includes('holz')) {
    return { kind: 'crate', label: 'Wooden Crate', accent: '#9A3412', fill: '#FFEDD5', stroke: '#C2410C' };
  }
  if (s.includes('koffer') || s.includes('trolley') || s.includes('case') || s.includes('flight')) {
    return { kind: 'case', label: 'Rolling Case', accent: '#334155', fill: '#E2E8F0', stroke: '#475569' };
  }
  if (s.includes('umschlag') || s.includes('envelope') || s.includes('brief') || s.includes('mailer')) {
    if (s.includes('fedex') || s.includes('fdx')) {
      return { kind: 'envelope', label: 'Express Envelope', accent: '#6D28D9', fill: '#EDE9FE', stroke: '#7C3AED' };
    }
    if (s.includes('dhl')) {
      return { kind: 'envelope', label: 'Express Envelope', accent: '#B45309', fill: '#FEF9C3', stroke: '#CA8A04' };
    }
    return { kind: 'envelope', label: 'Envelope', accent: '#0369A1', fill: '#E0F2FE', stroke: '#0284C7' };
  }
  if (s.includes('beutel') || s.includes('bag') || s.includes('pouch') || s.includes('sack') || s.includes('tüte') || s.includes('tuete')) {
    if (s.includes('fedex') || s.includes('fdx')) {
      return { kind: 'bag', label: 'Express Pouch', accent: '#6D28D9', fill: '#EDE9FE', stroke: '#7C3AED' };
    }
    return { kind: 'bag', label: 'Pouch / Bag', accent: '#0F766E', fill: '#CCFBF1', stroke: '#0D9488' };
  }
  if (s.includes('weiss') || s.includes('weiß') || s.includes('white')) {
    return { kind: 'white_carton', label: 'White Carton', accent: '#2563EB', fill: '#F8FAFC', stroke: '#64748B' };
  }
  if (s.includes('braun') || s.includes('brown')) {
    return { kind: 'brown_carton', label: 'Brown Carton', accent: '#78350F', fill: '#FDE68A', stroke: '#92400E' };
  }
  if (s === 'box' || s.includes('container') || s.includes('gitter')) {
    return { kind: 'heavy_box', label: 'Rigid Box', accent: '#047857', fill: '#D1FAE5', stroke: '#059669' };
  }
  return { kind: 'carton', label: 'Carton', accent: '#B45309', fill: '#FEF3C7', stroke: '#D97706' };
}

const ZERO_UUID = '00000000-0000-0000-0000-000000000000';

/**
 * Normalizes empty and legacy SQL Server all-zero root parent UUIDs to an empty string.
 */
export function normalizeParentGuid(raw?: string): string {
  const s = (raw ?? '').trim();
  if (!s || s.toLowerCase() === ZERO_UUID) return '';
  return s;
}

/**
 * Counts physical handling units / containers (`!is_part`), excluding packed-item assignment rows.
 */
export function countHandlingUnits(nodes: PackingNode[] | null | undefined): number {
  if (!nodes || nodes.length === 0) return 0;
  let count = 0;
  for (const n of nodes) {
    if (!n.is_part) count++;
  }
  return count;
}

function parsePositiveNum(raw: string | number | undefined): number {
  if (raw === undefined || raw === null) return 0;
  const n = typeof raw === 'number' ? raw : Number.parseFloat(String(raw).trim());
  return Number.isFinite(n) && n > 0 ? n : 0;
}

/**
 * Formats L × W × H dimensions in millimetres when at least one dimension is positive.
 */
export function formatDimensionsMM(
  length?: string | number,
  width?: string | number,
  height?: string | number
): string {
  const l = parsePositiveNum(length);
  const w = parsePositiveNum(width);
  const h = parsePositiveNum(height);
  if (l === 0 && w === 0 && h === 0) return '';
  return `${formatNumber(l, 0)} × ${formatNumber(w, 0)} × ${formatNumber(h, 0)} mm`;
}

/**
 * Formats a weight value in kilograms, returning an empty string when zero/absent.
 */
export function formatWeightKg(weight?: string | number): string {
  const n = parsePositiveNum(weight);
  if (n === 0) return '';
  return `${formatNumber(n, 3)} kg`;
}

/**
 * Sums gross weight across physical container nodes (in kg).
 */
export function totalGrossWeightKg(nodes: PackingNode[] | null | undefined): number {
  if (!nodes || nodes.length === 0) return 0;
  let sum = 0;
  for (const n of nodes) {
    if (!n.is_part) {
      sum += parsePositiveNum(n.gross_weight);
    }
  }
  return Math.round(sum * 1000) / 1000;
}

function comparePackingNodes(a: PackingNode, b: PackingNode): number {
  if (a.level !== b.level) return a.level - b.level;
  if (a.numeration !== b.numeration) return a.numeration - b.numeration;
  const aLabel = (a.description || a.packing_code || a.part || '').toLowerCase();
  const bLabel = (b.description || b.packing_code || b.part || '').toLowerCase();
  return aLabel.localeCompare(bLabel);
}

/**
 * Reconstructs a deterministic container tree from flat `dPacking` nodes:
 * - Physical containers (`!is_part`) are nested under their `parent_guid` container (case-insensitive).
 * - Packed-item rows (`is_part`) are attached to their enclosing container's `items` list.
 * - Any orphan packed items whose parent container is missing are returned in `orphanItems`
 *   so no database row is ever silently dropped.
 */
export function buildPackingTree(nodes: PackingNode[] | null | undefined): {
  roots: PackingTreeNode[];
  orphanItems: PackingNode[];
} {
  if (!nodes || nodes.length === 0) {
    return { roots: [], orphanItems: [] };
  }
  const sorted = [...nodes].sort(comparePackingNodes);
  const byGuid = new Map<string, PackingTreeNode>();
  const containerNodes: PackingNode[] = [];
  const itemNodes: PackingNode[] = [];

  for (const n of sorted) {
    if (n.is_part) {
      itemNodes.push(n);
    } else {
      containerNodes.push(n);
      const key = (n.guid ?? '').trim().toLowerCase();
      if (key) {
        byGuid.set(key, { node: n, containers: [], items: [] });
      }
    }
  }

  const roots: PackingTreeNode[] = [];
  for (const n of containerNodes) {
    const key = (n.guid ?? '').trim().toLowerCase();
    const entry = key ? byGuid.get(key)! : { node: n, containers: [], items: [] };
    const parentKey = normalizeParentGuid(n.parent_guid).toLowerCase();
    const parent = parentKey && parentKey !== key ? byGuid.get(parentKey) : undefined;
    if (parent) {
      parent.containers.push(entry);
    } else {
      roots.push(entry);
    }
  }

  const orphanItems: PackingNode[] = [];
  for (const item of itemNodes) {
    const parentKey = normalizeParentGuid(item.parent_guid).toLowerCase();
    const parent = parentKey ? byGuid.get(parentKey) : undefined;
    if (parent) {
      parent.items.push(item);
    } else {
      orphanItems.push(item);
    }
  }

  return { roots, orphanItems };
}
