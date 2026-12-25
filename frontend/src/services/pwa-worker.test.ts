// @vitest-environment node
import { mkdtempSync, readFileSync, readdirSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { runInNewContext } from 'node:vm';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { build } from 'vite';

// KAR-11: the service worker must never keep an API reply. An earlier version
// stored them in one `api-cache` shared by every account on the device. These
// checks read the worker that the production config really generates, so a
// runtime caching rule added to vite.config.ts fails here.
const root = fileURLToPath(new URL('../..', import.meta.url));
let outDir = '';
let worker = '';
let workerFiles = '';

beforeAll(async () => {
  outDir = mkdtempSync(join(tmpdir(), 'rally-sw-'));
  // The PWA plugin emits the minified production worker only under this
  // NODE_ENV. Vitest sets it to "test", so set it for the build alone.
  const nodeEnv = process.env.NODE_ENV;
  process.env.NODE_ENV = 'production';
  try {
    await build({ root, configFile: join(root, 'vite.config.ts'), mode: 'production', logLevel: 'silent', build: { outDir, emptyOutDir: true } });
  } finally {
    process.env.NODE_ENV = nodeEnv;
  }
  worker = readFileSync(join(outDir, 'sw.js'), 'utf8');
  workerFiles = readdirSync(outDir).filter((name) => /^(sw|workbox-.*)\.js$/.test(name))
    .map((name) => readFileSync(join(outDir, name), 'utf8')).join('\n');
}, 120_000);

afterAll(() => { if (outDir) rmSync(outDir, { recursive: true, force: true }); });

describe('generated service worker', () => {
  it('routes only app navigation, and never a path under /api', () => {
    const routes = worker.match(/registerRoute\(/g) ?? [];
    expect(routes).toHaveLength(1);
    expect(worker.includes('registerRoute(new e.NavigationRoute(e.createHandlerBoundToURL("index.html"),{denylist:[/^\\/api(?:[/?]|$)/]}))')).toBe(true);
  });

  it('has no runtime caching strategy, response cache or request queue', () => {
    // Workbox exports each strategy under its own name, minified or not.
    const strategies = ['NetworkFirst', 'StaleWhileRevalidate', 'CacheFirst', 'CacheOnly', 'NetworkOnly',
      'ExpirationPlugin', 'CacheableResponsePlugin', 'BackgroundSync', 'workbox-background-sync', '"sync"'];
    expect(strategies.filter((name) => workerFiles.includes(name))).toEqual([]);
    // The worker entry holds the configuration: no named cache, no API host.
    expect(['cacheName', 'urlPattern', 'plugins', 'run.app'].filter((text) => worker.includes(text))).toEqual([]);
  });

  it('precaches only the static app shell', () => {
    const urls = [...worker.matchAll(/\{url:"([^"]+)",revision:/g)].map((match) => match[1]);
    expect(urls).toContain('index.html');
    const shell = /^(index\.html|registerSW\.js|purge-api-cache\.js|firebase-messaging-sw\.js|badminton\.svg|icons\/[\w-]+\.svg|assets\/[\w.-]+\.(js|css))$/;
    expect(urls.filter((url) => !shell.test(url))).toEqual([]);
  });

  it('loads the script that removes the old API cache when the worker is upgraded', async () => {
    expect(worker.includes('importScripts("purge-api-cache.js")')).toBe(true);
    const handlers: Record<string, (event: { waitUntil: (work: Promise<unknown>) => void }) => void> = {};
    const remove = vi.fn(async () => true);
    runInNewContext(readFileSync(join(outDir, 'purge-api-cache.js'), 'utf8'), {
      self: { addEventListener: (name: string, handler: (typeof handlers)[string]) => { handlers[name] = handler; } },
      caches: { delete: remove },
    });
    let work: Promise<unknown> | undefined;
    handlers.activate({ waitUntil: (promise) => { work = promise; } });
    await work;
    expect(remove.mock.calls).toEqual([['api-cache']]);
  });
});
