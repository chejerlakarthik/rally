import { vi } from 'vitest';

// jsdom has no Cache Storage. This stands in for `caches` with named, empty
// caches, which is all the purge code looks at.
export function stubCacheStorage(names: string[]) {
  const present = new Set(names);
  const fake = {
    keys: vi.fn(async () => [...present]),
    delete: vi.fn(async (name: string) => present.delete(name)),
  };
  vi.stubGlobal('caches', fake);
  return { fake, names: () => [...present].sort() };
}

// localStorage is not reliably present in the jsdom test environment, so the
// tests that need it install this in-memory one. Returns the backing map.
export function stubLocalStorage(initial: Record<string, string> = {}) {
  const values = new Map(Object.entries(initial));
  Object.defineProperty(window, 'localStorage', {
    configurable: true,
    value: {
      getItem: (key: string) => values.get(key) ?? null,
      setItem: (key: string, value: string) => { values.set(key, value); },
      removeItem: (key: string) => { values.delete(key); },
    },
  });
  return values;
}
