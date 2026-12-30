import { describe, expect, it, vi } from 'vitest';
import { apiRequest, setCSRFToken } from './api';

describe('apiRequest', () => {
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
});
