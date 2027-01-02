import { describe, expect, it } from 'vitest';
import {
  buildPackingTree,
  classifyPackageType,
  countHandlingUnits,
  formatDimensionsMM,
  formatWeightKg,
  normalizeParentGuid,
  totalGrossWeightKg,
  type PackingNode
} from './packing';

function makeNode(overrides: Partial<PackingNode>): PackingNode {
  return {
    guid: 'n-1',
    company: '318',
    owner_guid: 'owner-1',
    level: 0,
    packing_code: 'Karton',
    numeration: 1,
    is_part: false,
    quantity: '0',
    count: 1,
    gross_weight: '1.2',
    ...overrides
  };
}

describe('packing helpers', () => {
  it('normalizes empty and legacy SQL Server all-zero parent UUIDs', () => {
    expect(normalizeParentGuid(undefined)).toBe('');
    expect(normalizeParentGuid('')).toBe('');
    expect(normalizeParentGuid('00000000-0000-0000-0000-000000000000')).toBe('');
    expect(normalizeParentGuid('  00000000-0000-0000-0000-000000000000  ')).toBe('');
    expect(normalizeParentGuid('ABCD-1234')).toBe('ABCD-1234');
  });

  it('counts only physical containers and excludes packed-item rows', () => {
    expect(countHandlingUnits([])).toBe(0);
    expect(countHandlingUnits(null)).toBe(0);
    const nodes: PackingNode[] = [
      makeNode({ guid: 'box-1', is_part: false }),
      makeNode({ guid: 'part-1', is_part: true, parent_guid: 'box-1', level: 1, packing_code: '', part: 'SC1721' }),
      makeNode({ guid: 'part-2', is_part: true, parent_guid: 'box-1', level: 1, packing_code: '', part: 'CABLE' })
    ];
    expect(countHandlingUnits(nodes)).toBe(1);
  });

  it('formats dimensions and weights cleanly and omits zero values', () => {
    expect(formatDimensionsMM('450.00', '440.00', '420.00')).toBe('450 × 440 × 420 mm');
    expect(formatDimensionsMM('0', '0', '0')).toBe('');
    expect(formatDimensionsMM(undefined, undefined, undefined)).toBe('');
    expect(formatWeightKg('1.2000')).toBe('1.2 kg');
    expect(formatWeightKg('0.0000')).toBe('');
  });

  it('sums gross weight across containers only', () => {
    const nodes: PackingNode[] = [
      makeNode({ guid: 'b1', is_part: false, gross_weight: '1.2' }),
      makeNode({ guid: 'b2', is_part: false, gross_weight: '0.5805' }),
      makeNode({ guid: 'p1', is_part: true, gross_weight: '99.0' })
    ];
    expect(totalGrossWeightKg(nodes)).toBe(1.781);
  });

  it('reconstructs multi-level pallet -> carton -> item trees with case-insensitive GUID links', () => {
    const nodes: PackingNode[] = [
      makeNode({
        guid: 'PALLET-1',
        parent_guid: '00000000-0000-0000-0000-000000000000',
        level: 0,
        numeration: 1,
        packing_code: 'Palette'
      }),
      makeNode({
        guid: 'CARTON-2',
        parent_guid: 'pallet-1',
        level: 1,
        numeration: 2,
        packing_code: 'Karton',
        description: 'Karton 2'
      }),
      makeNode({
        guid: 'CARTON-1',
        parent_guid: 'pallet-1',
        level: 1,
        numeration: 1,
        packing_code: 'Karton',
        description: 'Karton 1'
      }),
      makeNode({
        guid: 'ITEM-1',
        parent_guid: 'carton-1',
        level: 2,
        numeration: 1,
        is_part: true,
        packing_code: '',
        part: 'SW-DSX-SUITE',
        quantity: '1'
      }),
      makeNode({
        guid: 'ORPHAN-1',
        parent_guid: 'missing-box',
        level: 1,
        numeration: 9,
        is_part: true,
        packing_code: '',
        part: 'LOOSE-PART',
        quantity: '5'
      })
    ];

    const { roots, orphanItems } = buildPackingTree(nodes);
    expect(roots).toHaveLength(1);
    expect(roots[0].node.guid).toBe('PALLET-1');
    expect(roots[0].containers.map((c) => c.node.guid)).toEqual(['CARTON-1', 'CARTON-2']);
    expect(roots[0].containers[0].items.map((i) => i.part)).toEqual(['SW-DSX-SUITE']);
    expect(orphanItems.map((i) => i.part)).toEqual(['LOOSE-PART']);
  });

  it('classifies packaging types into representative icon categories and colors', () => {
    expect(classifyPackageType('Karton blau ESD gros').kind).toBe('esd_carton');
    expect(classifyPackageType('Umschlag DHL').kind).toBe('envelope');
    expect(classifyPackageType('FedEx Umschlag').accent).toBe('#6D28D9');
    expect(classifyPackageType('FedEx Beutel').kind).toBe('bag');
    expect(classifyPackageType('Beutel').kind).toBe('bag');
    expect(classifyPackageType('Palette').kind).toBe('pallet');
    expect(classifyPackageType('Mini Palette').kind).toBe('pallet');
    expect(classifyPackageType('Kiste').kind).toBe('crate');
    expect(classifyPackageType('Rollkoffer').kind).toBe('case');
    expect(classifyPackageType('Karton Weiss').kind).toBe('white_carton');
    expect(classifyPackageType('Karton braun').kind).toBe('brown_carton');
    expect(classifyPackageType('Box').kind).toBe('heavy_box');
    expect(classifyPackageType('Karton').kind).toBe('carton');
  });
});
