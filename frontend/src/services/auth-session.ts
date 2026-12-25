// The one place that knows how to get an access token. AuthProvider installs a
// provider backed by the Auth0 SDK; the API client asks it before every
// protected request. Nothing stores a token string for reuse, so a token the
// SDK renewed is picked up by the next request without any setter call.

export type TokenProvider = (options?: { forceRenew?: boolean }) => Promise<string>;

export const SIGN_IN_EXPIRED_MESSAGE = 'Your sign-in has expired. Sign in again to continue.';

/**
 * Rejection for a request that could not get a token because silent renewal
 * needs the member to sign in again. The app-wide message already tells the
 * member, so callers can check isSignInRequiredError and skip their own text.
 */
export class SignInRequiredError extends Error {
  readonly code = 'sign_in_required';
  constructor() {
    super(SIGN_IN_EXPIRED_MESSAGE);
    this.name = 'SignInRequiredError';
  }
}

export function isSignInRequiredError(error: unknown): error is SignInRequiredError {
  return error instanceof SignInRequiredError;
}

// These silent-renewal errors require a fresh interactive sign-in. They do not
// mean the user attempted to sign in and failed. Do not apply this list to
// redirect errors or backend profile failures. A network failure or timeout
// during renewal is not in this list: it fails like any offline request.
const signInRequiredCodes = new Set([
  'login_required', 'consent_required', 'interaction_required',
  'missing_refresh_token', 'invalid_grant',
]);

export function isSignInRequiredCode(error: unknown): boolean {
  const code = (error as { error?: unknown } | null)?.error;
  return typeof code === 'string' && signInRequiredCodes.has(code);
}

let provider: TokenProvider | null = null;
let lastToken: string | null = null;
let renewal: Promise<string> | null = null;
let signInRequired = false;
// Set when the member dismisses the message. It then stays hidden while
// requests keep failing, until a token is obtained or the provider changes.
let dismissed = false;
const listeners = new Set<() => void>();

function setSignInRequired(value: boolean) {
  if (signInRequired === value) return;
  signInRequired = value;
  for (const listener of [...listeners]) listener();
}

export function subscribeSignInRequired(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function isSignInRequired(): boolean {
  return signInRequired;
}

export function dismissSignInRequired(): void {
  dismissed = true;
  setSignInRequired(false);
}

/** Installs the provider for a signed-in member, or null when signed out. */
export function setTokenProvider(next: TokenProvider | null): void {
  if (provider === next) return;
  provider = next;
  lastToken = null;
  renewal = null;
  dismissed = false;
  setSignInRequired(false);
}

export function hasTokenProvider(): boolean {
  return provider !== null;
}

async function fetchToken(source: TokenProvider, forceRenew: boolean): Promise<string> {
  let token: string;
  try {
    token = await source(forceRenew ? { forceRenew: true } : undefined);
  } catch (error) {
    throw isSignInRequiredCode(error) ? new SignInRequiredError() : error;
  }
  // A result for a member who signed out in the meantime must not be used.
  if (provider !== source) throw new SignInRequiredError();
  // The SDK can resolve without a token (for example at the session ceiling).
  // A protected request must never go out without one.
  if (typeof token !== 'string' || token === '') throw new SignInRequiredError();
  lastToken = token;
  dismissed = false;
  setSignInRequired(false);
  return token;
}

// The message is raised per caller, not per provider call, so that callers
// sharing one renewal agree, and a quiet caller (telemetry) never raises it.
async function reportSignInRequired(pending: Promise<string>, source: TokenProvider, quiet?: boolean): Promise<string> {
  try {
    return await pending;
  } catch (error) {
    if (isSignInRequiredError(error) && !quiet && !dismissed && provider === source) setSignInRequired(true);
    throw error;
  }
}

/**
 * Current token for a protected request, or null when signed out. The SDK
 * returns its cached token while that is valid and renews it near expiry.
 */
export async function currentAccessToken(options?: { quiet?: boolean }): Promise<string | null> {
  const source = provider;
  if (!source) return null;
  return reportSignInRequired(fetchToken(source, false), source, options?.quiet);
}

/**
 * Replaces a token the server rejected. All callers that hold the same rejected
 * token share one forced renewal. A caller whose token was already replaced
 * gets the current token and causes no further renewal.
 */
export async function renewAccessToken(rejectedToken: string, options?: { quiet?: boolean }): Promise<string> {
  const source = provider;
  if (!source) throw new SignInRequiredError();
  if (!renewal && lastToken !== null && lastToken !== rejectedToken) {
    return reportSignInRequired(fetchToken(source, false), source, options?.quiet);
  }
  if (!renewal) {
    const started: Promise<string> = fetchToken(source, true).finally(() => {
      if (renewal === started) renewal = null;
    });
    renewal = started;
  }
  return reportSignInRequired(renewal, source, options?.quiet);
}
