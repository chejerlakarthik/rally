import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, useLocation, useNavigate } from 'react-router-dom';
import Sessions from './Sessions';
import { api } from '../services/api';
import { useAuth } from '../context/useAuth';
import type { PastSession, Session } from '../types';

vi.mock('../services/api', () => ({
  api: { listSessions: vi.fn(), getClub: vi.fn(), listSessionHistory: vi.fn() },
}));
vi.mock('../context/useAuth', () => ({ useAuth: vi.fn(() => ({ isAdmin: false })) }));

function makeSession(overrides: Partial<Session> = {}): Session {
  return {
    id: 'session-1',
    title: 'Sunday Social',
    description: '',
    session_date: '2026-09-13T00:00:00Z',
    start_time: '18:00',
    end_time: '20:00',
    courts: 2,
    max_players: 10,
    rsvp_deadline: '2026-09-10T23:59:59Z',
    is_recurring: false,
    recurring_day_of_week: null,
    recurring_parent_id: null,
    status: 'open',
    created_by: 'admin-1',
    created_at: '2026-09-01T00:00:00Z',
    updated_at: '2026-09-01T00:00:00Z',
    rsvps: [],
    ...overrides,
  };
}

// Long enough for a request loop to show itself as extra calls.
const settle = () => act(() => new Promise<void>((resolve) => setTimeout(resolve, 50)));

/** Shows the URL the page wrote, and gives the test the browser's Back. */
function LocationProbe() {
  const location = useLocation();
  const navigate = useNavigate();
  return (
    <>
      <span data-testid="location">{location.pathname + location.search}</span>
      <button type="button" onClick={() => navigate(-1)}>Browser back</button>
    </>
  );
}

function renderPage(path = '/sessions') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Sessions />
      <LocationProbe />
    </MemoryRouter>
  );
}

const currentUrl = () => screen.getByTestId('location').textContent ?? '';

function pastSessions(count: number): PastSession[] {
  return Array.from({ length: count }, (_, i) => ({
    session_id: `past-${i + 1}`,
    title: `Past game ${i + 1}`,
    starts_at: '2026-08-25T20:00:00+10:00',
    ends_at: '2026-08-25T22:00:00+10:00',
    settled: true,
    total_cents: 1000,
    player_count: 4,
  }));
}

/** Makes the history mock page through `all` the way the server does. */
function serveHistory(all: PastSession[]) {
  vi.mocked(api.listSessionHistory).mockImplementation(async (limit = 50, offset = 0) => ({
    items: all.slice(offset, offset + limit),
    total: all.length,
  }));
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(useAuth).mockReturnValue({ isAdmin: false } as ReturnType<typeof useAuth>);
  vi.mocked(api.getClub).mockResolvedValue({ venue_name: 'Olympic Park' } as never);
  vi.mocked(api.listSessionHistory).mockResolvedValue({ items: [], total: 0 });
});

describe('Sessions page', () => {
  it('shows all upcoming sessions with the club display settings', async () => {
    vi.mocked(api.getClub).mockResolvedValue({ venue_name: 'BadmintonWorx Norwest', court_number: 8, time_format: '12h' } as never);
    vi.mocked(api.listSessions).mockResolvedValue([
      makeSession({ id: 's1', title: 'Sunday Social' }),
      makeSession({ id: 's2', title: 'Thursday Drills' }),
      makeSession({ id: 's3', title: 'Later Game' }),
      makeSession({ id: 's4', title: 'Another Later Game' }),
    ]);

    renderPage();

    expect(await screen.findByText('Sunday Social')).toBeInTheDocument();
    expect(screen.getByText('Thursday Drills')).toBeInTheDocument();
    expect(screen.getByText('Later Game')).toBeInTheDocument();
    expect(screen.getByText('Another Later Game')).toBeInTheDocument();
    expect(screen.getAllByText('BadmintonWorx Norwest')).toHaveLength(4);
    expect(screen.getAllByText('Court 8')).toHaveLength(4);
    expect(screen.getAllByText('6:00 PM - 8:00 PM')).toHaveLength(4);
  });

  it('explains the empty state rather than showing a blank page', async () => {
    vi.mocked(api.listSessions).mockResolvedValue([]);

    renderPage();

    expect(await screen.findByText('No upcoming sessions scheduled')).toBeInTheDocument();
  });

  it('shows a failure with Retry, not the empty state, when upcoming sessions cannot load', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockRejectedValueOnce(new Error('network down'));
    vi.mocked(api.listSessions).mockResolvedValue([makeSession({ title: 'Sunday Social' })]);
    vi.spyOn(console, 'error').mockImplementation(() => {});

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('Could not load upcoming sessions.');
    expect(screen.queryByText('No upcoming sessions scheduled')).not.toBeInTheDocument();
    expect(api.listSessions).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: 'Retry' }));

    expect(await screen.findByText('Sunday Social')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(api.listSessions).toHaveBeenCalledTimes(2);
  });
});

describe('Sessions history tab', () => {
  it('shows imported games as settled in Splitwise with a read-only split for admins', async () => {
    const user = userEvent.setup();
    vi.mocked(useAuth).mockReturnValue({ isAdmin: true } as ReturnType<typeof useAuth>);
    vi.mocked(api.listSessionHistory).mockResolvedValue({
      items: [{
        session_id: 'imported-game', title: 'Game - 2 Apr',
        imported_date: '2024-04-02', date_basis: 'title',
        settled: true, total_cents: 1900, player_count: 3,
      }],
      total: 1,
    });

    renderPage();
    await user.click(await screen.findByRole('tab', { name: 'History' }));

    expect(await screen.findByText('3 players · Settled in Splitwise')).toBeInTheDocument();
    expect(screen.getByText('Tue 2 Apr 2024')).toBeInTheDocument();
    expect(screen.getByText('$19.00')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'See the split' })).toHaveAttribute('href', '/sessions/imported-game/settlement');
    expect(screen.queryByText('Not settled')).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Settle it' })).not.toBeInTheDocument();
  });

  it('lists sessions that have been played, with what they cost', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessionHistory).mockResolvedValue({
      items: [
        {
          session_id: 'p1',
          title: 'Tuesday Social',
          starts_at: '2026-08-25T20:00:00+10:00',
          ends_at: '2026-08-25T22:00:00+10:00',
          settled: true,
          total_cents: 14550,
          player_count: 6,
        },
      ],
      total: 1,
    });

    renderPage();
    await waitFor(() => expect(screen.getByRole('tab', { name: 'History' })).toBeInTheDocument());
    await user.click(screen.getByRole('tab', { name: 'History' }));

    await waitFor(() => expect(screen.getByText('Tuesday Social')).toBeInTheDocument());
    expect(screen.getByText('$145.50')).toBeInTheDocument();
    expect(screen.getByText('6 players')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'See the split' })).toBeInTheDocument();
  });

  // A finished session nobody has costed is the thing the admin most needs to
  // see, so it is surfaced rather than hidden.
  it('flags a finished session that has not been settled', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessionHistory).mockResolvedValue({
      items: [
        {
          session_id: 'p2',
          title: 'Thursday Smash',
          starts_at: '2026-08-27T20:00:00+10:00',
          ends_at: '2026-08-27T22:00:00+10:00',
          settled: false,
          total_cents: 0,
          player_count: 0,
        },
      ],
      total: 1,
    });

    renderPage();
    await waitFor(() => expect(screen.getByRole('tab', { name: 'History' })).toBeInTheDocument());
    await user.click(screen.getByRole('tab', { name: 'History' }));

    await waitFor(() => expect(screen.getByText('Not settled')).toBeInTheDocument());
    expect(screen.getByText('Nobody has costed this yet')).toBeInTheDocument();
  });

  it('does not fetch history until the tab is opened', async () => {
    renderPage();

    await waitFor(() => expect(screen.getByRole('tab', { name: 'Upcoming' })).toBeInTheDocument());
    expect(api.listSessionHistory).not.toHaveBeenCalled();
  });

  it('reads an empty history once and keeps a stable empty state', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockResolvedValue([]);

    renderPage();
    await user.click(await screen.findByRole('tab', { name: 'History' }));

    expect(await screen.findByText('No sessions have been played yet')).toBeInTheDocument();
    await settle();
    expect(screen.getByText('No sessions have been played yet')).toBeInTheDocument();
    expect(api.listSessionHistory).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('tab', { name: 'Upcoming' }));
    await user.click(screen.getByRole('tab', { name: 'History' }));
    await settle();
    expect(api.listSessionHistory).toHaveBeenCalledTimes(1);
  });

  it('reads a failed history once and reads again only when the member retries', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockResolvedValue([]);
    vi.mocked(api.listSessionHistory).mockRejectedValueOnce(new Error('network down'));
    vi.spyOn(console, 'error').mockImplementation(() => {});

    renderPage();
    await user.click(await screen.findByRole('tab', { name: 'History' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('Could not load session history.');
    await settle();
    expect(screen.queryByText('No sessions have been played yet')).not.toBeInTheDocument();
    expect(api.listSessionHistory).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: 'Retry' }));

    expect(await screen.findByText('No sessions have been played yet')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(api.listSessionHistory).toHaveBeenCalledTimes(2);
  });
});

describe('Sessions schedule and history reach', () => {
  it('reaches each of 3 upcoming and 75 past sessions, and a reload keeps the selected view', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockResolvedValue([1, 2, 3].map((n) => makeSession({ id: `up-${n}`, title: `Upcoming game ${n}` })));
    serveHistory(pastSessions(75));

    const first = renderPage();
    for (const n of [1, 2, 3]) expect(await screen.findByText(`Upcoming game ${n}`)).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: 'History' }));
    expect(await screen.findByText('Past game 1')).toBeInTheDocument();
    expect(screen.getByText('Past game 50')).toBeInTheDocument();
    expect(screen.queryByText('Past game 51')).not.toBeInTheDocument();
    const shown = screen.getByText('Showing 50 of 75 sessions');
    expect(shown).toHaveAttribute('role', 'status');
    expect(shown).toHaveAttribute('aria-live', 'polite');

    await user.click(screen.getByRole('button', { name: 'Load more sessions' }));
    expect(await screen.findByText('Past game 75')).toBeInTheDocument();
    for (let n = 1; n <= 75; n++) expect(screen.getByText(`Past game ${n}`)).toBeInTheDocument();
    expect(screen.getAllByRole('link', { name: 'See the split' })).toHaveLength(75);
    expect(screen.getByText('Showing 75 of 75 sessions')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Load more sessions' })).not.toBeInTheDocument();
    expect(api.listSessionHistory).toHaveBeenCalledTimes(2);
    expect(api.listSessionHistory).toHaveBeenNthCalledWith(1, 50, 0, {});
    expect(api.listSessionHistory).toHaveBeenNthCalledWith(2, 50, 50, {});

    // A reload, or a link that is sent to another member, opens the same view.
    const url = currentUrl();
    expect(url).toBe('/sessions?view=history');
    first.unmount();
    renderPage(url);
    expect(screen.getByRole('tab', { name: 'History' })).toHaveAttribute('aria-selected', 'true');
    expect(await screen.findByText('Past game 1')).toBeInTheDocument();
    expect(screen.queryByText('Upcoming game 1')).not.toBeInTheDocument();
  });

  it('returns to the earlier view on browser Back', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockResolvedValue([makeSession({ title: 'Sunday Social' })]);
    serveHistory(pastSessions(1));

    renderPage();
    await user.click(await screen.findByRole('tab', { name: 'History' }));
    expect(await screen.findByText('Past game 1')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Browser back' }));

    expect(currentUrl()).toBe('/sessions');
    expect(screen.getByRole('tab', { name: 'Upcoming' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByText('Sunday Social')).toBeInTheDocument();
  });

  it('falls back to the defaults when the URL has an unknown view or a malformed date', async () => {
    vi.mocked(api.listSessions).mockResolvedValue([makeSession({ title: 'Sunday Social' })]);

    const unknownView = renderPage('/sessions?view=everything&from=2026-08-01');
    expect(screen.getByRole('tab', { name: 'Upcoming' })).toHaveAttribute('aria-selected', 'true');
    expect(await screen.findByText('Sunday Social')).toBeInTheDocument();
    expect(api.listSessionHistory).not.toHaveBeenCalled();
    unknownView.unmount();

    renderPage('/sessions?view=history&from=last-week&to=2026-02-30');
    expect(await screen.findByText('No sessions have been played yet')).toBeInTheDocument();
    expect(screen.getByLabelText('From')).toHaveValue('');
    expect(screen.getByLabelText('To')).toHaveValue('');
    expect(api.listSessionHistory).toHaveBeenCalledTimes(1);
    expect(api.listSessionHistory).toHaveBeenCalledWith(50, 0, {});
  });

  it('moves between the views with the arrow keys', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockResolvedValue([]);

    renderPage();
    const upcomingTab = await screen.findByRole('tab', { name: 'Upcoming' });
    const historyTab = screen.getByRole('tab', { name: 'History' });
    expect(upcomingTab).toHaveAttribute('tabindex', '0');
    expect(historyTab).toHaveAttribute('tabindex', '-1');

    upcomingTab.focus();
    await user.keyboard('{ArrowRight}');
    expect(historyTab).toHaveFocus();
    expect(historyTab).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tabpanel', { name: 'History' })).toBeInTheDocument();
    expect(currentUrl()).toBe('/sessions?view=history');

    await user.keyboard('{ArrowLeft}');
    expect(upcomingTab).toHaveFocus();
    expect(screen.getByRole('tabpanel', { name: 'Upcoming' })).toBeInTheDocument();
  });
});

describe('Sessions history paging', () => {
  it('keeps the loaded pages and offers Retry when the next page fails, without a read loop', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockResolvedValue([]);
    const all = pastSessions(75);
    vi.mocked(api.listSessionHistory)
      .mockResolvedValueOnce({ items: all.slice(0, 50), total: 75 })
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValueOnce({ items: all.slice(50), total: 75 });
    vi.spyOn(console, 'error').mockImplementation(() => {});

    renderPage('/sessions?view=history');
    expect(await screen.findByText('Past game 50')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Load more sessions' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('Could not load more sessions.');
    await settle();
    expect(api.listSessionHistory).toHaveBeenCalledTimes(2);
    expect(screen.getByText('Past game 1')).toBeInTheDocument();
    expect(screen.getByText('Past game 50')).toBeInTheDocument();
    expect(screen.getByText('Showing 50 of 75 sessions')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Retry' }));

    expect(await screen.findByText('Past game 75')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByText('Showing 75 of 75 sessions')).toBeInTheDocument();
    // Retry is gone, so focus stays in the list and does not fall to the page top.
    await waitFor(() => expect(screen.getByText('Showing 75 of 75 sessions')).toHaveFocus());
    expect(api.listSessionHistory).toHaveBeenCalledTimes(3);
    expect(api.listSessionHistory).toHaveBeenLastCalledWith(50, 50, {});
  });

  it('loads the next page from the keyboard and keeps focus in the list when all are loaded', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockResolvedValue([]);
    serveHistory(pastSessions(51));

    renderPage('/sessions?view=history');
    const more = await screen.findByRole('button', { name: 'Load more sessions' });
    more.focus();
    await user.keyboard('{Enter}');

    expect(await screen.findByText('Past game 51')).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText('Showing 51 of 51 sessions')).toHaveFocus());
  });

  it('does not offer Load more when the first page holds every session', async () => {
    vi.mocked(api.listSessions).mockResolvedValue([]);
    serveHistory(pastSessions(50));

    renderPage('/sessions?view=history');

    expect(await screen.findByText('Showing 50 of 50 sessions')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Load more sessions' })).not.toBeInTheDocument();
  });
});

describe('Sessions history date filters', () => {
  it('reads the dates from the URL and sends them to the server', async () => {
    vi.mocked(api.listSessions).mockResolvedValue([]);
    serveHistory(pastSessions(2));

    renderPage('/sessions?view=history&from=2026-07-01&to=2026-09-30');

    expect(await screen.findByText('Past game 1')).toBeInTheDocument();
    expect(screen.getByLabelText('From')).toHaveValue('2026-07-01');
    expect(screen.getByLabelText('To')).toHaveValue('2026-09-30');
    expect(api.listSessionHistory).toHaveBeenCalledTimes(1);
    expect(api.listSessionHistory).toHaveBeenCalledWith(50, 0, { from: '2026-07-01', to: '2026-09-30' });
  });

  it('writes a changed date to the URL and starts paging again from the first page', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockResolvedValue([]);
    serveHistory(pastSessions(75));

    renderPage('/sessions?view=history');
    await user.click(await screen.findByRole('button', { name: 'Load more sessions' }));
    expect(await screen.findByText('Past game 75')).toBeInTheDocument();

    serveHistory(pastSessions(60).map((session) => ({ ...session, title: `Winter ${session.title}` })));
    fireEvent.change(screen.getByLabelText('From'), { target: { value: '2026-06-01' } });

    expect(await screen.findByText('Winter Past game 50')).toBeInTheDocument();
    expect(screen.queryByText('Past game 75')).not.toBeInTheDocument();
    expect(screen.queryByText('Winter Past game 51')).not.toBeInTheDocument();
    expect(screen.getByText('Showing 50 of 60 sessions')).toBeInTheDocument();
    expect(currentUrl()).toBe('/sessions?view=history&from=2026-06-01');
    expect(api.listSessionHistory).toHaveBeenLastCalledWith(50, 0, { from: '2026-06-01' });

    await user.click(screen.getByRole('button', { name: 'Load more sessions' }));
    expect(await screen.findByText('Winter Past game 60')).toBeInTheDocument();
    expect(api.listSessionHistory).toHaveBeenLastCalledWith(50, 50, { from: '2026-06-01' });
    await settle();
    expect(api.listSessionHistory).toHaveBeenCalledTimes(4);
  });

  it('says when no session matches the dates, and clears them', async () => {
    const user = userEvent.setup();
    vi.mocked(api.listSessions).mockResolvedValue([]);

    renderPage('/sessions?view=history&from=2020-01-01&to=2020-01-31');

    expect(await screen.findByText('No sessions between these dates')).toBeInTheDocument();
    expect(screen.queryByText('No sessions have been played yet')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Clear dates' }));

    expect(await screen.findByText('No sessions have been played yet')).toBeInTheDocument();
    expect(currentUrl()).toBe('/sessions?view=history');
    expect(screen.queryByRole('button', { name: 'Clear dates' })).not.toBeInTheDocument();
    expect(api.listSessionHistory).toHaveBeenLastCalledWith(50, 0, {});
  });

  it('asks for a valid range and does not read when the from date is after the to date', async () => {
    vi.mocked(api.listSessions).mockResolvedValue([]);
    serveHistory(pastSessions(1));

    renderPage('/sessions?view=history&from=2026-09-30&to=2026-07-01');

    expect(await screen.findByRole('alert')).toHaveTextContent('The from date must be on or before the to date.');
    expect(screen.getByLabelText('From')).toHaveAttribute('aria-invalid', 'true');
    await settle();
    expect(api.listSessionHistory).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('To'), { target: { value: '2026-10-31' } });

    expect(await screen.findByText('Past game 1')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(api.listSessionHistory).toHaveBeenCalledTimes(1);
    expect(api.listSessionHistory).toHaveBeenCalledWith(50, 0, { from: '2026-09-30', to: '2026-10-31' });
  });
});
