import { useCallback, useEffect, useRef, useState, ReactNode } from 'react';
import { useAuth0 } from '@auth0/auth0-react';
import { api } from '../services/api';
import { claimDeviceForMember, clearMemberData } from '../services/member-data';
import { AuthContext, type AuthContextType } from './auth-context';
import type { User } from '../types';
import { safeAuthReturn } from './auth-redirect';
import { preparePushAccount } from '../services/push-device';
import { isSignInRequiredCode, setTokenProvider, type TokenProvider } from '../services/auth-session';

// Where sign-in returns to: an explicit `returnTo`, else the current page with
// its query string when that is an allowed destination, else the path alone.
// The allowlist in safeAuthReturn decides. It has no destination with a hash.
function currentReturnPath(): string {
  const { pathname, search } = window.location;
  const explicit = new URLSearchParams(search).get('returnTo');
  if (explicit) return safeAuthReturn(explicit);
  const withQuery = safeAuthReturn(pathname + search);
  return withQuery !== '/' ? withQuery : safeAuthReturn(pathname);
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const {
    isAuthenticated: auth0IsAuthenticated,
    isLoading: auth0IsLoading,
    user: auth0User,
    loginWithRedirect,
    logout: auth0Logout,
    getAccessTokenSilently,
    error: auth0Error,
  } = useAuth0();

  const [user, setUser] = useState<User | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [isViewingAsMember, setIsViewingAsMember] = useState(false);
  const [authError, setAuthError] = useState<string | null>(null);

  // The API client asks this for a token before every protected request. The
  // SDK returns its cached token while that is valid and renews it near expiry.
  // `cacheMode: 'off'` skips the cache after the server rejected a token.
  const tokenProvider = useCallback<TokenProvider>(
    (options) => getAccessTokenSilently(options?.forceRenew ? { cacheMode: 'off' } : undefined),
    [getAccessTokenSilently],
  );

  useEffect(() => () => setTokenProvider(null), []);

  // A silent token renewal stores a new id_token, so the SDK returns a NEW
  // `user` object for the SAME member. The sync must not run again for that:
  // it would show the app-wide loading screen, unmount the routed page and
  // discard a half-filled form (and its request_id). So the sync depends on
  // who is signed in (`sub`), not on the object. Display fields are read
  // from a ref at the time of the sync.
  const auth0UserRef = useRef(auth0User);
  auth0UserRef.current = auth0User;
  const hasAuth0User = !!auth0User;
  const auth0Sub = auth0User?.sub;

  const syncUser = useCallback(async () => {
    const auth0User = auth0UserRef.current;
    setAuthError(null);
    if (!auth0IsAuthenticated || !hasAuth0User || !auth0User) {
      setTokenProvider(null);
      setUser(null);
      setIsLoading(false);
      return;
    }

    try {
      setIsLoading(true);
      // Check the saved session before the provider is installed. An expired
      // session at startup shows the normal sign-in page, not the expiry message.
      try {
        await getAccessTokenSilently();
      } catch (error) {
        if (!isSignInRequiredCode(error)) throw error;
        setTokenProvider(null);
        setUser(null);
        setIsViewingAsMember(false);
        return;
      }
      setTokenProvider(tokenProvider);

      // Sync user with backend
      const response = await api.authCallback(
        auth0User.name || '',
        auth0User.picture || ''
      );

      // KAR-11: a different account must not find the previous member's data.
      if (auth0User.sub) await claimDeviceForMember(auth0User.sub);
      try { await preparePushAccount(response.user.id); }
      catch { throw new Error('Could not remove the previous account’s push registration from this device. Retry sign-in to finish device cleanup.'); }
      setUser(response.user);
    } catch (error) {
      console.error('Failed to sync user:', error);
      setAuthError((error as { response?: { data?: { error?: string } } })?.response?.data?.error
        || (error instanceof Error ? error.message : 'We could not finish signing you in. Try again or contact your club admin.'));
      setUser(null);
    } finally {
      setIsLoading(false);
    }
    // `auth0Sub` is listed so that a different member causes a full sync.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [auth0IsAuthenticated, hasAuth0User, auth0Sub, getAccessTokenSilently, tokenProvider]);

  const refreshUser = async () => {
    if (!auth0IsAuthenticated) return;
    try {
      const currentUser = await api.getMe();
      setUser(currentUser);
    } catch (error) {
      console.error('Failed to refresh user:', error);
    }
  };

  useEffect(() => {
    if (!auth0IsLoading) {
      syncUser();
    }
  }, [auth0IsLoading, syncUser]);

  const login = () => {
    setAuthError(null);
    loginWithRedirect({
      appState: { returnTo: currentReturnPath() },
      authorizationParams: {
        connection: 'google-oauth2',
      },
    }).catch(() => setAuthError('Google sign-in could not start. Please try again.'));
  };

  const loginForInvitation = () => {
    setAuthError(null);
    loginWithRedirect({
      appState: { returnTo: '/welcome' },
      authorizationParams: { connection: 'google-oauth2', prompt: 'select_account' },
    }).catch(() => setAuthError('Google sign-in could not start. Please try again.'));
  };

  // Used after a member asks to switch account. Without the prompt, Google
  // silently reuses the account the browser is already signed in to.
  const loginWithAccountChoice = () => {
    setAuthError(null);
    loginWithRedirect({
      appState: { returnTo: '/' },
      authorizationParams: { connection: 'google-oauth2', prompt: 'select_account' },
    }).catch(() => setAuthError('Google sign-in could not start. Please try again.'));
  };

  const logout = () => {
    setTokenProvider(null);
    setUser(null);
    setIsViewingAsMember(false);
    // KAR-11: remove saved responses before the redirect unloads the page.
    void clearMemberData().finally(() => auth0Logout({
      logoutParams: {
        returnTo: window.location.origin,
      },
    }));
  };

  // This changes presentation only. The server still authorizes every request
  // from the real JWT, so preview mode cannot grant or revoke permissions.
  const startMemberPreview = () => {
    if (user?.role === 'admin') setIsViewingAsMember(true);
  };

  const stopMemberPreview = () => setIsViewingAsMember(false);

  const isAdminAccount = user?.role === 'admin';

  const value: AuthContextType = {
    user,
    isLoading: auth0IsLoading || isLoading,
    isAuthenticated: auth0IsAuthenticated && !!user,
    isApproved: user?.membership_status === 'approved',
    isAdmin: isAdminAccount && !isViewingAsMember,
    isViewingAsMember: isAdminAccount && isViewingAsMember,
    startMemberPreview,
    stopMemberPreview,
    login,
    loginForInvitation,
    loginWithAccountChoice,
    authError: authError || (auth0Error ? 'Google sign-in did not finish. Try again or contact your club admin.' : null),
    retryAuth: syncUser,
    logout,
    refreshUser,
  };

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}
