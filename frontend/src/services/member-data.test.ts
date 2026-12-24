import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { claimDeviceForMember, clearMemberData } from './member-data';
import { stubCacheStorage, stubLocalStorage } from '../test/fake-browser-storage';

const SHELL = 'workbox-precache-v2-https://rally.test/';
const OWNER_KEY = 'rally:member-data-owner';

// What must survive: the offline app shell and the settings of this device.
const devicePreferences: Record<string, string> = {
  'rally-theme': 'light',
  'rally:push-installation:v2': JSON.stringify({ owner: 'member-a', installation: 'i-1', secret: 's-1', disabled: false }),
  'rally:push-prompt-dismissed:member-a': '1700000000000',
};

function expectDevicePreferencesKept() {
  for (const [key, value] of Object.entries(devicePreferences)) {
    expect(localStorage.getItem(key)).toBe(value);
  }
}

describe('member data on this device', () => {
  beforeEach(() => {
    stubLocalStorage(devicePreferences);
  });
  afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

  it('removes every response cache on logout and keeps the app shell and device preferences', async () => {
    const cacheStorage = stubCacheStorage(['api-cache', SHELL, 'some-later-runtime-cache']);
    localStorage.setItem(OWNER_KEY, 'google-oauth2|a');

    await clearMemberData();

    expect(cacheStorage.names()).toEqual([SHELL]);
    expect(localStorage.getItem(OWNER_KEY)).toBeNull();
    expectDevicePreferencesKept();
  });

  it('removes the previous member’s caches when a different account signs in', async () => {
    const cacheStorage = stubCacheStorage(['api-cache', SHELL]);
    localStorage.setItem(OWNER_KEY, 'google-oauth2|a');

    await claimDeviceForMember('google-oauth2|b');

    expect(cacheStorage.names()).toEqual([SHELL]);
    expect(localStorage.getItem(OWNER_KEY)).toBe('google-oauth2|b');
    expectDevicePreferencesKept();
  });

  it('purges when the previous owner is unknown, such as the first run after an upgrade', async () => {
    const cacheStorage = stubCacheStorage(['api-cache', SHELL]);

    await claimDeviceForMember('google-oauth2|a');

    expect(cacheStorage.names()).toEqual([SHELL]);
    expect(localStorage.getItem(OWNER_KEY)).toBe('google-oauth2|a');
  });

  it('does nothing when the same account signs in again', async () => {
    const cacheStorage = stubCacheStorage([SHELL]);
    localStorage.setItem(OWNER_KEY, 'google-oauth2|a');

    await claimDeviceForMember('google-oauth2|a');

    expect(cacheStorage.fake.keys).not.toHaveBeenCalled();
    expect(cacheStorage.fake.delete).not.toHaveBeenCalled();
  });

  it('does not record the new owner when the purge fails, so the next sign-in tries again', async () => {
    const cacheStorage = stubCacheStorage(['api-cache', SHELL]);
    cacheStorage.fake.delete.mockRejectedValueOnce(new Error('storage busy'));
    vi.spyOn(console, 'error').mockImplementation(() => {});
    localStorage.setItem(OWNER_KEY, 'google-oauth2|a');

    await expect(claimDeviceForMember('google-oauth2|b')).resolves.toBeUndefined();
    expect(localStorage.getItem(OWNER_KEY)).toBeNull();

    await claimDeviceForMember('google-oauth2|b');
    expect(cacheStorage.names()).toEqual([SHELL]);
    expect(localStorage.getItem(OWNER_KEY)).toBe('google-oauth2|b');
  });

  it('works in a browser without Cache Storage', async () => {
    await expect(clearMemberData()).resolves.toBeUndefined();
    await claimDeviceForMember('google-oauth2|a');
    expect(localStorage.getItem(OWNER_KEY)).toBe('google-oauth2|a');
  });

  it('does not wait forever when Cache Storage never answers', async () => {
    vi.useFakeTimers();
    try {
      vi.stubGlobal('caches', { keys: () => new Promise<string[]>(() => {}), delete: vi.fn() });
      vi.spyOn(console, 'error').mockImplementation(() => {});
      localStorage.setItem(OWNER_KEY, 'google-oauth2|a');

      const loggedOut = clearMemberData();
      await vi.advanceTimersByTimeAsync(3000);
      await expect(loggedOut).resolves.toBeUndefined();
      expect(localStorage.getItem(OWNER_KEY)).toBeNull();

      const claimed = claimDeviceForMember('google-oauth2|b');
      await vi.advanceTimersByTimeAsync(3000);
      await expect(claimed).resolves.toBeUndefined();
      // The purge did not finish, so no owner is recorded and the next sign-in tries again.
      expect(localStorage.getItem(OWNER_KEY)).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});
