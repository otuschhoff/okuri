export interface Identity {
  subject: string;
  username: string;
  display_name?: string;
  email?: string;
  role: 'viewer' | 'operator' | 'admin' | string;
  provider: string;
  csrf_token?: string;
}

export interface Consignment {
  id: number;
  guid: string;
  company: string;
  consignment_number: number;
  consignment_date: string;
  state: 'O' | 'R' | 'S' | 'C' | 'X' | string;
  destination_country: string;
  customer_vat_number?: string;
  document_count: number;
  audit?: {
    insert_user?: string;
    change_user?: string;
    row_version?: string;
  };
}

export interface ConsignmentLog {
  id: number;
  consignment_id: number;
  date: string;
  action_type: number;
  info: string;
  additional_info?: string;
  user: string;
}

export interface CarrierEvent {
  job_id: string;
  command: string;
  carrier: string;
  consignment_id?: number;
  status: string;
  tracking_number?: string;
  error?: string;
  timestamp: string;
}

export interface TableVerifyResult {
  table_name: string;
  source_rows: number;
  target_rows: number;
  matched: boolean;
  mismatch_reason?: string;
}

export interface VerifyReport {
  tables: TableVerifyResult[];
  all_matched: boolean;
  total_source_rows: number;
  total_target_rows: number;
  checked_at: string;
}

export interface JobStatus {
  name: string;
  interval: number;
  last_run?: string;
  last_error?: string;
  run_count: number;
  panic_count: number;
}

let csrfToken = '';

export function setCSRFToken(tok: string | undefined): void {
  csrfToken = tok ?? '';
}

export async function apiRequest<T>(
  path: string,
  init: RequestInit = {}
): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  const method = (init.method ?? 'GET').toUpperCase();
  if (method !== 'GET' && method !== 'HEAD' && csrfToken) {
    headers.set('X-CSRF-Token', csrfToken);
  }
  const resp = await fetch(path, {
    ...init,
    headers,
    credentials: 'same-origin'
  });
  if (!resp.ok) {
    let msg = `HTTP ${resp.status}`;
    try {
      const errBody = (await resp.json()) as { error?: string };
      if (errBody.error) msg = errBody.error;
    } catch {
      // Fallback to HTTP status.
    }
    throw new Error(msg);
  }
  if (resp.status === 204) {
    return undefined as T;
  }
  return (await resp.json()) as T;
}
