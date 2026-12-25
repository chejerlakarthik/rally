// KAR-11: nothing saved for one member may be shown to the next person who
// uses this device. The app keeps no copy of API data today: the service worker
// has no runtime cache and the server sends Cache-Control: no-store. This
// module removes what an older worker left behind, and anything a later change
// may add, on logout and when a different account signs in.

// The Auth0 subject whose data may be in the response caches. Removed on logout.
const OWNER_KEY = 'rally:member-data-owner';

// Workbox keeps the static app shell here. It holds no member data and the app
// needs it to start offline, so it is the only cache that survives a purge.
const APP_SHELL_CACHE_PREFIX = 'workbox-precache';

// Every other cache goes, whatever its name, so a response cache added later is
// purged without a change here. `api-cache` from the old worker is one of them.
async function deleteResponseCaches(): Promise<void> {
  const names = await caches.keys();
  await Promise.all(names.filter((name) => !name.startsWith(APP_SHELL_CACHE_PREFIX)).map((name) => caches.delete(name)));
}

// Sign-in and logout both wait for the purge, so it must end. A Cache Storage
// call that never settles is treated as a failed purge after this long.
const PURGE_TIMEOUT_MS = 3000;

async function purgeResponseCaches(): Promise<void> {
  if (typeof caches === 'undefined') return;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const timeout = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error('Cache Storage did not answer in time')), PURGE_TIMEOUT_MS);
  });
  try {
    await Promise.race([deleteResponseCaches(), timeout]);
  } finally {
    clearTimeout(timer);
  }
}

function readOwner(): string | null {
  try { return window.localStorage.getItem(OWNER_KEY); } catch { return null; }
}

function writeOwner(sub: string | null): void {
  try {
    if (sub === null) window.localStorage.removeItem(OWNER_KEY);
    else window.localStorage.setItem(OWNER_KEY, sub);
  } catch {
    // Without storage the owner stays unknown, and the next sign-in purges again.
  }
}

/**
 * Call on logout, before the page leaves for Auth0. It never rejects, so a
 * storage failure cannot stop a member from signing out.
 *
 * Deliberately left in place, because none of it is a copy of member data from
 * the API: the theme (`rally-theme`), this browser's push identity
 * (`rally:push-installation:v2`, which the next sign-in needs to retire the
 * previous member's device on the server), the per-member push prompt
 * dismissal time, and a pending announcement in sessionStorage (its unsent text
 * and retry ID, kept so a retry cannot publish twice; it ends with the tab).
 */
export async function clearMemberData(): Promise<void> {
  writeOwner(null);
  try {
    await purgeResponseCaches();
  } catch (error) {
    console.error('Failed to remove saved responses on logout:', error);
  }
}

/**
 * Call when an account has signed in, before any of its screens render. A
 * different or unknown previous owner means the caches may hold another
 * member's replies, so they are removed first. It never rejects. If the purge
 * fails, no owner is recorded and the next sign-in tries again.
 */
export async function claimDeviceForMember(sub: string): Promise<void> {
  if (readOwner() === sub) return;
  writeOwner(null);
  try {
    await purgeResponseCaches();
  } catch (error) {
    console.error('Failed to remove the previous account’s saved responses:', error);
    return;
  }
  writeOwner(sub);
}
