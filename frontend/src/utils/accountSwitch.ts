// A member on the pending screen who signed in with the wrong Google account
// has to leave through Auth0's logout, which is a full redirect back to the
// sign-in page. This marker survives that redirect, so the next press of the
// sign-in button can ask Google for its account chooser instead of silently
// reusing the account the browser is already signed in to. It is only ever
// consumed by that press, never by a page mounting, so a stale marker costs at
// most one account chooser.
export const SWITCH_ACCOUNT_KEY = 'rally:switch-account';

export function requestAccountSwitch(): void {
  try {
    sessionStorage.setItem(SWITCH_ACCOUNT_KEY, 'true');
  } catch {
    // Storage can be unavailable. Signing out still works without the marker.
  }
}

/** Reads the marker and clears it. Call only from an explicit sign-in press. */
export function takeAccountSwitchRequest(): boolean {
  try {
    const requested = sessionStorage.getItem(SWITCH_ACCOUNT_KEY) === 'true';
    sessionStorage.removeItem(SWITCH_ACCOUNT_KEY);
    return requested;
  } catch {
    return false;
  }
}
