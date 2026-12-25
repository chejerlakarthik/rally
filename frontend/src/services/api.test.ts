import { describe, it, expect, vi, beforeEach } from 'vitest';

// The client is created at module load, so the mock has to be in place before
// api.ts is imported. vi.mock is hoisted, which is what makes this work.
const client = {
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn(),
  interceptors: { request: { use: vi.fn() } },
};

vi.mock('axios', () => ({
  default: { create: vi.fn(() => client) },
}));

const { api } = await import('./api');

// Captured at import time: the interceptor is registered in the constructor, and
// the clearAllMocks below would otherwise erase the call that recorded it.
const requestInterceptor = client.interceptors.request.use.mock.calls[0][0] as (
  config: { headers: Record<string, string> },
) => { headers: Record<string, string> };

// Every method here is a one-line axios call, so the thing worth asserting is
// the contract: the path, the verb and the body shape have to match the routes
// in cmd/server/main.go. A typo in a URL is invisible until runtime otherwise.

function resolvesTo<T>(value: T) {
  return Promise.resolve({ data: value });
}

beforeEach(() => {
  vi.clearAllMocks();
  client.get.mockReturnValue(resolvesTo(null));
  client.post.mockReturnValue(resolvesTo(null));
  client.put.mockReturnValue(resolvesTo(null));
  client.delete.mockReturnValue(resolvesTo(null));
});

describe('access token handling', () => {
  it('attaches a Bearer header once a token is set', () => {
    api.setAccessToken('token-123');
    expect(requestInterceptor({ headers: {} }).headers.Authorization).toBe('Bearer token-123');
  });

  it('sends no Authorization header when the token is cleared', () => {
    api.setAccessToken(null);
    expect(requestInterceptor({ headers: {} }).headers.Authorization).toBeUndefined();
  });
});

describe('request contracts', () => {
  it('posts only display fields to the auth callback', async () => {
    // Identity comes from the verified token on the backend; sending an email
    // or a subject from here would be a way to choose your own account.
    await api.authCallback('Jane', 'https://pic.example/j.png');

    expect(client.post).toHaveBeenCalledWith('/auth/callback', {
      name: 'Jane',
      profile_picture: 'https://pic.example/j.png',
    });
  });

  it('pages session history with offset and limit, and sends only the date filters that are set', async () => {
    client.get.mockReturnValue(resolvesTo({ items: [{ session_id: 'p1' }], total: 75 }));

    await expect(api.listSessionHistory()).resolves.toEqual({ items: [{ session_id: 'p1' }], total: 75 });
    expect(client.get).toHaveBeenLastCalledWith('/sessions/history', { params: { limit: 50, offset: 0 } });

    await api.listSessionHistory(50, 50, { from: '2026-07-01', to: '2026-09-30' });
    expect(client.get).toHaveBeenLastCalledWith('/sessions/history', {
      params: { limit: 50, offset: 50, from: '2026-07-01', to: '2026-09-30' },
    });

    await api.listSessionHistory(50, 0, { from: '', to: '2026-09-30' });
    expect(client.get).toHaveBeenLastCalledWith('/sessions/history', { params: { limit: 50, offset: 0, to: '2026-09-30' } });
  });

  it.each([
    ['getMe', () => api.getMe(), 'get', ['/users/me']],
    ['listMembers', () => api.listMembers(), 'get', ['/users']],
    ['getClub', () => api.getClub(), 'get', ['/club']],
    ['listSessions', () => api.listSessions(), 'get', ['/sessions']],
    ['listCancelledSessions', () => api.listCancelledSessions(), 'get', ['/sessions/cancelled']],
    ['getSession', () => api.getSession('s1'), 'get', ['/sessions/s1']],
    ['listJoinRequests', () => api.listJoinRequests(), 'get', ['/admin/join-requests']],
  ] as const)('%s issues the right GET', async (_name, call, method, args) => {
    await call();
    expect(client[method]).toHaveBeenCalledWith(...args);
  });

  it('passes the profile update straight through, so an omitted field stays omitted', async () => {
    await api.updateMe({ phone_number: '+61412345678' });
    expect(client.put).toHaveBeenCalledWith('/users/me', { phone_number: '+61412345678' });

    await api.updateMe({ nickname: 'Smash' });
    expect(client.put).toHaveBeenCalledWith('/users/me', { nickname: 'Smash' });
  });

  it('posts an RSVP against the session path', async () => {
    await api.createRSVP('s1', 'in');
    expect(client.post).toHaveBeenCalledWith('/sessions/s1/rsvp', { status: 'in' });
  });

  it('routes admin session management under /admin', async () => {
    await api.createSession({ title: 'Friday' } as never);
    expect(client.post).toHaveBeenCalledWith('/admin/sessions', { title: 'Friday' });

    await api.updateSession('s1', { courts: 3 } as never);
    expect(client.put).toHaveBeenCalledWith('/admin/sessions/s1', { courts: 3 });

    await api.deleteSession('s1');
    expect(client.delete).toHaveBeenCalledWith('/admin/sessions/s1');

    await api.cancelSession('s1', 'Flooded');
    expect(client.post).toHaveBeenCalledWith('/admin/sessions/s1/cancel', { reason: 'Flooded' });
  });

  it('puts the target user in the path for an admin RSVP', async () => {
    await api.adminAddRSVP('s1', 'u1', 'in');
    expect(client.post).toHaveBeenCalledWith('/admin/sessions/s1/rsvp/u1', { status: 'in' });
  });

  it('routes join request decisions', async () => {
    await api.approveJoinRequest('u1');
    expect(client.post).toHaveBeenCalledWith('/admin/join-requests/u1/approve');

    await api.rejectJoinRequest('u1');
    expect(client.post).toHaveBeenCalledWith('/admin/join-requests/u1/reject');
  });

  it('defaults notification history paging', async () => {
    await api.getNotificationHistory();
    expect(client.get).toHaveBeenCalledWith('/users/me/notifications/history', {
      params: { limit: 20, offset: 0 },
    });

    await api.getNotificationHistory(5, 10);
    expect(client.get).toHaveBeenCalledWith('/users/me/notifications/history', {
      params: { limit: 5, offset: 10 },
    });
  });

  it('routes the remaining notification and club calls', async () => {
    await api.markNotificationRead('n1');
    expect(client.post).toHaveBeenCalledWith('/notifications/n1/read');

    await api.updateClub({ venue_name: 'New Courts' });
    expect(client.put).toHaveBeenCalledWith('/admin/club', { venue_name: 'New Courts' });

    await api.sendAnnouncement('Title', 'Body', 'request-id');
    expect(client.post).toHaveBeenCalledWith('/admin/announcements', {
      title: 'Title',
      body: 'Body',
      request_id: 'request-id',
    });
  });
});

describe('amend and reverse', () => {
  it('routes the amend seed, preview and confirm under /admin/transactions', async () => {
    const settlement = { per_hour: true, extra_rate_cents: 2900 };
    await api.getAmendSeed('t1');
    expect(client.get).toHaveBeenCalledWith('/admin/transactions/t1/amend');
    await api.previewAmend('t1', { settlement });
    expect(client.post).toHaveBeenCalledWith('/admin/transactions/t1/amend/preview', { settlement });
    await api.amendTransaction('t1', { settlement, reason: 'Venue rate', request_id: 'r1', expected_fingerprint: 'f1' });
    expect(client.post).toHaveBeenCalledWith('/admin/transactions/t1/amend', { settlement, reason: 'Venue rate', request_id: 'r1', expected_fingerprint: 'f1' });
  });

  it('sends a reason and request ID with every reversal', async () => {
    await api.reverseTransaction('t1', { reason: 'Recorded twice', request_id: 'r1' });
    expect(client.post).toHaveBeenCalledWith('/admin/transactions/t1/reverse', { reason: 'Recorded twice', request_id: 'r1' });
    await api.reverseSettlement('st1', { reason: 'Wrong night', request_id: 'r2' });
    expect(client.post).toHaveBeenCalledWith('/admin/settlements/st1/reverse', { reason: 'Wrong night', request_id: 'r2' });
  });
});
