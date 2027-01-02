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
  effective_state?: string;
  destination_country: string;
  customer_vat_number?: string;
  document_count: number;
  recipient_id?: number;
  recipient_name?: string;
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
let authSessionActive = false;
let lastAuthProvider = '';

export function setCSRFToken(tok: string | undefined): void {
  csrfToken = tok ?? '';
}

export function setAuthSessionActive(active: boolean, provider = ''): void {
  authSessionActive = active;
  if (active && provider) {
    lastAuthProvider = provider;
  } else if (!active) {
    lastAuthProvider = '';
  }
}

export interface AuthRecoveryFailure {
  reason: string;
  status: number;
  lastProvider: string;
}

export interface AuthRecoveryHandlers {
  onRecovered?: (identity: Identity) => void;
  onFailed?: (failure: AuthRecoveryFailure) => void;
}

let recoveryHandlers: AuthRecoveryHandlers = {};
let inFlightRecovery: Promise<Identity | null> | null = null;

export function configureAuthRecovery(handlers: AuthRecoveryHandlers): void {
  recoveryHandlers = handlers;
}

export class AuthExpiredError extends Error {
  readonly status: number;
  readonly recoveryReason: string;

  constructor(message: string, status: number, recoveryReason: string) {
    super(message);
    this.name = 'AuthExpiredError';
    this.status = status;
    this.recoveryReason = recoveryReason;
  }
}

export interface ApiRequestOptions extends RequestInit {
  /** Skip automatic 401 re-authentication (e.g. initial /api/me boot check). */
  skipAuthRecovery?: boolean;
}

export interface ApiResponseWithMeta<T> {
  data: T;
  totalCount?: number;
  filteredCount?: number;
}

function describeNegotiateFailure(status: number, bodyText: string, provider: string): string {
  const lower = bodyText.toLowerCase();
  if (status === 0) {
    return 'Could not reach the server to renew your session. If the service is restarting, wait a few seconds and retry.';
  }
  if (status === 502 || status === 503 || status === 504) {
    return 'The server is temporarily unavailable or finishing a restart. Wait a moment and retry, or sign in again.';
  }
  if (status === 401) {
    if (provider === 'oidc') {
      return 'Your Microsoft Entra ID session expired (the server may have restarted), and automatic Windows/Kerberos SSO is not available in this browser.';
    }
    if (lower.includes('invalid') || lower.includes('expired')) {
      return 'Your Windows/Kerberos ticket is invalid or expired. Renew your ticket (kinit) or sign in with Microsoft Entra ID.';
    }
    return 'Automatic Windows/Kerberos SSO did not provide a valid ticket. Retry SSO or sign in with Microsoft Entra ID.';
  }
  if (status === 403) {
    return 'Your account is no longer authorized for this session. Sign in again or contact an administrator.';
  }
  return `Automatic re-login failed (HTTP ${status}). Choose a sign-in option below to continue.`;
}

/**
 * Attempts a single-flight silent re-authentication via Kerberos/SPNEGO (`/auth/negotiate`).
 * Concurrent 401 callers share the same in-flight promise so only one negotiate round-trip fires.
 */
export async function attemptAutoRelogin(): Promise<Identity | null> {
  if (inFlightRecovery) {
    return inFlightRecovery;
  }
  inFlightRecovery = (async () => {
    try {
      const resp = await fetch('/auth/negotiate', {
        method: 'GET',
        headers: { Accept: 'application/json' },
        credentials: 'include'
      });
      if (resp.ok) {
        const id = (await resp.json()) as Identity;
        setCSRFToken(id.csrf_token);
        setAuthSessionActive(true, id.provider || lastAuthProvider);
        recoveryHandlers.onRecovered?.(id);
        return id;
      }
      const bodyText = typeof resp.text === 'function' ? (await resp.text()).trim() : '';
      const reason = describeNegotiateFailure(resp.status, bodyText, lastAuthProvider);
      recoveryHandlers.onFailed?.({
        reason,
        status: resp.status,
        lastProvider: lastAuthProvider
      });
      return null;
    } catch {
      const reason = describeNegotiateFailure(0, '', lastAuthProvider);
      recoveryHandlers.onFailed?.({
        reason,
        status: 0,
        lastProvider: lastAuthProvider
      });
      return null;
    } finally {
      inFlightRecovery = null;
    }
  })();
  return inFlightRecovery;
}

function parseCountHeader(headers: Headers | undefined, name: string): number | undefined {
  if (!headers || typeof headers.get !== 'function') return undefined;
  const raw = headers.get(name);
  if (raw === null) return undefined;
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : undefined;
}

function buildRequestHeaders(init: RequestInit): Headers {
  const headers = new Headers(init.headers);
  if (init.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  const method = (init.method ?? 'GET').toUpperCase();
  if (method !== 'GET' && method !== 'HEAD' && csrfToken) {
    headers.set('X-CSRF-Token', csrfToken);
  }
  return headers;
}

async function readErrorMessage(resp: Response): Promise<string> {
  let msg = `HTTP ${resp.status}`;
  try {
    const errBody = (await resp.json()) as { error?: string };
    if (errBody.error) msg = errBody.error;
  } catch {
    // Fallback to HTTP status.
  }
  return msg;
}

export async function apiRequestWithMeta<T>(
  path: string,
  init: ApiRequestOptions = {}
): Promise<ApiResponseWithMeta<T>> {
  const { skipAuthRecovery = false, ...fetchInit } = init;

  const execute = () =>
    fetch(path, {
      ...fetchInit,
      headers: buildRequestHeaders(fetchInit),
      credentials: 'same-origin'
    });

  let resp = await execute();

  // If the user has an active session and hits an unexpected 401 (e.g. backend restart
  // cleared the in-memory session store), silently try auto-re-login once and replay.
  if (resp.status === 401 && authSessionActive && !skipAuthRecovery && !path.startsWith('/auth/')) {
    const recovered = await attemptAutoRelogin();
    if (recovered) {
      resp = await execute();
    } else {
      const msg = await readErrorMessage(resp);
      throw new AuthExpiredError(
        msg,
        401,
        'Session expired and automatic re-login did not succeed.'
      );
    }
  }

  if (!resp.ok) {
    const msg = await readErrorMessage(resp);
    throw new Error(msg);
  }
  const totalCount = parseCountHeader(resp.headers, 'X-Total-Count');
  const filteredCount = parseCountHeader(resp.headers, 'X-Filtered-Count');
  if (resp.status === 204) {
    return { data: undefined as T, totalCount, filteredCount };
  }
  return {
    data: (await resp.json()) as T,
    totalCount,
    filteredCount
  };
}

export async function apiRequest<T>(
  path: string,
  init: ApiRequestOptions = {}
): Promise<T> {
  const { data } = await apiRequestWithMeta<T>(path, init);
  return data;
}
