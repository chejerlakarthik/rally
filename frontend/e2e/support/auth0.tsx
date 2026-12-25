import { useSyncExternalStore, type ReactNode } from 'react';

// Only resolved by vite.e2e.config.ts. Keep function identities stable so
// AuthProvider's effect behaves like the real SDK rather than looping. Like the
// real SDK, a forced renewal replaces `user` with a NEW object for the same sub.
let user = { sub: 'auth0:browser-test', name: 'Alex Test', picture: '' };
const listeners = new Set<() => void>();
const subscribe = (listener: () => void) => { listeners.add(listener); return () => { listeners.delete(listener); }; };
const getAccessTokenSilently = async (options?: { cacheMode?: string }) => {
  const error = sessionStorage.getItem('e2e:token-error');
  if (error) throw { error };
  // A forced renewal skips the SDK cache. Count them so a spec can assert one.
  if (options?.cacheMode === 'off') {
    sessionStorage.setItem('e2e:forced-renewals', String(Number(sessionStorage.getItem('e2e:forced-renewals') || 0) + 1));
    user = { ...user };
    listeners.forEach(listener => listener());
  }
  return 'browser-test-token';
};
const loginWithRedirect = async (options: unknown) => {
  sessionStorage.setItem('e2e:login', JSON.stringify(options));
};
// Like the real SDK: the signed-in state goes first and the browser leaves a
// moment later, so the app renders signed out in the old document in between.
const logout = () => {
  sessionStorage.removeItem('e2e:authenticated');
  setTimeout(() => window.location.assign('/'), 100);
};

export function Auth0Provider({ children }: { children: ReactNode }) {
  return <>{children}</>;
}

// eslint-disable-next-line react-refresh/only-export-components
export function useAuth0() {
  const currentUser = useSyncExternalStore(subscribe, () => user);
  const isAuthenticated = sessionStorage.getItem('e2e:authenticated') === 'true';
  return { isAuthenticated, isLoading: false, user: isAuthenticated ? currentUser : undefined,
    getAccessTokenSilently, loginWithRedirect, logout, error: undefined };
}
