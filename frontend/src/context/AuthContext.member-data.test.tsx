import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { AuthProvider } from './AuthContext';
import { useAuth } from './useAuth';
import { useAuth0 } from '@auth0/auth0-react';
import { api } from '../services/api';
import { preparePushAccount } from '../services/push-device';
import { stubCacheStorage, stubLocalStorage } from '../test/fake-browser-storage';

// KAR-11: nothing saved for one member may be left on the device for the next.
// The purge code itself is real here; only Auth0, the API and push are faked.
vi.mock('../services/push-device', () => ({ preparePushAccount: vi.fn(async () => {}) }));
vi.mock('@auth0/auth0-react', () => ({ useAuth0: vi.fn() }));
vi.mock('../services/api', () => ({ api: { setAccessToken: vi.fn(), authCallback: vi.fn(), getMe: vi.fn() } }));

const SHELL = 'workbox-precache-v2-https://rally.test/';
const OWNER_KEY = 'rally:member-data-owner';

function Consumer() {
  const { user, isLoading, logout } = useAuth();
  if (isLoading) return <div>Loading</div>;
  return <div><div>User: {user?.name ?? 'None'}</div><button onClick={logout}>Sign out</button></div>;
}

function signedInAs(sub: string, name: string) {
  const auth0Logout = vi.fn();
  vi.mocked(useAuth0).mockReturnValue({
    isAuthenticated: true, isLoading: false, user: { sub, name },
    loginWithRedirect: vi.fn(), logout: auth0Logout, getAccessTokenSilently: vi.fn(async () => 'token'),
  } as unknown as ReturnType<typeof useAuth0>);
  vi.mocked(api.authCallback).mockResolvedValue({
    user: { id: `member-${name}`, name, membership_status: 'approved', role: 'player' } as never, is_new: false,
  });
  return auth0Logout;
}

beforeEach(() => {
  vi.clearAllMocks();
  stubLocalStorage({ 'rally-theme': 'light', 'rally:push-installation:v2': '{"owner":"member-A"}' });
});
afterEach(() => vi.unstubAllGlobals());

it('purges the previous member’s saved responses before a different account is shown', async () => {
  const cacheStorage = stubCacheStorage(['api-cache', SHELL]);
  localStorage.setItem(OWNER_KEY, 'google-oauth2|a');
  signedInAs('google-oauth2|b', 'B');
  // The purge must be complete before member B's profile reaches the screen.
  let cachesWhenShown: string[] = [];
  const shown = vi.mocked(preparePushAccount).mockImplementationOnce(async () => { cachesWhenShown = cacheStorage.names(); });

  render(<AuthProvider><Consumer /></AuthProvider>);

  expect(await screen.findByText('User: B')).toBeInTheDocument();
  expect(shown).toHaveBeenCalled();
  expect(cachesWhenShown).toEqual([SHELL]);
  expect(cacheStorage.names()).toEqual([SHELL]);
  expect(localStorage.getItem(OWNER_KEY)).toBe('google-oauth2|b');
  expect(localStorage.getItem('rally-theme')).toBe('light');
  expect(localStorage.getItem('rally:push-installation:v2')).toBe('{"owner":"member-A"}');
});

it('leaves the caches alone when the same account returns', async () => {
  const cacheStorage = stubCacheStorage([SHELL]);
  localStorage.setItem(OWNER_KEY, 'google-oauth2|a');
  signedInAs('google-oauth2|a', 'A');

  render(<AuthProvider><Consumer /></AuthProvider>);

  expect(await screen.findByText('User: A')).toBeInTheDocument();
  expect(cacheStorage.fake.delete).not.toHaveBeenCalled();
});

it('purges saved responses on logout before leaving for Auth0, and keeps the app shell', async () => {
  const cacheStorage = stubCacheStorage([SHELL]);
  localStorage.setItem(OWNER_KEY, 'google-oauth2|a');
  const auth0Logout = signedInAs('google-oauth2|a', 'A');
  render(<AuthProvider><Consumer /></AuthProvider>);
  await screen.findByText('User: A');
  // A cache written while A was signed in, by this or any later worker.
  cacheStorage.fake.keys.mockResolvedValueOnce(['api-cache', SHELL]);
  let purgedBeforeRedirect = false;
  auth0Logout.mockImplementation(() => { purgedBeforeRedirect = cacheStorage.fake.delete.mock.calls.some(([name]) => name === 'api-cache'); });

  await userEvent.click(screen.getByRole('button', { name: 'Sign out' }));

  await vi.waitFor(() => expect(auth0Logout).toHaveBeenCalledWith({ logoutParams: { returnTo: window.location.origin } }));
  expect(purgedBeforeRedirect).toBe(true);
  expect(cacheStorage.fake.delete).not.toHaveBeenCalledWith(SHELL);
  expect(localStorage.getItem(OWNER_KEY)).toBeNull();
  expect(localStorage.getItem('rally-theme')).toBe('light');
  expect(localStorage.getItem('rally:push-installation:v2')).toBe('{"owner":"member-A"}');
});

it('still signs out when the purge fails', async () => {
  const cacheStorage = stubCacheStorage(['api-cache', SHELL]);
  localStorage.setItem(OWNER_KEY, 'google-oauth2|a');
  const auth0Logout = signedInAs('google-oauth2|a', 'A');
  vi.spyOn(console, 'error').mockImplementation(() => {});
  render(<AuthProvider><Consumer /></AuthProvider>);
  await screen.findByText('User: A');
  cacheStorage.fake.delete.mockRejectedValue(new Error('storage busy'));

  await userEvent.click(screen.getByRole('button', { name: 'Sign out' }));

  await vi.waitFor(() => expect(auth0Logout).toHaveBeenCalledTimes(1));
});
