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
