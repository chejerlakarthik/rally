import { describe, it, expect, vi, beforeEach } from 'vitest';
import {
  setTokenProvider, currentAccessToken, renewAccessToken, isSignInRequired, isSignInRequiredError,
  dismissSignInRequired, subscribeSignInRequired, isSignInRequiredCode, SIGN_IN_EXPIRED_MESSAGE,
} from './auth-session';

beforeEach(() => setTokenProvider(null));

describe('auth session', () => {
  it('returns no token while signed out', async () => {
    await expect(currentAccessToken()).resolves.toBeNull();
  });

  it.each(['login_required', 'consent_required', 'interaction_required', 'missing_refresh_token', 'invalid_grant'])(
    'treats %s from silent renewal as sign-in required', async (code) => {
      setTokenProvider(async () => { throw { error: code }; });
      const error = await currentAccessToken().catch((reason: unknown) => reason);
      expect(isSignInRequiredError(error)).toBe(true);
      expect((error as Error).message).toBe(SIGN_IN_EXPIRED_MESSAGE);
      expect(isSignInRequired()).toBe(true);
    });

  it.each(['timeout', 'network_error', undefined])('does not treat %s as sign-in required', (code) => {
    expect(isSignInRequiredCode({ error: code })).toBe(false);
  });

  it('shares one in-flight forced renewal between callers', async () => {
    let finish!: (token: string) => void;
    const provider = vi.fn((options?: { forceRenew?: boolean }) => options?.forceRenew
      ? new Promise<string>((resolve) => { finish = resolve; })
      : Promise.resolve('old'));
    setTokenProvider(provider);
    await currentAccessToken();
    const renewals = [renewAccessToken('old'), renewAccessToken('old'), renewAccessToken('old')];
    await Promise.resolve();
    finish('new');
    await expect(Promise.all(renewals)).resolves.toEqual(['new', 'new', 'new']);
    expect(provider.mock.calls.filter(([options]) => options?.forceRenew)).toHaveLength(1);
  });

  it('stays dismissed while requests keep failing, and can show again after a renewal succeeds', async () => {
    let fail = true;
    setTokenProvider(async () => { if (fail) throw { error: 'login_required' }; return 'token'; });
    const listener = vi.fn();
    const unsubscribe = subscribeSignInRequired(listener);
    await currentAccessToken().catch(() => undefined);
    dismissSignInRequired();
    await currentAccessToken().catch(() => undefined);
    await currentAccessToken().catch(() => undefined);
    expect(isSignInRequired()).toBe(false);
    expect(listener).toHaveBeenCalledTimes(2);

    fail = false;
    await currentAccessToken();
    fail = true;
    await currentAccessToken().catch(() => undefined);
    expect(isSignInRequired()).toBe(true);
    unsubscribe();
  });

  it('can show again after the member signs in again', async () => {
    setTokenProvider(async () => { throw { error: 'login_required' }; });
    await currentAccessToken().catch(() => undefined);
    dismissSignInRequired();
    setTokenProvider(async () => { throw { error: 'login_required' }; });
    await currentAccessToken().catch(() => undefined);
    expect(isSignInRequired()).toBe(true);
  });

  it.each([undefined, ''])('treats a missing token (%s) from the SDK as sign-in required', async (missing) => {
    setTokenProvider(async () => missing as unknown as string);
    const error = await currentAccessToken().catch((reason: unknown) => reason);
    expect(isSignInRequiredError(error)).toBe(true);
    expect(isSignInRequired()).toBe(true);
  });

  it('clears the message when a token is obtained again', async () => {
    let fail = true;
    setTokenProvider(async () => { if (fail) throw { error: 'login_required' }; return 'token'; });
    await currentAccessToken().catch(() => undefined);
    fail = false;
    await expect(currentAccessToken()).resolves.toBe('token');
    expect(isSignInRequired()).toBe(false);
  });

  it('ignores a renewal that finishes after sign-out', async () => {
    let finish!: (token: string) => void;
    setTokenProvider((options) => options?.forceRenew ? new Promise<string>((resolve) => { finish = resolve; }) : Promise.resolve('old'));
    const renewal = renewAccessToken('old');
    setTokenProvider(null);
    finish('new');
    await expect(renewal).rejects.toThrow();
    await expect(currentAccessToken()).resolves.toBeNull();
  });
});
