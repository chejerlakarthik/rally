import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { AuthProvider } from './AuthContext';
import { useAuth } from './useAuth';
import { useAuth0 } from '@auth0/auth0-react';
import { api } from '../services/api';
import { preparePushAccount } from '../services/push-device';
import { currentAccessToken, hasTokenProvider, renewAccessToken, setTokenProvider } from '../services/auth-session';

vi.mock('../services/push-device', () => ({ preparePushAccount: vi.fn(async () => {}) }));

vi.mock('@auth0/auth0-react', () => ({
  useAuth0: vi.fn(),
}));

vi.mock('../services/api', () => ({
  api: {
    authCallback: vi.fn(),
    getMe: vi.fn(),
  },
}));

function TestConsumer() {
  const {
    user,
    isAuthenticated,
    isApproved,
    isAdmin,
    isLoading,
    isViewingAsMember,
    startMemberPreview,
    stopMemberPreview,
    loginForInvitation,
    loginWithAccountChoice,
    login,
    retryAuth,
    authError,
  } = useAuth();
  if (isLoading) return <div>Loading Auth...</div>;
  return (
    <div>
      {authError && <div role="alert">{authError}</div>}
      <button onClick={login}>Sign in</button>
      <button onClick={retryAuth}>Retry profile</button>
      <div>Authenticated: {isAuthenticated ? 'Yes' : 'No'}</div>
      <div>Approved: {isApproved ? 'Yes' : 'No'}</div>
      <div>Admin: {isAdmin ? 'Yes' : 'No'}</div>
      <div>Member preview: {isViewingAsMember ? 'Yes' : 'No'}</div>
      <div>User: {user?.name || 'None'}</div>
      <button onClick={startMemberPreview}>Preview as member</button>
      <button onClick={stopMemberPreview}>Exit preview</button>
      <button onClick={loginForInvitation}>Invitation sign-in</button>
      <button onClick={loginWithAccountChoice}>Choose account</button>
    </div>
  );
}

describe('AuthContext', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('returns invitation sign-in to the welcome page and requests account selection', async () => {
    const loginWithRedirect = vi.fn().mockResolvedValue(undefined);
    vi.mocked(useAuth0).mockReturnValue({
      isAuthenticated: false, isLoading: false, user: undefined,
      loginWithRedirect, logout: vi.fn(), getAccessTokenSilently: vi.fn(),
    } as unknown as ReturnType<typeof useAuth0>);
    render(<AuthProvider><TestConsumer /></AuthProvider>);
    await userEvent.click(await screen.findByRole('button', { name: 'Invitation sign-in' }));
    expect(loginWithRedirect).toHaveBeenCalledWith({
      appState: { returnTo: '/welcome' },
      authorizationParams: { connection: 'google-oauth2', prompt: 'select_account' },
    });
  });

  it('asks Google for the account chooser when a member switches account', async () => {
    const loginWithRedirect = vi.fn().mockResolvedValue(undefined);
    vi.mocked(useAuth0).mockReturnValue({
      isAuthenticated: false, isLoading: false, user: undefined,
      loginWithRedirect, logout: vi.fn(), getAccessTokenSilently: vi.fn(),
    } as unknown as ReturnType<typeof useAuth0>);
    render(<AuthProvider><TestConsumer /></AuthProvider>);
    await userEvent.click(await screen.findByRole('button', { name: 'Choose account' }));
    expect(loginWithRedirect).toHaveBeenCalledWith({
      appState: { returnTo: '/' },
      authorizationParams: { connection: 'google-oauth2', prompt: 'select_account' },
    });
  });

  it('handles unauthenticated state', async () => {
    vi.mocked(useAuth0).mockReturnValue({
      isAuthenticated: false,
      isLoading: false,
      user: undefined,
      loginWithRedirect: vi.fn(),
      logout: vi.fn(),
      getAccessTokenSilently: vi.fn(),
    } as unknown as ReturnType<typeof useAuth0>);

    render(
      <AuthProvider>
        <TestConsumer />
      </AuthProvider>
    );

    await waitFor(() => {
      expect(screen.getByText('Authenticated: No')).toBeInTheDocument();
      expect(screen.getByText('User: None')).toBeInTheDocument();
    });
  });

  it('syncs user on authenticated login', async () => {
    vi.mocked(useAuth0).mockReturnValue({
      isAuthenticated: true,
      isLoading: false,
      user: { name: 'Jane Admin', picture: 'https://pic.jpg' },
      loginWithRedirect: vi.fn(),
      logout: vi.fn(),
      getAccessTokenSilently: vi.fn().mockResolvedValue('token-123'),
    } as unknown as ReturnType<typeof useAuth0>);

    vi.mocked(api.authCallback).mockResolvedValue({
      user: {
        id: 'u-1',
        has_signed_in: true,
        email: 'jane@admin.com',
        name: 'Jane Admin',
        nickname: '',
        profile_picture: 'https://pic.jpg',
        phone_number: '',
        role: 'admin',
        is_player: true,
        membership_status: 'approved',
        created_at: '',
        updated_at: '',
      },
      is_new: false,
    });

    render(
      <AuthProvider>
        <TestConsumer />
      </AuthProvider>
    );

    await waitFor(() => {
      expect(screen.getByText('Authenticated: Yes')).toBeInTheDocument();
      expect(screen.getByText('Approved: Yes')).toBeInTheDocument();
      expect(screen.getByText('Admin: Yes')).toBeInTheDocument();
      expect(screen.getByText('User: Jane Admin')).toBeInTheDocument();
    });
  });

  it('lets an admin preview the effective member role and exit again', async () => {
    vi.mocked(useAuth0).mockReturnValue({
      isAuthenticated: true,
      isLoading: false,
      user: { name: 'Jane Admin', picture: 'https://pic.jpg' },
      loginWithRedirect: vi.fn(),
      logout: vi.fn(),
      getAccessTokenSilently: vi.fn().mockResolvedValue('token-123'),
    } as unknown as ReturnType<typeof useAuth0>);

    vi.mocked(api.authCallback).mockResolvedValue({
      user: {
        id: 'u-1',
        has_signed_in: true,
        email: 'jane@admin.com',
        name: 'Jane Admin',
        nickname: '',
        profile_picture: 'https://pic.jpg',
        phone_number: '',
        role: 'admin',
        is_player: true,
        membership_status: 'approved',
        created_at: '',
        updated_at: '',
      },
      is_new: false,
    });

    const user = userEvent.setup();
    render(<AuthProvider><TestConsumer /></AuthProvider>);

    await waitFor(() => expect(screen.getByText('Admin: Yes')).toBeInTheDocument());
    await user.click(screen.getByRole('button', { name: 'Preview as member' }));
    expect(screen.getByText('Admin: No')).toBeInTheDocument();
    expect(screen.getByText('Member preview: Yes')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Exit preview' }));
    expect(screen.getByText('Admin: Yes')).toBeInTheDocument();
    expect(screen.getByText('Member preview: No')).toBeInTheDocument();
  });
});


describe('session renewal failures', () => {
  beforeEach(() => vi.resetAllMocks());

  function mockSession(error: unknown, token?: string) {
    const loginWithRedirect = vi.fn().mockResolvedValue(undefined);
    vi.mocked(useAuth0).mockReturnValue({
      isAuthenticated: true, isLoading: false, user: { name: 'Alex' },
      getAccessTokenSilently: token ? vi.fn().mockResolvedValue(token) : vi.fn().mockRejectedValue(error),
      loginWithRedirect, logout: vi.fn(),
    } as unknown as ReturnType<typeof useAuth0>);
    return loginWithRedirect;
  }

  it.each(['login_required', 'consent_required', 'interaction_required', 'missing_refresh_token', 'invalid_grant'])(
    'shows normal sign-in when silent renewal returns %s', async (code) => {
      const login = mockSession({ error: code });
      render(<AuthProvider><TestConsumer /></AuthProvider>);
      await screen.findByText('Authenticated: No');
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
      expect(api.authCallback).not.toHaveBeenCalled();
      // Signed-out pages must not ask the SDK for a token, or the sign-in page would also show the expiry message.
      expect(hasTokenProvider()).toBe(false);
      await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
      expect(login).toHaveBeenCalledWith({ appState: { returnTo: '/' }, authorizationParams: { connection: 'google-oauth2' } });
    }
  );

  it('keeps unexpected renewal failures visible and clears them for a new sign-in', async () => {
    mockSession({ error: 'network_error' });
    render(<AuthProvider><TestConsumer /></AuthProvider>);
    expect(await screen.findByRole('alert')).toHaveTextContent('We could not finish signing you in');
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('does not hide a backend failure with an error code that also means renewal expired', async () => {
    mockSession(null, 'valid-token');
    vi.mocked(api.authCallback).mockRejectedValue({ error: 'login_required', response: { data: { error: 'Profile service unavailable.' } } });
    render(<AuthProvider><TestConsumer /></AuthProvider>);
    expect(await screen.findByRole('alert')).toHaveTextContent('Profile service unavailable.');
  });

  it('reports a failure to start interactive sign-in', async () => {
    const login = mockSession({ error: 'missing_refresh_token' });
    login.mockRejectedValue(new Error('redirect failed'));
    render(<AuthProvider><TestConsumer /></AuthProvider>);
    await screen.findByText('Authenticated: No');
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Google sign-in could not start.');
  });
});


it('keeps Auth0 redirect failures visible even when their code requires sign-in', async () => {
  vi.mocked(useAuth0).mockReturnValue({
    isAuthenticated: false, isLoading: false, user: undefined,
    error: { error: 'login_required' }, getAccessTokenSilently: vi.fn(),
    loginWithRedirect: vi.fn(), logout: vi.fn(),
  } as unknown as ReturnType<typeof useAuth0>);
  render(<AuthProvider><TestConsumer /></AuthProvider>);
  expect(await screen.findByRole('alert')).toHaveTextContent('Google sign-in did not finish');
});

it('blocks account sign-in until former device cleanup succeeds, then permits explicit retry', async () => {
 const auth0User = { name: 'New member' };
 vi.mocked(useAuth0).mockReturnValue({ isAuthenticated: true, isLoading: false, user: auth0User, loginWithRedirect: vi.fn(), logout: vi.fn(), getAccessTokenSilently: vi.fn(async () => 'new-token') } as unknown as ReturnType<typeof useAuth0>);
 vi.mocked(api.authCallback).mockResolvedValue({ user: { id: 'new-member', name: 'New member', membership_status: 'approved', role: 'player' } as never, is_new: false });
 vi.mocked(preparePushAccount).mockRejectedValueOnce(new Error('cleanup failed')).mockResolvedValueOnce();
 render(<AuthProvider><TestConsumer /></AuthProvider>);
 expect(await screen.findByRole('alert')).toHaveTextContent('Could not remove the previous account');
 expect(screen.getByText('Authenticated: No')).toBeInTheDocument();
 await userEvent.click(screen.getByRole('button', { name: 'Retry profile' }));
 expect(await screen.findByText('Authenticated: Yes')).toBeInTheDocument();expect(preparePushAccount).toHaveBeenCalledWith('new-member');
});


describe('token provider wiring', () => {
  const approved = { user: { id: 'u-1', name: 'Alex', membership_status: 'approved', role: 'player' } as never, is_new: false };
  beforeEach(() => { vi.resetAllMocks(); setTokenProvider(null); });

  function mockAuth0(getAccessTokenSilently: ReturnType<typeof vi.fn>, isAuthenticated = true) {
    const value = { isAuthenticated, isLoading: false, user: isAuthenticated ? { name: 'Alex' } : undefined,
      getAccessTokenSilently, loginWithRedirect: vi.fn(), logout: vi.fn() };
    vi.mocked(useAuth0).mockReturnValue(value as unknown as ReturnType<typeof useAuth0>);
    return value;
  }

  it('installs a provider that asks the SDK for the current token on every call', async () => {
    const getAccessTokenSilently = vi.fn().mockResolvedValueOnce('token-1').mockResolvedValueOnce('token-1').mockResolvedValue('token-2');
    mockAuth0(getAccessTokenSilently);
    vi.mocked(api.authCallback).mockImplementation(async () => {
      // The provider is in place before the first protected request.
      expect(await currentAccessToken()).toBe('token-1');
      return approved;
    });
    render(<AuthProvider><TestConsumer /></AuthProvider>);
    await screen.findByText('Authenticated: Yes');
    await expect(currentAccessToken()).resolves.toBe('token-2');
  });

  it('forces a renewal past the SDK cache when the server rejected the token', async () => {
    const getAccessTokenSilently = vi.fn(async (options?: { cacheMode?: string }) => options?.cacheMode === 'off' ? 'fresh' : 'cached');
    mockAuth0(getAccessTokenSilently);
    vi.mocked(api.authCallback).mockResolvedValue(approved);
    render(<AuthProvider><TestConsumer /></AuthProvider>);
    await screen.findByText('Authenticated: Yes');
    await expect(renewAccessToken('cached')).resolves.toBe('fresh');
    expect(getAccessTokenSilently).toHaveBeenCalledWith({ cacheMode: 'off' });
  });

  it('refreshes the profile without storing a token', async () => {
    const getAccessTokenSilently = vi.fn(async () => 'cached');
    mockAuth0(getAccessTokenSilently);
    vi.mocked(api.authCallback).mockResolvedValue(approved);
    vi.mocked(api.getMe).mockResolvedValue({ id: 'u-1', name: 'Alex Renamed', membership_status: 'approved', role: 'player' } as never);
    function Refresher() { const { refreshUser } = useAuth(); return <button onClick={() => void refreshUser()}>Refresh</button>; }
    render(<AuthProvider><TestConsumer /><Refresher /></AuthProvider>);
    await screen.findByText('Authenticated: Yes');
    await userEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(await screen.findByText('User: Alex Renamed')).toBeInTheDocument();
  });

  it('removes the provider while signed out and on logout', async () => {
    const signedOut = mockAuth0(vi.fn(), false);
    const { unmount } = render(<AuthProvider><TestConsumer /></AuthProvider>);
    await screen.findByText('Authenticated: No');
    expect(hasTokenProvider()).toBe(false);
    expect(signedOut.getAccessTokenSilently).not.toHaveBeenCalled();
    unmount();

    const signedIn = mockAuth0(vi.fn(async () => 'cached'));
    vi.mocked(api.authCallback).mockResolvedValue(approved);
    function LogoutButton() { const { logout } = useAuth(); return <button onClick={logout}>Log out</button>; }
    render(<AuthProvider><TestConsumer /><LogoutButton /></AuthProvider>);
    await screen.findByText('Authenticated: Yes');
    expect(hasTokenProvider()).toBe(true);
    await userEvent.click(screen.getByRole('button', { name: 'Log out' }));
    expect(hasTokenProvider()).toBe(false);
    expect(signedIn.logout).toHaveBeenCalled();
  });
});


describe('silent renewal for the signed-in member', () => {
  const profile = (id: string, name: string) => ({ user: { id, name, membership_status: 'approved', role: 'admin' } as never, is_new: false });
  beforeEach(() => { vi.resetAllMocks(); setTokenProvider(null); });

  // Mirrors AppRoutes: every route is replaced by a loading screen while isLoading is true.
  const loadingStates: boolean[] = [];
  function Gate() {
    const { isLoading, user } = useAuth();
    loadingStates.push(isLoading);
    if (isLoading) return <div>Loading Auth...</div>;
    return <form><p>Signed in as {user?.name}</p><input aria-label="Amount" /></form>;
  }

  // The real SDK stores a new id_token on renewal and returns a NEW user object.
  function mockAuth0User(user: Record<string, unknown>) {
    const getAccessTokenSilently = vi.mocked(useAuth0).getMockImplementation()?.().getAccessTokenSilently ?? vi.fn(async () => 'token');
    vi.mocked(useAuth0).mockReturnValue({ isAuthenticated: true, isLoading: false, user, getAccessTokenSilently,
      loginWithRedirect: vi.fn(), logout: vi.fn() } as unknown as ReturnType<typeof useAuth0>);
  }

  it('keeps the page, its typed input and the loading state when a renewal returns a new user object with the same sub', async () => {
    mockAuth0User({ sub: 'auth0|1', name: 'Alex' });
    vi.mocked(api.authCallback).mockResolvedValue(profile('u-1', 'Alex'));
    const view = render(<AuthProvider><Gate /></AuthProvider>);
    const input = await screen.findByLabelText('Amount');
    await userEvent.type(input, '45.00');
    loadingStates.length = 0;

    mockAuth0User({ sub: 'auth0|1', name: 'Alex' });
    await act(async () => { view.rerender(<AuthProvider><Gate /></AuthProvider>); });
    await act(async () => { await renewAccessToken('token'); });

    expect(screen.getByLabelText('Amount')).toBe(input);
    expect(input).toHaveValue('45.00');
    expect(loadingStates).not.toContain(true);
    expect(api.authCallback).toHaveBeenCalledTimes(1);
    expect(hasTokenProvider()).toBe(true);
  });

  it('runs the full sync with loading when a different member (different sub) signs in', async () => {
    mockAuth0User({ sub: 'auth0|1', name: 'Alex' });
    vi.mocked(api.authCallback).mockResolvedValueOnce(profile('u-1', 'Alex')).mockResolvedValueOnce(profile('u-2', 'Blair'));
    const view = render(<AuthProvider><Gate /></AuthProvider>);
    await screen.findByText('Signed in as Alex');
    loadingStates.length = 0;

    mockAuth0User({ sub: 'auth0|2', name: 'Blair' });
    view.rerender(<AuthProvider><Gate /></AuthProvider>);

    expect(await screen.findByText('Signed in as Blair')).toBeInTheDocument();
    expect(loadingStates).toContain(true);
    expect(api.authCallback).toHaveBeenCalledTimes(2);
    expect(api.authCallback).toHaveBeenLastCalledWith('Blair', '');
  });
});

describe('return path for sign-in', () => {
  beforeEach(() => vi.resetAllMocks());
  afterEach(() => window.history.replaceState({}, '', '/'));

  async function returnToFrom(url: string) {
    const loginWithRedirect = vi.fn().mockResolvedValue(undefined);
    vi.mocked(useAuth0).mockReturnValue({ isAuthenticated: false, isLoading: false, user: undefined,
      loginWithRedirect, logout: vi.fn(), getAccessTokenSilently: vi.fn() } as unknown as ReturnType<typeof useAuth0>);
    window.history.replaceState({}, '', url);
    render(<AuthProvider><TestConsumer /></AuthProvider>);
    await userEvent.click(await screen.findByRole('button', { name: 'Sign in' }));
    return loginWithRedirect.mock.calls[0][0].appState.returnTo;
  }

  const id = '11111111-2222-3333-4444-555555555555';
  it('keeps an allowed query string', async () => {
    expect(await returnToFrom(`/sessions/${id}/settlement?settlement_id=${id}`)).toBe(`/sessions/${id}/settlement?settlement_id=${id}`);
  });

  it('falls back to the path when the query string is not an allowed destination', async () => {
    expect(await returnToFrom('/money?tab=analytics')).toBe('/money');
  });
});
