import { afterEach, describe, expect, it, vi } from 'vitest';
import { api } from './api';

afterEach(() => vi.unstubAllGlobals());

describe('listPacks', () => {
  it('returns the registry keys in server order', async () => {
    const fetchMock = vi.fn(async () =>
      Response.json({ packs: [{ key: 'all', title: 'Unrestricted' }, { key: 'bank-sync', title: 'Bank' }] }),
    );
    vi.stubGlobal('fetch', fetchMock);

    expect(await api.listPacks()).toEqual(['all', 'bank-sync']);
    expect(fetchMock).toHaveBeenCalledWith('/v1/packs', expect.objectContaining({ method: 'GET' }));
  });
});

describe('api.revokeToken', () => {
  it('posts to the token revoke endpoint with an encoded token id', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ revoked: true, id: 'token/id' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    vi.stubGlobal('fetch', fetchMock);

    await api.revokeToken('token/id');

    expect(fetchMock).toHaveBeenCalledWith('/v1/tokens/token%2Fid/revoke', {
      method: 'POST',
      headers: { Accept: 'application/json' },
      body: undefined,
      signal: undefined,
    });
  });
});
