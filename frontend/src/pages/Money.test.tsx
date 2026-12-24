import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import Money from './Money';
import { useAuth } from '../context/useAuth';
import { api } from '../services/api';
import type { LedgerEntryView, PlayerBalance } from '../types';

vi.mock('../context/useAuth', () => ({ useAuth: vi.fn() }));
vi.mock('../services/api', () => ({
  api: {
    listBalances: vi.fn(),
    getMyBalance: vi.fn(),
    getMySpend: vi.fn(),
    getLedgerActivity: vi.fn(),
    getClub: vi.fn(),
    getClubPosition: vi.fn(),
    recordTopup: vi.fn(),
    nudgeBalance: vi.fn(),
    listBalanceCorrections: vi.fn(),
    correctAssetBalance: vi.fn(),
  },
}));

const balances: PlayerBalance[] = [
  { user_id: 'u1', name: 'Karthik', balance_cents: 4250 },
  { user_id: 'u2', name: 'Priya', balance_cents: 3100 },
  { user_id: 'u3', name: 'Jono', balance_cents: -825 },
];

const entries: LedgerEntryView[] = [
  {
    id: 'e1', transaction_id: 't1',
    occurred_at: '2026-08-25T21:15:00+10:00',
    kind: 'session_settlement', category: 'session', member_name: 'Karthik', inactive: false,
    description: 'Tuesday session',
    amount_cents: -2790,
    balance_after_cents: 4250,
    reversed: false,
  },
  {
    id: 'e2', transaction_id: 't2',
    occurred_at: '2026-08-19T09:02:00+10:00',
    kind: 'player_topup', category: 'topup', member_name: 'Karthik', inactive: false,
    description: 'Bank transfer',
    amount_cents: 5000,
    balance_after_cents: 7040,
    reversed: false,
  },
];

function mockAuth({ isAdmin = false } = {}) {
  vi.mocked(useAuth).mockReturnValue({
    user: { id: 'u1', name: 'Karthik' },
    isAdmin,
    isApproved: true,
  } as unknown as ReturnType<typeof useAuth>);
}

function renderPage(path = '/money') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Money />
    </MemoryRouter>
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.listBalanceCorrections).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(api.listBalances).mockResolvedValue(balances);
  vi.mocked(api.getMyBalance).mockResolvedValue({ balance_cents: 4250, state: 'ok' });
  vi.mocked(api.getMySpend).mockResolvedValue({
    year: 2026, as_of: '2026-02-10', recorded_from: '2025-12-05',
    ytd_cents: 12345, all_time_cents: 24567,
    months: [{ month: 1, amount_cents: 10000, session_count: 4 }, { month: 2, amount_cents: 2345, session_count: 1 }],
  });
  vi.mocked(api.getLedgerActivity).mockResolvedValue({ items: entries.map((entry) => ({ id: entry.id, occurred_at: entry.occurred_at, entry })), total: 2 });
  vi.mocked(api.nudgeBalance).mockResolvedValue({
    notification_id: 'notice-1', balance_cents: -825, push_sent: false, delivery_state: 'pending',
    next_allowed_at: '2026-10-08T12:00:00Z',
  });
});

describe('Money', () => {
  it('offers Analytics as the fourth tab and shows personal spend', async () => {
    mockAuth();
    renderPage();
    const tabs = await screen.findAllByRole('tab');
    expect(tabs.map((tab) => tab.textContent)).toEqual(['Balances', 'Ledger', 'Club assets', 'Analytics']);
    await userEvent.click(screen.getByRole('tab', { name: 'Analytics' }));
    expect(await screen.findByText('$123.45')).toBeInTheDocument();
    expect(screen.getByText('$245.67')).toBeInTheDocument();
    expect(screen.getByText('Monthly spend & sessions · 2026')).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Sessions' })).toBeInTheDocument();
    expect(screen.getByRole('row', { name: 'Jan 4 $100.00' })).toBeInTheDocument();
    expect(screen.getByRole('row', { name: 'Feb 1 $23.45' })).toBeInTheDocument();
    expect(screen.getByText(/Guests you pay for do not add to your session count/)).toBeInTheDocument();
    expect(screen.getByText('$100.00')).toBeInTheDocument();
    expect(screen.getByText('$23.45')).toBeInTheDocument();
    expect(screen.getByText('Recorded sessions since 5 Dec 2025')).toBeInTheDocument();
    expect(api.getMySpend).toHaveBeenCalledWith();
  });

  it('opens Analytics directly from the chip URL', async () => {
    mockAuth();
    renderPage('/money?tab=analytics');
    expect(await screen.findByText('Your badminton spend')).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Analytics' })).toHaveAttribute('aria-selected', 'true');
  });

  it('keeps an Analytics failure separate from balances and offers retry', async () => {
    mockAuth();
    vi.mocked(api.getMySpend).mockRejectedValueOnce(new Error('network'));
    renderPage('/money?tab=analytics');
    expect(await screen.findByRole('alert')).toHaveTextContent('Could not load your spend');
    expect(screen.queryByText('Your balance')).not.toBeInTheDocument();
    expect(screen.queryByText('$0.00')).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('$123.45')).toBeInTheDocument();
  });

  it('shows a loading state instead of a zero spend', async () => {
    mockAuth();
    vi.mocked(api.getMySpend).mockReturnValueOnce(new Promise(() => {}));
    renderPage('/money?tab=analytics');
    expect(await screen.findByRole('status')).toHaveTextContent('Loading your spend');
    expect(screen.queryByText('$0.00')).not.toBeInTheDocument();
  });

  it('explains empty personal history', async () => {
    mockAuth();
    vi.mocked(api.getMySpend).mockResolvedValueOnce({
      year: 2026, as_of: '2026-01-01', recorded_from: null,
      ytd_cents: 0, all_time_cents: 0, months: [{ month: 1, amount_cents: 0, session_count: 0 }],
    });
    renderPage('/money?tab=analytics');
    expect(await screen.findByText('No recorded session charges yet')).toBeInTheDocument();
    expect(screen.getAllByText('$0.00')).toHaveLength(2);
    expect(screen.getByText(/Deposits do not count as spend/)).toBeInTheDocument();
  });

  it('shows zero sessions for a month without recorded games', async () => {
    mockAuth();
    vi.mocked(api.getMySpend).mockResolvedValueOnce({
      year: 2026, as_of: '2026-01-10', recorded_from: '2025-12-05',
      ytd_cents: 0, all_time_cents: 24567, months: [{ month: 1, amount_cents: 0, session_count: 0 }],
    });
    renderPage('/money?tab=analytics');
    expect(await screen.findByRole('row', { name: 'Jan 0 $0.00' })).toBeInTheDocument();
  });

  it('shows every member’s balance, not just the caller’s', async () => {
    mockAuth();
    renderPage();

    await waitFor(() => expect(screen.getByText('Karthik')).toBeInTheDocument());
    expect(screen.getByText('Priya')).toBeInTheDocument();
    expect(screen.getByText('Jono')).toBeInTheDocument();
    expect(screen.getByText('$31.00')).toBeInTheDocument();
  });

  it('shows a debt as a negative amount', async () => {
    mockAuth();
    renderPage();

    await waitFor(() => expect(screen.getByText('-$8.25')).toBeInTheDocument());
  });

  it('says how many members owe the club', async () => {
    mockAuth();
    renderPage();

    await waitFor(() => expect(screen.getByText('1 member owes the club')).toBeInTheDocument());
  });

  it('shows the caller’s own history with its running balance', async () => {
    mockAuth();
    const user = userEvent.setup();
    renderPage();

    await waitFor(() => expect(screen.getByText('Balances')).toBeInTheDocument());
    await user.click(screen.getByRole('tab', { name: 'Ledger' }));

    await waitFor(() => expect(screen.getByText('Tuesday session')).toBeInTheDocument());
    expect(screen.getByRole('img', { name: 'Top-up' })).toBeInTheDocument();
    expect(screen.getByText('+$50.00')).toBeInTheDocument();
    expect(screen.getByText('-$27.90')).toBeInTheDocument();
  });

  it('hides the top-up form from members who are not admins', async () => {
    mockAuth({ isAdmin: false });
    renderPage();

    await waitFor(() => expect(screen.getByText('Karthik')).toBeInTheDocument());
    expect(screen.queryByText('Record a top-up')).not.toBeInTheDocument();
  });

  it('links an admin to the shared expense form', async () => {
    mockAuth({ isAdmin: true });
    renderPage();

    expect(await screen.findByRole('link', { name: 'Record expense' })).toHaveAttribute('href', '/admin/expenses/new');
  });

  it('hides the shared expense link from members who are not admins', async () => {
    mockAuth({ isAdmin: false });
    renderPage();

    await waitFor(() => expect(screen.getByText('Karthik')).toBeInTheDocument());
    expect(screen.queryByRole('link', { name: 'Record expense' })).not.toBeInTheDocument();
  });

  it('offers the top-up form to an admin', async () => {
    mockAuth({ isAdmin: true });
    vi.mocked(api.getClub).mockResolvedValue({
      id: 'c1',
      name: 'Rally',
      venue_name: '',
      venue_address: '',
      created_at: '',
      updated_at: '',
      low_balance_threshold_cents: 2000,
    });
    renderPage();

    const opener = await screen.findByRole('button', { name: 'Record top-up', expanded: false });
    expect(screen.queryByLabelText('Member')).not.toBeInTheDocument();
    await userEvent.click(opener);
    expect(screen.getByLabelText('Member')).toHaveFocus();
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(opener).toHaveFocus();
    expect(api.recordTopup).not.toHaveBeenCalled();
  });

  it('lets an admin nudge a low-balance member once', async () => {
    mockAuth({ isAdmin: true });
    renderPage();

    const nudge = await screen.findByRole('button', { name: 'Remind Jono to top up' });
    expect(screen.queryByRole('button', { name: 'Remind Priya to top up' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Remind Karthik to top up' })).not.toBeInTheDocument();

    await userEvent.click(nudge);
    await waitFor(() => expect(api.nudgeBalance).toHaveBeenCalledWith('u3', expect.any(String)));
    expect(await screen.findByText('Push nudge queued for Jono.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Recorded' })).toBeDisabled();
  });

  it('explains when a nudge is saved without push delivery', async () => {
    mockAuth({ isAdmin: true });
    vi.mocked(api.nudgeBalance).mockResolvedValueOnce({
      notification_id: 'notice-2', balance_cents: -825, push_sent: false,
      next_allowed_at: '2026-10-08T12:00:00Z',
    });
    renderPage();

    await userEvent.click(await screen.findByRole('button', { name: 'Remind Jono to top up' }));
    expect(await screen.findByText("Jono's reminder is recorded in Rally; push is suppressed or unavailable.")).toBeInTheDocument();
  });

  it('reports a load failure instead of showing an empty ledger', async () => {
    mockAuth();
    vi.mocked(api.listBalances).mockRejectedValue(new Error('network'));
    renderPage();

    await waitFor(() =>
      expect(screen.getByText(/Could not load balances/)).toBeInTheDocument()
    );
  });
});

describe('Money — club assets', () => {
  const position = {
    assets: {
      bank_cents: 18500,
      court_credit_cents: 1700,
      shuttle_stock_cents: 3750,
      shuttle_stock_units: 9,
      total_cents: 23950,
      bank_as_of: "2026-10-04", court_credit_as_of: "2026-10-04",
      shuttle_audited_on: "2026-10-03", shuttle_stock_as_of: "2026-10-04",
    },
    liabilities: { player_balances_cents: 23950 },
    surplus_cents: 0,
    balanced: true,
    warnings: [],
  };

  function mockAdmin() {
    mockAuth({ isAdmin: true });
    vi.mocked(api.getClub).mockResolvedValue({
      id: 'c1',
      name: 'Rally',
      venue_name: '',
      venue_address: '',
      created_at: '',
      updated_at: '',
      low_balance_threshold_cents: 2000,
    });
  }

  it('shares the club assets tab with members who are not admins', async () => {
    mockAuth({ isAdmin: false });
    renderPage();

    await waitFor(() => expect(screen.getByText('Karthik')).toBeInTheDocument());
    expect(screen.getByRole('tab', { name: 'Club assets' })).toBeInTheDocument();
  });

  it('shows assets and audit dates to a member but hides admin forms', async () => {
    mockAuth();
    vi.mocked(api.getClubPosition).mockResolvedValue(position);
    const user = userEvent.setup();
    renderPage();
    await user.click(await screen.findByRole('tab', { name: 'Club assets' }));
    expect(screen.getByText('$185.00')).toBeInTheDocument();
    await user.click(screen.getByText('Reconciliation and audit details'));
    expect(screen.getByText('Audited on: 3 Oct 2026')).toBeVisible();
    expect(screen.getByText('Stock updated: 4 Oct 2026')).toBeInTheDocument();
    expect(screen.getAllByText('On: 4 Oct 2026')).toHaveLength(2);
    expect(screen.queryByText('Record court credit purchase')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Record shuttle purchase' })).not.toBeInTheDocument();
  });

  it('keeps the asset tab visible when an admin enters member preview', async () => {
    mockAdmin();
    vi.mocked(api.getClubPosition).mockResolvedValue(position);
    const user = userEvent.setup();
    const view = renderPage();
    await user.click(await screen.findByRole('tab', { name: 'Club assets' }));
    expect(screen.getByText('Record court credit purchase')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Record shuttle purchase', expanded: false })).toBeInTheDocument();
    mockAuth();
    view.rerender(<MemoryRouter><Money /></MemoryRouter>);
    expect(screen.getByRole('tab', { name: 'Club assets' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByText('$185.00')).toBeInTheDocument();
    expect(screen.queryByText('Record court credit purchase')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Record shuttle purchase' })).not.toBeInTheDocument();
  });

  it('shows a clear error and retry when assets cannot load', async () => {
    mockAuth();
    vi.mocked(api.getClubPosition).mockRejectedValueOnce(new Error('network')).mockResolvedValueOnce(position);
    const user = userEvent.setup(); renderPage();
    await user.click(await screen.findByRole('tab', { name: 'Club assets' }));
    expect(screen.getByRole('alert')).toHaveTextContent('Could not load club assets');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('$185.00')).toBeInTheDocument();
  });

  // The point of three asset lines rather than one total: only the first is cash.
  it('shows the three places club money sits', async () => {
    mockAdmin();
    vi.mocked(api.getClubPosition).mockResolvedValue(position);
    const user = userEvent.setup();
    renderPage();

    await waitFor(() => expect(screen.getByRole('tab', { name: 'Club assets' })).toBeInTheDocument());
    await user.click(screen.getByRole('tab', { name: 'Club assets' }));

    expect(screen.getByText('Bank Account balance')).toBeInTheDocument();
    expect(screen.getByText('$185.00')).toBeInTheDocument();
    expect(screen.getByText('Unused Court Credit')).toBeInTheDocument();
    expect(screen.getByText('$17.00')).toBeInTheDocument();
    expect(screen.getByText('Shuttles available')).toBeInTheDocument();
    expect(screen.getByText('9 shuttles in the bag')).toBeInTheDocument();
    expect(screen.getByText(/The books balance/)).toBeInTheDocument();
  });

  it('surfaces a warning that the club cannot pay for the next session', async () => {
    mockAdmin();
    vi.mocked(api.getClubPosition).mockResolvedValue({
      ...position,
      warnings: [
        {
          code: 'court_credit_short',
          message: 'Court credit covers $17.00; the next session needs $60.00.',
          next_session_id: 's1',
        },
      ],
    });
    const user = userEvent.setup();
    renderPage();

    await waitFor(() => expect(screen.getByRole('tab', { name: 'Club assets' })).toBeInTheDocument());
    await user.click(screen.getByRole('tab', { name: 'Club assets' }));

    expect(screen.getByText(/the next session needs \$60\.00/)).toBeInTheDocument();
  });

  it('says plainly when the books do not balance', async () => {
    mockAdmin();
    vi.mocked(api.getClubPosition).mockResolvedValue({ ...position, balanced: false });
    const user = userEvent.setup();
    renderPage();

    await waitFor(() => expect(screen.getByRole('tab', { name: 'Club assets' })).toBeInTheDocument());
    await user.click(screen.getByRole('tab', { name: 'Club assets' }));

    expect(screen.getByText(/The books do not balance/)).toBeInTheDocument();
  });
});
