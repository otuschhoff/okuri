import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  apiRequest,
  AuthExpiredError,
  configureAuthRecovery,
  setAuthSessionActive,
  setCSRFToken
} from './api';

describe('apiRequest', () => {
  afterEach(() => {
    setAuthSessionActive(false);
    setCSRFToken('');
    configureAuthRecovery({});
    vi.unstubAllGlobals();
  });

  it('attaches X-CSRF-Token on mutating requests', async () => {
    setCSRFToken('tok-123');
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      json: async () => ({ status: 'ok' })
    });
    vi.stubGlobal('fetch', fetchMock);

    const res = await apiRequest<{ status: string }>('/api/consignments', {
      method: 'POST',
      body: JSON.stringify({ company: '01' })
    });

    expect(res.status).toBe('ok');
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    const headers = init.headers as Headers;
    expect(headers.get('X-CSRF-Token')).toBe('tok-123');
    expect(headers.get('Content-Type')).toBe('application/json');
  });

  it('throws server error message on non-2xx responses', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: false,
        status: 403,
        json: async () => ({ error: 'insufficient role' })
      })
    );

    await expect(apiRequest('/api/migrate/cutover', { method: 'POST' })).rejects.toThrow(
      'insufficient role'
    );
  });

  it('auto-relogins via /auth/negotiate on unexpected 401 and replays request with refreshed CSRF token', async () => {
    setAuthSessionActive(true, 'spnego');
    setCSRFToken('stale-csrf');
    const onRecovered = vi.fn();
    configureAuthRecovery({ onRecovered });

    let apiCalls = 0;
    const fetchMock = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === '/auth/negotiate') {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            subject: 'u1',
            username: 'alice',
            role: 'admin',
            provider: 'spnego',
            csrf_token: 'fresh-csrf'
          })
        };
      }
      apiCalls++;
      if (apiCalls === 1) {
        return {
          ok: false,
          status: 401,
          json: async () => ({ error: 'authentication required' })
        };
      }
      const hdrs = init?.headers as Headers;
      expect(hdrs.get('X-CSRF-Token')).toBe('fresh-csrf');
      return {
        ok: true,
        status: 200,
        json: async () => ({ saved: true })
      };
    });
    vi.stubGlobal('fetch', fetchMock);

    const out = await apiRequest<{ saved: boolean }>('/api/customers', {
      method: 'POST',
      body: JSON.stringify({ name: 'Acme' })
    });

    expect(out.saved).toBe(true);
    expect(onRecovered).toHaveBeenCalledTimes(1);
    expect(onRecovered.mock.calls[0][0].username).toBe('alice');
    expect(apiCalls).toBe(2);
  });

  it('deduplicates concurrent 401 auto-relogin attempts into a single /auth/negotiate call', async () => {
    setAuthSessionActive(true, 'spnego');
    let negotiateCalls = 0;
    let recovered = false;

    const fetchMock = vi.fn().mockImplementation(async (url: string) => {
      if (url === '/auth/negotiate') {
        negotiateCalls++;
        await new Promise((r) => setTimeout(r, 10));
        recovered = true;
        return {
          ok: true,
          status: 200,
          json: async () => ({
            subject: 'u1',
            username: 'bob',
            role: 'viewer',
            provider: 'spnego',
            csrf_token: 'tok-new'
          })
        };
      }
      if (!recovered) {
        return { ok: false, status: 401, json: async () => ({ error: 'unauthorized' }) };
      }
      return { ok: true, status: 200, json: async () => ({ url }) };
    });
    vi.stubGlobal('fetch', fetchMock);

    const results = await Promise.all([
      apiRequest<{ url: string }>('/api/consignments/1'),
      apiRequest<{ url: string }>('/api/consignments/1/documents'),
      apiRequest<{ url: string }>('/api/archive/blobs')
    ]);

    expect(negotiateCalls).toBe(1);
    expect(results.map((r) => r.url)).toEqual([
      '/api/consignments/1',
      '/api/consignments/1/documents',
      '/api/archive/blobs'
    ]);
  });

  it('invokes onFailed with helpful guidance and throws AuthExpiredError when auto-relogin fails', async () => {
    setAuthSessionActive(true, 'oidc');
    const onFailed = vi.fn();
    configureAuthRecovery({ onFailed });

    const fetchMock = vi.fn().mockImplementation(async (url: string) => {
      if (url === '/auth/negotiate') {
        return {
          ok: false,
          status: 401,
          text: async () => 'negotiate required'
        };
      }
      return {
        ok: false,
        status: 401,
        json: async () => ({ error: 'authentication required' })
      };
    });
    vi.stubGlobal('fetch', fetchMock);

    await expect(apiRequest('/api/consignments')).rejects.toBeInstanceOf(AuthExpiredError);
    expect(onFailed).toHaveBeenCalledTimes(1);
    expect(onFailed.mock.calls[0][0].lastProvider).toBe('oidc');
    expect(onFailed.mock.calls[0][0].reason).toContain('Microsoft Entra ID');
  });

  it('does not attempt auto-relogin when no session is active or skipAuthRecovery is set', async () => {
    setAuthSessionActive(false);
    const fetchMock = vi.fn().mockResolvedValue({
      ok: false,
      status: 401,
      json: async () => ({ error: 'authentication required' })
    });
    vi.stubGlobal('fetch', fetchMock);

    await expect(apiRequest('/api/me', { skipAuthRecovery: true })).rejects.toThrow(
      'authentication required'
    );
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0][0]).toBe('/api/me');
  });
});
