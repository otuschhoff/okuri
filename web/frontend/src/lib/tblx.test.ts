import { describe, expect, it } from 'vitest';
import { filterTblxRows, type GUITablePayload } from './tblx';

describe('tblx GUI payload filtering', () => {
  const sample: GUITablePayload = {
    version: 1,
    title: 'Migration Verification Report',
    columns: [
      { key: 'table', header: 'Table', align: 'left', kind: 'text' },
      { key: 'status', header: 'Status', align: 'left', kind: 'status' }
    ],
    rows: [
      ['dConsignment', 'MATCHED'],
      ['bPart', 'MISMATCH']
    ],
    stats: { totalRows: 2 }
  };

  it('returns all row indices when query is blank', () => {
    expect(filterTblxRows(sample, '')).toEqual([0, 1]);
  });

  it('filters case-insensitively across all cells', () => {
    expect(filterTblxRows(sample, 'mismatch')).toEqual([1]);
    expect(filterTblxRows(sample, 'CONSIGNMENT')).toEqual([0]);
    expect(filterTblxRows(sample, 'absent')).toEqual([]);
  });
});
