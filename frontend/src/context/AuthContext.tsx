import { useCallback, useEffect, useState, ReactNode } from 'react';
import { useAuth0 } from '@auth0/auth0-react';
import { api } from '../services/api';
import { claimDeviceForMember, clearMemberData } from '../services/member-data';
import { AuthContext, type AuthContextType } from './auth-context';
import type { User } from '../types';
import { safeAuthReturn } from './auth-redirect';
import { preparePushAccount } from '../services/push-device';

// These silent-renewal errors require a fresh interactive sign-in. They do not
// mean the user attempted to sign in and failed. Do not apply this list to
// redirect errors or backend profile failures.
const signInRequiredErrors = new Set([
  'login_required', 'consent_required', 'interaction_required',
  'missing_refresh_token', 'invalid_grant',
]);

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

  const syncUser = useCallback(async () => {
    setAuthError(null);
    if (!auth0IsAuthenticated || !auth0User) {
      api.setAccessToken(null);
      setUser(null);
      setIsLoading(false);
      return;
    }

    try {
      setIsLoading(true);
      let token: string;
      try {
        token = await getAccessTokenSilently();
      } catch (error) {
        const code = (error as { error?: string } | null)?.error;
        if (!code || !signInRequiredErrors.has(code)) throw error;
        api.setAccessToken(null);
        setUser(null);
        setIsViewingAsMember(false);
        return;
      }
      api.setAccessToken(token);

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
  }, [auth0IsAuthenticated, auth0User, getAccessTokenSilently]);

  const refreshUser = async () => {
    if (!auth0IsAuthenticated) return;
    try {
      const token = await getAccessTokenSilently();
      api.setAccessToken(token);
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
      appState: { returnTo: safeAuthReturn(new URLSearchParams(window.location.search).get('returnTo') || window.location.pathname) },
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
    api.setAccessToken(null);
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
