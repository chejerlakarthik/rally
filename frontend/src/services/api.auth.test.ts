import { describe, it, expect, vi, beforeEach } from 'vitest';
import axios, { AxiosError, type InternalAxiosRequestConfig, type AxiosResponse } from 'axios';

// Real axios with a fake transport: the interceptors under test are the real
// ones. The instance copies axios.defaults at creation, so the adapter has to
// be in place before api.ts is imported.
type Reply = { status: number; data?: unknown } | { fail: 'network' | 'timeout' };
type Sent = { method: string; url: string; params: unknown; authorization: string | undefined; data: unknown };

const sent: Sent[] = [];
let respond: (request: Sent, attempt: number) => Reply | Promise<Reply>;

axios.defaults.adapter = async (config: InternalAxiosRequestConfig): Promise<AxiosResponse> => {
  const request: Sent = {
    method: (config.method || 'get').toUpperCase(),
    url: config.url || '',
    params: config.params,
    authorization: config.headers.get('Authorization') as string | undefined ?? undefined,
    data: config.data,
  };
  sent.push(request);
  // A retry that never stops must fail the test, not hang it.
  if (sent.length > 50) throw new Error('more than 50 requests in one test');
  const reply = await respond(request, sent.filter((item) => item.url === request.url).length);
  if ('fail' in reply) {
    throw reply.fail === 'timeout'
      ? new AxiosError('timeout of 0ms exceeded', AxiosError.ECONNABORTED, config, {})
      : new AxiosError('Network Error', AxiosError.ERR_NETWORK, config, {});
  }
  const response = { data: reply.data ?? null, status: reply.status, statusText: '', headers: {}, config } as AxiosResponse;
  if (reply.status >= 200 && reply.status < 300) return response;
  throw new AxiosError(`Request failed with status code ${reply.status}`, AxiosError.ERR_BAD_REQUEST, config, {}, response);
};

const { api } = await import('./api');
const session = await import('./auth-session');

function loginRequired() {
  return Object.assign(new Error('Login required'), { error: 'login_required' });
}

beforeEach(() => {
  sent.length = 0;
  respond = () => ({ status: 200, data: {} });
  session.setTokenProvider(null);
});

describe('token provider', () => {
  it('uses the token the provider returns at the time of each request', async () => {
    let token = 'first';
    session.setTokenProvider(async () => token);
    await api.getMe();
    token = 'renewed-by-sdk';
    await api.getMe();
    expect(sent.map((request) => request.authorization)).toEqual(['Bearer first', 'Bearer renewed-by-sdk']);
  });

  it('sends no Authorization header while no provider is installed', async () => {
    await api.getClub();
    expect(sent[0].authorization).toBeUndefined();
  });
});

describe('renewal after a 401 response', () => {
  function renewingProvider() {
    let token = 'old';
    const provider = vi.fn(async (options?: { forceRenew?: boolean }) => {
      if (options?.forceRenew) token = 'new';
      return token;
    });
    session.setTokenProvider(provider);
    const forced = () => provider.mock.calls.filter(([options]) => options?.forceRenew).length;
    return { provider, forced };
  }

  it('forces one renewal and retries a GET once with the new token', async () => {
    const { forced } = renewingProvider();
    respond = (request) => request.authorization === 'Bearer old' ? { status: 401 } : { status: 200, data: { id: 'me' } };
    await expect(api.getMe()).resolves.toEqual({ id: 'me' });
    expect(sent.map((request) => request.authorization)).toEqual(['Bearer old', 'Bearer new']);
    expect(forced()).toBe(1);
  });

  it('returns a second 401 to the caller and makes no third attempt', async () => {
    const { forced } = renewingProvider();
    respond = () => ({ status: 401 });
    await expect(api.getMe()).rejects.toMatchObject({ response: { status: 401 } });
    expect(sent).toHaveLength(2);
    expect(forced()).toBe(1);
  });

  it('forces exactly one renewal for five parallel requests that all get a 401', async () => {
    const { forced } = renewingProvider();
    respond = (request) => request.authorization === 'Bearer old' ? { status: 401 } : { status: 200, data: [] };
    await Promise.all([api.getMe(), api.listMembers(), api.listSessions(), api.getClub(), api.listCancelledSessions()]);
    expect(forced()).toBe(1);
    expect(sent).toHaveLength(10);
    expect(sent.slice(5).every((request) => request.authorization === 'Bearer new')).toBe(true);
  });

  it('does not force a second renewal for a 401 that arrives after the renewal finished', async () => {
    const { forced } = renewingProvider();
    let releaseSlow!: () => void;
    const slow = new Promise<void>((resolve) => { releaseSlow = resolve; });
    respond = async (request) => {
      if (request.authorization !== 'Bearer old') return { status: 200, data: [] };
      if (request.url === '/users') await slow;
      return { status: 401 };
    };
    const late = api.listMembers();
    await api.getMe();
    releaseSlow();
    await late;
    expect(forced()).toBe(1);
  });

  it('retries a POST once after a 401, because the server rejected it before any write', async () => {
    const { forced } = renewingProvider();
    respond = (request) => request.authorization === 'Bearer old' ? { status: 401 } : { status: 200, data: { status: 'in' } };
    await api.createRSVP('s1', 'in');
    expect(sent.map((request) => [request.method, request.authorization])).toEqual([['POST', 'Bearer old'], ['POST', 'Bearer new']]);
    expect(JSON.parse(sent[1].data as string)).toEqual({ status: 'in' });
    expect(forced()).toBe(1);
  });

  it('sends the same query string and the same request_id when it retries', async () => {
    renewingProvider();
    respond = (_request, attempt) => attempt === 1 ? { status: 401 } : { status: 200, data: {} };
    await api.sendAnnouncement('Title', 'Body', 'request-1');
    await api.getSessionSettlement('s1', 'settlement-1');
    const [firstWrite, secondWrite, firstRead, secondRead] = sent;
    expect(JSON.parse(secondWrite.data as string)).toEqual({ title: 'Title', body: 'Body', request_id: 'request-1' });
    expect(secondWrite.data).toEqual(firstWrite.data);
    expect(secondRead.url).toBe(firstRead.url);
    expect(secondRead.params).toEqual({ settlement_id: 'settlement-1' });
  });

  it.each(['network', 'timeout'] as const)('does not retry a POST that fails with a %s error, and does not force a renewal', async (fail) => {
    const { forced } = renewingProvider();
    respond = () => ({ fail });
    await expect(api.createRSVP('s1', 'in')).rejects.toMatchObject({ code: fail === 'timeout' ? 'ECONNABORTED' : 'ERR_NETWORK' });
    expect(sent).toHaveLength(1);
    expect(forced()).toBe(0);
  });

  it('does not retry a GET that fails without a response either', async () => {
    const { forced } = renewingProvider();
    respond = () => ({ fail: 'network' });
    await expect(api.getMe()).rejects.toMatchObject({ code: 'ERR_NETWORK' });
    expect(sent).toHaveLength(1);
    expect(forced()).toBe(0);
  });

  it.each([403, 409, 500])('does not renew or retry after a %i response', async (status) => {
    const { forced } = renewingProvider();
    respond = () => ({ status });
    await expect(api.createRSVP('s1', 'in')).rejects.toMatchObject({ response: { status } });
    expect(sent).toHaveLength(1);
    expect(forced()).toBe(0);
  });
});

describe('interactive sign-in required', () => {
  it('rejects with the recognizable error, shows the message once, and sends nothing without a token', async () => {
    const provider = vi.fn(async () => { throw loginRequired(); });
    session.setTokenProvider(provider);
    const shown = vi.fn();
    const unsubscribe = session.subscribeSignInRequired(shown);
    const results = await Promise.allSettled([api.getMe(), api.listSessions(), api.createRSVP('s1', 'in')]);
    unsubscribe();
    for (const result of results) {
      expect(result.status).toBe('rejected');
      expect(session.isSignInRequiredError((result as PromiseRejectedResult).reason)).toBe(true);
    }
    expect(sent).toHaveLength(0);
    expect(session.isSignInRequired()).toBe(true);
    expect(shown).toHaveBeenCalledTimes(1);
  });

  it('sends nothing and asks for sign-in when the SDK resolves without a token', async () => {
    session.setTokenProvider(async () => undefined as unknown as string);
    const error = await api.createRSVP('s1', 'in').catch((reason: unknown) => reason);
    expect(session.isSignInRequiredError(error)).toBe(true);
    expect(sent).toHaveLength(0);
    expect(session.isSignInRequired()).toBe(true);
  });

  it('shows the message when the forced renewal after a 401 needs sign-in, and does not retry', async () => {
    session.setTokenProvider(async (options) => {
      if (options?.forceRenew) throw Object.assign(new Error('Missing Refresh Token'), { error: 'missing_refresh_token' });
      return 'old';
    });
    respond = () => ({ status: 401 });
    const error = await api.getMe().catch((reason: unknown) => reason);
    expect(session.isSignInRequiredError(error)).toBe(true);
    expect(sent).toHaveLength(1);
    expect(session.isSignInRequired()).toBe(true);
  });

  it('does not show the message when renewal fails with a network error', async () => {
    const offline = new TypeError('Failed to fetch');
    session.setTokenProvider(async () => { throw offline; });
    await expect(api.getMe()).rejects.toBe(offline);
    expect(session.isSignInRequired()).toBe(false);
    expect(sent).toHaveLength(0);
  });

  it('does not show the message when the forced renewal after a 401 fails with a network error', async () => {
    const offline = new TypeError('Failed to fetch');
    session.setTokenProvider(async (options) => {
      if (options?.forceRenew) throw offline;
      return 'old';
    });
    respond = () => ({ status: 401 });
    await expect(api.getMe()).rejects.toBe(offline);
    expect(session.isSignInRequired()).toBe(false);
    expect(sent).toHaveLength(1);
  });
});

describe('other token consumers', () => {
  it('sends browser telemetry with the provider token', async () => {
    session.setTokenProvider(async () => 'telemetry-token');
    await api.reportBrowserLogs([{ source: 'window.error', error_type: 'Error' }]);
    expect(sent).toEqual([expect.objectContaining({ method: 'POST', url: '/telemetry/browser-logs', authorization: 'Bearer telemetry-token' })]);
  });

  it('sends no browser telemetry while signed out', async () => {
    await api.reportBrowserLogs([{ source: 'window.error', error_type: 'Error' }]);
    expect(sent).toHaveLength(0);
  });

  it('keeps a telemetry sign-in failure silent, so background reporting never opens the message', async () => {
    session.setTokenProvider(async () => { throw loginRequired(); });
    await expect(api.reportBrowserLogs([{ source: 'window.error', error_type: 'Error' }])).rejects.toSatisfy(session.isSignInRequiredError);
    expect(session.isSignInRequired()).toBe(false);
    expect(sent).toHaveLength(0);
  });

  it('sends push device registration with the provider token', async () => {
    let token = 'push-1';
    session.setTokenProvider(async () => token);
    await api.getPushDevices();
    token = 'push-2';
    await api.enrollPushDevice({ installation_id: 'i1', revocation_secret: 's', token: 'fcm', generation: 0, device_name: 'This browser' });
    expect(sent.map((request) => request.authorization)).toEqual(['Bearer push-1', 'Bearer push-2']);
  });
});
