import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import Sessions from './Sessions';
import { api } from '../services/api';
import { useAuth } from '../context/useAuth';
import type { Session } from '../types';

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

function renderPage() {
  return render(
    <MemoryRouter>
      <Sessions />
    </MemoryRouter>
  );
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
