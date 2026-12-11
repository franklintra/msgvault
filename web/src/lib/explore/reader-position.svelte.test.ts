import { beforeEach, describe, expect, it, vi } from 'vitest';

const KEY = 'msgvault.reading-pane.position';

async function load() {
  vi.resetModules();
  return (await import('./reader-position.svelte')).readerPosition;
}

describe('readerPosition', () => {
  beforeEach(() => localStorage.clear());

  it('opens beside the list and remembers a move below across page loads', async () => {
    const first = await load();
    expect(first.value).toBe('right');
    first.set('below');
    expect(first.value).toBe('below');
    expect(localStorage.getItem(KEY)).toBe('below');
    expect((await load()).value).toBe('below');
  });

});
