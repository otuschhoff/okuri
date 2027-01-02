export type GUIAlign = 'left' | 'right' | 'center';
export type GUIKind =
  | 'text'
  | 'number'
  | 'bytes'
  | 'percent'
  | 'duration'
  | 'date'
  | 'status'
  | 'graph'
  | 'package'
  | 'carrier'
  | 'country';
export type GUITone = '' | 'muted' | 'emphasis' | 'info' | 'success' | 'warning' | 'critical';

export interface GUIColumn {
  key: string;
  header: string;
  align: GUIAlign;
  kind: GUIKind;
  hiddenByDefault?: boolean;
}

export interface GUITablePayload {
  version: 1;
  title: string;
  columns: GUIColumn[];
  rows: string[][] | null;
  footer?: string[];
  stats: {
    totalRows: number;
  };
  cellTones?: GUITone[][];
  cellLinks?: string[][];
  cellPackageTypes?: string[][];
}

export function filterTblxRows(payload: GUITablePayload, query: string): number[] {
  const rows = payload.rows ?? [];
  const q = query.trim().toLowerCase();
  const indices: number[] = [];
  for (let i = 0; i < rows.length; i++) {
    if (!q || rows[i].some((cell) => cell.toLowerCase().includes(q))) {
      indices.push(i);
    }
  }
  return indices;
}
