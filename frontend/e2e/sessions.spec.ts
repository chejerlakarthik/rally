import type { Page } from '@playwright/test';
import { test, expect, detail, json, member, NOW, session } from './support/fixtures';
import type { PastSession, RSVP, SelectableRSVPStatus } from '../src/types';

for (const full of [false, true]) {
  test(full ? 'full session joins waitlist and retains queue position' : 'member joins and leaves a session, including after reload', async ({ page }) => {
    const data = detail();
    if (full) Object.assign(data.rsvp_summary, { total_in: 6, spots_left: 0 });
    await page.route('**/api/sessions/session-1', route => json(route, data));
    const writes: SelectableRSVPStatus[] = [];
    await page.route('**/api/sessions/session-1/rsvp', async route => {
      expect(route.request().method()).toBe('POST');
      const { status } = route.request().postDataJSON();
      writes.push(status);
      const rsvp: RSVP = { id: 'rsvp-1', session_id: 'session-1', user_id: member.id,
        status: full && status === 'in' ? 'waitlisted' : status, user: member,
        waitlist_position: full && status === 'in' ? 2 : undefined,
        rsvp_timestamp: NOW, created_at: NOW, updated_at: NOW, is_late_rsvp: false, added_by_admin: false };
      data.session.rsvps = [rsvp];
      data.rsvp_summary.total_in = full ? 6 : status === 'in' ? 1 : 0;
      data.rsvp_summary.spots_left = full ? 0 : 6 - data.rsvp_summary.total_in;
      data.rsvp_summary.total_waitlisted = full && status === 'in' ? 1 : 0;
      await json(route, rsvp);
    });
    await page.goto('/dashboard');
    await page.getByRole('link', { name: 'Friday badminton, Friday, 16 October 2026' }).click();
    await expect(page.getByRole('heading', { name: 'Friday badminton' })).toBeVisible();
    await page.getByRole('button', { name: full ? 'Join Waitlist' : "I'm In", exact: true }).click();
    await expect(page.getByText(full ? "You're on the waitlist at position #2" : '1 / 6 players', { exact: true })).toBeVisible();
    await page.reload();
    await expect(page.getByText(full ? "You're on the waitlist at position #2" : '1 / 6 players', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: "Can't Make It", exact: true }).click();
    await expect.poll(() => writes).toEqual(['in', 'out']);
    await expect(page.getByText(full ? "You're on the waitlist at position #2" : '1 / 6 players', { exact: true })).toHaveCount(0);
  });
}

test('past deadline prevents changes for a confirmed member', async ({ page }) => {
  const data = detail({ rsvp_deadline: '2026-10-06T00:00:00Z', rsvps: [{
    id: 'rsvp-1', session_id: 'session-1', user_id: member.id, status: 'in', user: member,
    rsvp_timestamp: NOW, created_at: NOW, updated_at: NOW, is_late_rsvp: false, added_by_admin: false,
  }] });
  await page.route('**/api/sessions/session-1', route => json(route, data));
  await page.goto('/sessions/session-1');
  await expect(page.getByText('You confirmed attendance and cannot change your RSVP.')).toBeVisible();
  await expect(page.getByRole('button', { name: "Can't Make It" })).toHaveCount(0);
});

test('cancelled session gives its reason and has no RSVP controls', async ({ page }) => {
  await page.route('**/api/sessions/session-1', route => json(route,
    detail({ status: 'cancelled', cancellation_reason: 'The hall is closed for repairs.' })));
  await page.goto('/sessions/session-1');
  await expect(page.getByRole('status')).toHaveText('The hall is closed for repairs.');
  await expect(page.getByRole('heading', { name: 'Your RSVP' })).toHaveCount(0);
});

test('missing session offers a working return to the schedule', async ({ page }) => {
  await page.route('**/api/sessions/missing', route => json(route, { error: 'Not found' }, 404));
  await page.goto('/sessions/missing');
  await expect(page.getByText('Session not found')).toBeVisible();
  await page.getByRole('button', { name: 'Back to Sessions' }).click();
  await expect(page).toHaveURL('/sessions');
  await expect(page.getByRole('heading', { name: 'Sessions', exact: true })).toBeVisible();
});

for (const path of ['/dashboard', '/sessions']) {
  test(`session card supports keyboard navigation from ${path}`, async ({ page }) => {
    await page.goto(path);
    const link = page.getByRole('link', { name: 'Friday badminton, Friday, 16 October 2026', exact: true });
    await expect(link).toBeVisible();
    await expect(page.getByText('Open session for details')).toHaveCount(0);
    if (path === '/dashboard') {
      await expect(page.getByRole('link', { name: 'Details', exact: true })).toHaveCount(0);
    }
    // Tab through the actual page to prove the card participates in tab order.
    for (let i = 0; i < 30 && !(await link.evaluate(el => el === document.activeElement)); i++) {
      await page.keyboard.press('Tab');
    }
    await expect(link).toBeFocused();
    expect(await link.evaluate(el => getComputedStyle(el).boxShadow)).not.toBe('none');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL('/sessions/session-1');
    await expect(page.getByRole('heading', { name: 'Your RSVP' })).toBeVisible();
  });
}

test('compact cards show my response and a long confirmed roster without overflow', async ({ page }) => {
  const rsvps: RSVP[] = Array.from({ length: 7 }, (_, i) => ({
    id: `r${i}`, session_id: session.id, user_id: i === 6 ? member.id : `player-${i}`,
    status: i === 6 ? 'waitlisted' : 'in', waitlist_position: i === 6 ? 1 : undefined,
    user: { ...member, id: `player-${i}`, nickname: `LongPlayerName${i}WithNoSpacesForLayoutChecks` },
    rsvp_timestamp: NOW, created_at: NOW, updated_at: NOW, is_late_rsvp: false, added_by_admin: false,
  }));
  await page.route(/\/api\/sessions(?:\?.*)?$/, route => json(route, [{ ...session, rsvps }]));
  await page.goto('/sessions');
  await expect(page.getByText('Your RSVP: Waitlisted (#1)')).toBeVisible();
  await expect(page.getByText('Full · 1 waiting')).toBeVisible();
  await expect(page.getByRole('list', { name: 'Player responses' }).getByRole('listitem')).toHaveCount(7);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('cards retain main RSVP pills with avatars and coloured borders', async ({ page }) => {
  const rsvps: RSVP[] = (['in', 'maybe', 'out', 'waitlisted'] as const).map((status, i) => ({
    id: `r${i}`, session_id: session.id, user_id: `player-${i}`, status,
    user: { ...member, id: `player-${i}`, nickname: ['Alex', 'Blair', 'Casey', 'Drew'][i] },
    rsvp_timestamp: NOW, created_at: NOW, updated_at: NOW, is_late_rsvp: false, added_by_admin: false,
  }));
  await page.route(/\/api\/sessions(?:\?.*)?$/, route => json(route, [{ ...session, rsvps }]));
  await page.goto('/dashboard');
  const responses = page.getByRole('list', { name: 'Player responses' });
  const chips = [
    { name: 'Alex', label: 'Confirmed', light: 'rgb(134, 239, 172)', dark: 'rgb(22, 163, 74)' },
    { name: 'Blair', label: 'Tentative', light: 'rgb(252, 211, 77)', dark: 'rgb(217, 119, 6)' },
    { name: 'Casey', label: 'Not attending', light: 'rgb(252, 165, 165)', dark: 'rgb(220, 38, 38)' },
    { name: 'Drew', label: 'Waitlisted', light: 'rgb(252, 211, 77)', dark: 'rgb(217, 119, 6)' },
  ];
  for (const theme of ['dark', 'light'] as const) {
    if (theme === 'light') await page.getByRole('switch', { name: 'Dark mode' }).click();
    for (const chip of chips) {
      const item = responses.getByRole('listitem', { name: `${chip.name}, ${chip.label}`, exact: true });
      await expect(item.getByText(chip.name, { exact: true })).toBeVisible();
      await expect(item.locator('[aria-hidden="true"]').first()).toBeVisible();
      await expect(item).toHaveCSS('border-color', chip[theme]);
    }
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('upcoming attendance is labelled and results remain a secondary keyboard link', async ({ page }) => {
  await page.goto('/sessions/session-1');
  await expect(page.getByText('Current response: Not responded')).toBeVisible();
  for (const name of ["I'm In", 'Maybe', "Can't Make It"]) {
    const button = page.getByRole('button', { name, exact: true });
    await expect(button.getByText(name, { exact: true })).toBeVisible();
    await expect(button).toHaveAttribute('aria-pressed', 'false');
  }
  const results = page.getByRole('link', { name: 'Game scores and results' });
  await expect(results).not.toHaveClass(/btn-primary/);
  for (let i = 0; i < 30 && !(await results.evaluate(el => el === document.activeElement)); i++) await page.keyboard.press('Tab');
  await expect(results).toBeFocused();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL('/sessions/session-1/games');
});

test.describe('Sydney dates outside Sydney', () => {
  test.use({ timezoneId: 'America/Los_Angeles' });

  test('the schedule and session details keep the Sydney calendar date', async ({ page }) => {
    const data = detail({ session_date: '2026-10-16T00:00:00Z' });
    await page.route(/\/api\/sessions(?:\?.*)?$/, route => json(route, [data.session]));
    await page.route('**/api/sessions/session-1', route => json(route, data));
    await page.goto('/sessions');
    await page.getByRole('link', { name: 'Friday badminton, Friday, 16 October 2026' }).click();
    await expect(page.getByText('Friday, 16 October 2026', { exact: true })).toBeVisible();
  });

  test('the native history card dates the game in Sydney', async ({ page }) => {
    await page.route('**/api/sessions/history?**', route => json(route, {
      items: [{ session_id: 'early-game', title: 'Early game', settled: false, player_count: 4,
        total_cents: 0, starts_at: '2026-10-16T00:30:00+11:00', ends_at: '2026-10-16T02:30:00+11:00' }],
      total: 1,
    }));
    await page.goto('/sessions');
    await page.getByRole('tab', { name: 'History' }).click();
    await expect(page.getByText('Fri 16 Oct 2026', { exact: true })).toBeVisible();
  });
});

// A failed read is logged, and the app reports browser errors to the API.
const acceptTelemetry = (page: Page) => page.route('**/api/telemetry/browser-logs', route => route.fulfill({ status: 204 }));

test('a failed schedule read shows a failure with Retry, not an empty schedule', async ({ page }) => {
  await acceptTelemetry(page);
  let failing = true;
  await page.route('**/api/sessions', route => failing
    ? json(route, { error: 'Internal server error' }, 500)
    : json(route, [session]));
  for (const [path, message, empty] of [
    ['/dashboard', 'Could not load upcoming games.', 'No upcoming games'],
    ['/sessions', 'Could not load upcoming sessions.', 'No upcoming sessions scheduled'],
  ]) {
    failing = true;
    await page.goto(path);
    await expect(page.getByRole('alert').filter({ hasText: message })).toBeVisible();
    await expect(page.getByText(empty)).toHaveCount(0);
    failing = false;
    const retry = page.getByRole('button', { name: 'Retry' });
    await retry.focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('link', { name: 'Friday badminton, Friday, 16 October 2026', exact: true })).toBeVisible();
    await expect(page.getByRole('alert')).toHaveCount(0);
  }
});

test('a service failure on a session is not reported as a missing session', async ({ page }) => {
  await acceptTelemetry(page);
  let failing = true;
  await page.route('**/api/sessions/session-1', route => failing
    ? json(route, { error: 'Internal server error' }, 500)
    : json(route, detail()));
  await page.goto('/sessions/session-1');
  await expect(page.getByRole('alert')).toContainText('Could not load this session.');
  await expect(page.getByText('Session not found')).toHaveCount(0);
  failing = false;
  await page.getByRole('button', { name: 'Retry' }).click();
  await expect(page.getByRole('heading', { name: 'Friday badminton' })).toBeVisible();
});

for (const failed of [false, true]) {
  test(`${failed ? 'failed' : 'empty'} session history is read once until the member retries`, async ({ page }) => {
    await acceptTelemetry(page);
    let reads = 0;
    await page.route('**/api/sessions/history?*', route => {
      reads += 1;
      return failed ? json(route, { error: 'Internal server error' }, 500) : json(route, { items: [], total: 0 });
    });
    await page.goto('/sessions');
    await page.getByRole('tab', { name: 'History' }).click();
    await expect(page.getByText(failed ? 'Could not load session history.' : 'No sessions have been played yet')).toBeVisible();
    // Long enough for the old request loop to make many more reads.
    await page.clock.runFor(2_000);
    await page.waitForTimeout(500);
    expect(reads).toBe(1);
    if (failed) {
      await page.getByRole('button', { name: 'Retry' }).click();
      await expect.poll(() => reads).toBe(2);
    }
  });
}

const pastSessions = (count: number, prefix = 'Past game'): PastSession[] => Array.from({ length: count }, (_, i) => ({
  session_id: `past-${i + 1}`, title: `${prefix} ${i + 1}`,
  starts_at: '2026-09-01T08:00:00Z', ends_at: '2026-09-01T10:00:00Z',
  settled: true, total_cents: 1000, player_count: 4,
}));

/** Serves history pages the way the API does, and records each request's query. */
async function serveHistory(page: Page, rows: (query: URLSearchParams) => PastSession[], failOffset?: () => number | undefined) {
  const queries: string[] = [];
  await page.route('**/api/sessions/history?*', route => {
    const query = new URL(route.request().url()).searchParams;
    queries.push(query.toString());
    const offset = Number(query.get('offset'));
    if (failOffset?.() === offset) return json(route, { error: 'Internal server error' }, 500);
    const all = rows(query);
    return json(route, { items: all.slice(offset, offset + Number(query.get('limit'))), total: all.length });
  });
  return queries;
}

test('3 upcoming and 75 past sessions are all reachable by keyboard, and the view survives reload and Back', async ({ page }) => {
  await page.route(/\/api\/sessions(?:\?.*)?$/, route => json(route,
    [1, 2, 3].map(n => ({ ...session, id: `upcoming-${n}`, title: `Upcoming game ${n}` }))));
  const queries = await serveHistory(page, () => pastSessions(75));

  await page.goto('/sessions');
  for (const n of [1, 2, 3]) {
    await expect(page.getByRole('link', { name: `Upcoming game ${n}, Friday, 16 October 2026`, exact: true })).toBeVisible();
  }

  await page.getByRole('tab', { name: 'Upcoming' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('tab', { name: 'History' })).toBeFocused();
  await expect(page).toHaveURL('/sessions?view=history');
  const shown = page.getByRole('status').filter({ hasText: 'sessions' });
  await expect(shown).toHaveText('Showing 50 of 75 sessions');
  await expect(page.getByRole('heading', { name: /^Past game \d+$/ })).toHaveCount(50);

  const more = page.getByRole('button', { name: 'Load more sessions' });
  await more.focus();
  await page.keyboard.press('Enter');
  await expect(shown).toHaveText('Showing 75 of 75 sessions');
  await expect(page.getByRole('heading', { name: /^Past game \d+$/ })).toHaveCount(75);
  for (const n of [1, 50, 51, 75]) {
    await expect(page.getByRole('heading', { name: `Past game ${n}`, exact: true })).toHaveCount(1);
  }
  await expect(more).toHaveCount(0);
  await expect(shown).toBeFocused();
  expect(queries).toEqual(['limit=50&offset=0', 'limit=50&offset=50']);

  await page.reload();
  await expect(page).toHaveURL('/sessions?view=history');
  await expect(page.getByRole('tab', { name: 'History' })).toHaveAttribute('aria-selected', 'true');
  await expect(shown).toHaveText('Showing 50 of 75 sessions');

  await page.goBack();
  await expect(page).toHaveURL('/sessions');
  await expect(page.getByRole('tab', { name: 'Upcoming' })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('link', { name: 'Upcoming game 3, Friday, 16 October 2026', exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('a failed next page keeps the loaded history and reads again only on Retry', async ({ page }) => {
  await acceptTelemetry(page);
  let failOffset: number | undefined = 50;
  const queries = await serveHistory(page, () => pastSessions(75), () => failOffset);

  await page.goto('/sessions?view=history');
  await page.getByRole('button', { name: 'Load more sessions' }).click();
  await expect(page.getByRole('alert')).toContainText('Could not load more sessions.');
  await expect(page.getByRole('heading', { name: /^Past game \d+$/ })).toHaveCount(50);
  // Long enough for a request loop to make many more reads.
  await page.clock.runFor(2_000);
  await page.waitForTimeout(500);
  expect(queries).toHaveLength(2);

  failOffset = undefined;
  const retry = page.getByRole('button', { name: 'Retry' });
  await retry.focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: /^Past game \d+$/ })).toHaveCount(75);
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(queries).toEqual(['limit=50&offset=0', 'limit=50&offset=50', 'limit=50&offset=50']);
});

test('history date filters go to the server, restart paging and stay in the link', async ({ page }) => {
  const queries = await serveHistory(page, query => query.get('from') ? pastSessions(60, 'Winter game') : pastSessions(75));

  await page.goto('/sessions?view=history');
  await page.getByRole('button', { name: 'Load more sessions' }).click();
  await expect(page.getByRole('heading', { name: /^Past game \d+$/ })).toHaveCount(75);

  await page.getByLabel('From', { exact: true }).fill('2026-06-01');
  await expect(page).toHaveURL('/sessions?view=history&from=2026-06-01');
  await expect(page.getByRole('status').filter({ hasText: 'sessions' })).toHaveText('Showing 50 of 60 sessions');
  await expect(page.getByRole('heading', { name: /^Past game \d+$/ })).toHaveCount(0);
  expect(queries[queries.length - 1]).toBe('limit=50&offset=0&from=2026-06-01');

  await page.getByLabel('To', { exact: true }).fill('2026-08-31');
  await expect(page).toHaveURL('/sessions?view=history&from=2026-06-01&to=2026-08-31');
  await expect.poll(() => queries[queries.length - 1]).toBe('limit=50&offset=0&from=2026-06-01&to=2026-08-31');

  await page.reload();
  await expect(page.getByLabel('From', { exact: true })).toHaveValue('2026-06-01');
  await expect(page.getByLabel('To', { exact: true })).toHaveValue('2026-08-31');
  await expect(page.getByRole('heading', { name: /^Winter game \d+$/ })).toHaveCount(50);

  await page.getByRole('button', { name: 'Clear dates' }).click();
  await expect(page).toHaveURL('/sessions?view=history');
  await expect(page.getByRole('status').filter({ hasText: 'sessions' })).toHaveText('Showing 50 of 75 sessions');
});
