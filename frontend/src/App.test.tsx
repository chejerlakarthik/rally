import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useAuth0 } from '@auth0/auth0-react';
import App from './App';
import { api } from './services/api';
import { SWITCH_ACCOUNT_KEY } from './utils/accountSwitch';

vi.mock('@auth0/auth0-react', () => ({ useAuth0: vi.fn() }));
vi.mock('./services/push-device', () => ({ preparePushAccount: vi.fn(async () => {}) }));
vi.mock('./services/api', () => ({
  api: { setAccessToken: vi.fn(), authCallback: vi.fn(), getMe: vi.fn(), getClub: vi.fn() },
}));

const pendingUser = {
  id: 'user-1', name: 'Jane Player', email: 'jane@example.com', profile_picture: '',
  role: 'player', membership_status: 'pending',
};

beforeEach(() => {
  vi.clearAllMocks();
  sessionStorage.clear();
  window.history.pushState({}, '', '/pending');
  vi.mocked(api.getClub).mockResolvedValue({} as never);
  vi.mocked(api.authCallback).mockResolvedValue({ user: pendingUser, is_new_user: false } as never);
});

describe('App account switch', () => {
  // The real Auth0 logout leaves the page some time after the auth context
  // has already cleared the member, so the route guard mounts the sign-in page
  // in the same document. Nothing may start a second navigation in that gap.
  it('does not start sign-in after "Sign in with a different account" until the member presses sign in, then asks for the account chooser', async () => {
    const loginWithRedirect = vi.fn().mockResolvedValue(undefined);
    // Never settles and never navigates: the old document stays alive.
    const auth0Logout = vi.fn(() => new Promise<void>(() => {}));
    vi.mocked(useAuth0).mockReturnValue({
      isAuthenticated: true, isLoading: false,
      user: { sub: 'auth0|jane', name: 'Jane Player', picture: '' },
      loginWithRedirect, logout: auth0Logout,
      getAccessTokenSilently: vi.fn().mockResolvedValue('token'),
    } as unknown as ReturnType<typeof useAuth0>);

    render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: /sign in with a different account/i }));

    // The guard has put the sign-in page on screen in the same document.
    const signIn = await screen.findByRole('button', { name: /sign in with google/i });
    expect(auth0Logout).toHaveBeenCalledOnce();
    await new Promise(resolve => setTimeout(resolve, 50));
    expect(loginWithRedirect).not.toHaveBeenCalled();
    expect(sessionStorage.getItem(SWITCH_ACCOUNT_KEY)).toBe('true');

    await userEvent.click(signIn);

    expect(loginWithRedirect).toHaveBeenCalledOnce();
    expect(loginWithRedirect).toHaveBeenCalledWith({
      appState: { returnTo: '/' },
      authorizationParams: { connection: 'google-oauth2', prompt: 'select_account' },
    });
    expect(sessionStorage.getItem(SWITCH_ACCOUNT_KEY)).toBeNull();
  });
});
