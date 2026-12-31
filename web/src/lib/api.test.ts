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
