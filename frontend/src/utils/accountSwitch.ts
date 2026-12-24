// A member on the pending screen who signed in with the wrong Google account
// has to leave through Auth0's logout, which is a full redirect back to the
// sign-in page. This one-use marker survives that redirect, so the sign-in page
// can open Google's account chooser instead of silently reusing the account
// the browser is already signed in to.
export const SWITCH_ACCOUNT_KEY = 'rally:switch-account';

export function requestAccountSwitch(): void {
  try {
    sessionStorage.setItem(SWITCH_ACCOUNT_KEY, 'true');
  } catch {
    // Storage can be unavailable. Signing out still works without the marker.
  }
}

/** Reads the marker and clears it, so only the next sign-in page visit acts on it. */
export function takeAccountSwitchRequest(): boolean {
  try {
    const requested = sessionStorage.getItem(SWITCH_ACCOUNT_KEY) === 'true';
    sessionStorage.removeItem(SWITCH_ACCOUNT_KEY);
    return requested;
  } catch {
    return false;
  }
}
