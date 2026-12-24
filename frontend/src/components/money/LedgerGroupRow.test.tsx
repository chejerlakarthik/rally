import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { CorrectionHistoryItem, LedgerActivityView, LedgerExpenseView, LedgerGameView } from '../../types';
import { api } from '../../services/api';
import LedgerList from './LedgerList';

vi.mock('../../services/api', () => ({ api: { reverseTransaction: vi.fn() } }));
beforeEach(() => { vi.resetAllMocks(); });

const game: LedgerGameView = {
  session_id: 's1', title: 'Game - 22/09', played_date: '2026-09-22', date_basis: 'title', source: 'splitwise',
  total_charged_cents: 1900, reversed: false, source_count: 2,
  shares: [
    { id: 'p1', user_id: 'u1', member_name: 'Alice', inactive: false, charge_cents: 700, paid_cents: 0, amount_cents: -700, balance_after_cents: 9300 },
    { id: 'p2', user_id: 'u2', member_name: 'Bob', inactive: false, charge_cents: 700, paid_cents: 0, amount_cents: -700, balance_after_cents: -700 },
    { id: 'p3', member_name: 'Former', inactive: true, charge_cents: 500, paid_cents: 0, amount_cents: -500, balance_after_cents: 0 },
  ],
};
const activity = (value = game): LedgerActivityView => ({ id: 'a1', occurred_at: '2026-09-23T00:00:00+10:00', game: value });

describe('Grouped game ledger', () => {
  it('shows one collapsed game, then all shares and balances on expansion', async () => {
    const user = userEvent.setup();
    render(<LedgerList entries={[activity()]} showMember userId="u1" />);
    expect(screen.getAllByText('Game - 22/09')).toHaveLength(1);
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    expect(screen.getByText('$19.00')).toBeInTheDocument();
    expect(screen.getByText('Total charged')).toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
    const button = screen.getByRole('button', { name: 'Show shares for Game - 22/09' });
    expect(button).toHaveAttribute('aria-expanded', 'false');
    await user.click(button);
    expect(button).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('Played 22 Sep 2026 · Recorded 23 Sep 2026')).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Balance after' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Share' })).toBeInTheDocument();
    expect(within(screen.getByRole('row', { name: /Alice/ })).getByText('$93.00')).toBeInTheDocument();
    expect(within(screen.getByRole('row', { name: /Former/ })).getByText('Inactive')).toBeInTheDocument();
    expect(screen.getByText(/Includes the regular and extra-hour charges/)).toBeInTheDocument();
    await user.click(button);
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('does not count a member an amend removed', () => {
    const value: LedgerGameView = { ...game, shares: [
      ...game.shares,
      { id: 'p4', user_id: 'u4', member_name: 'Mia', inactive: false, charge_cents: 0, paid_cents: 0, amount_cents: 0, balance_after_cents: 0, former: true },
    ] };
    render(<LedgerList entries={[activity(value)]} showMember userId="u1" />);
    expect(screen.getByText('3 members')).toBeInTheDocument();
  });

  it('keeps all shares visible in mine mode and supports keyboard expansion', async () => {
    const user = userEvent.setup();
    render(<LedgerList entries={[activity()]} userId="u1" />);
    expect(screen.getByText('Your share $7.00')).toBeInTheDocument();
    await user.tab();
    await user.keyboard('{Enter}');
    expect(screen.getByRole('row', { name: /Bob/ })).toBeInTheDocument();
    expect(screen.getByRole('row', { name: /Former/ })).toBeInTheDocument();
    await user.keyboard(' ');
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('separates a payer’s full payment from their own share and net balance change', async () => {
    const value: LedgerGameView = { ...game, source_count: 1, total_charged_cents: 900, shares: [
      { ...game.shares[0], charge_cents: 300, paid_cents: 900, amount_cents: 600, balance_after_cents: 9900 },
      { ...game.shares[1], charge_cents: 600, amount_cents: -600, balance_after_cents: -1300 },
    ] };
    const user = userEvent.setup();
    render(<LedgerList entries={[activity(value)]} userId="u1" />);
    expect(screen.getByText('Your share $3.00')).toBeInTheDocument();
    await user.click(screen.getByRole('button'));
    expect(screen.getByText('Paid $9.00 for the group. Balance change: +$6.00.')).toBeInTheDocument();
    expect(within(screen.getByRole('row', { name: /Alice/ })).getByText('$3.00')).toBeInTheDocument();
  });

  it('shows native guest charges and zero shares without a Splitwise badge', async () => {
    const value: LedgerGameView = { ...game, source: undefined, reversed: true, source_count: 1, shares: [
      { ...game.shares[0], guest_names: ['Guest One'] }, { ...game.shares[1], charge_cents: 0 },
    ] };
    const user = userEvent.setup(); render(<LedgerList entries={[activity(value)]} />);
    await user.click(screen.getByRole('button'));
    expect(screen.getByText('Includes guest: Guest One')).toBeInTheDocument();
    expect(within(screen.getByRole('row', { name: /Bob/ })).getByText('$0.00')).toBeInTheDocument();
    expect(screen.queryByText('Source: Splitwise')).not.toBeInTheDocument();
    expect(screen.getByText('Reversed')).toBeInTheDocument();
  });
});

const dinner: LedgerExpenseView = {
  transaction_id: 'txn-dinner', description: 'Team dinner', occurred_on: '2026-11-18', category: 'food',
  total_cents: 8400, payer: { user_id: 'u1', name: 'Priya', bank: false }, split_method: 'equal',
  reversed: false, amended: false, shares_available: true,
  shares: [
    { id: 'x1', user_id: 'u1', member_name: 'Priya', inactive: false, share_cents: 2800, paid_cents: 8400, amount_cents: 5600, balance_after_cents: 7600 },
    { id: 'x2', user_id: 'u2', member_name: 'Marcus', inactive: false, share_cents: 2800, paid_cents: 0, amount_cents: -2800, balance_after_cents: 200 },
    { id: 'x3', user_id: 'u3', member_name: 'Tom', inactive: false, share_cents: 2800, paid_cents: 0, amount_cents: -2800, balance_after_cents: -800 },
  ],
};
const expenseActivity = (value: Partial<LedgerExpenseView> = {}): LedgerActivityView => ({ id: 'x', occurred_at: '2026-11-18T02:00:00Z', expense: { ...dinner, ...value } });
const amended: CorrectionHistoryItem = {
  action: 'amended', recorded_at: '2026-12-24T03:00:00Z', actor_name: 'Karthik', reason: 'Venue charged $29/h for the extra court.',
  old_total_cents: 19499, new_total_cents: 19299,
  changes: [
    { user_id: 'u1', member_name: 'Hari', old_cents: 2438, new_cents: 2413 },
    { user_id: 'u2', member_name: 'Karthik', old_cents: 4875, new_cents: 4825 },
    { user_id: 'u3', member_name: 'Same', old_cents: 100, new_cents: 100 },
  ],
};
const renderList = (entries: LedgerActivityView[], props: { showMember?: boolean; userId?: string; onChanged?: () => void } = {}) =>
  render(<MemoryRouter><LedgerList entries={entries} {...props} /></MemoryRouter>);

describe('Grouped shared expense', () => {
  it('shows one row with total, members, payer and your share, then the shares with the payer line', async () => {
    const user = userEvent.setup();
    renderList([expenseActivity()], { userId: 'u2' });
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    expect(screen.getByRole('img', { name: 'Food and drink' })).toBeInTheDocument();
    expect(screen.getByText('$84.00')).toBeInTheDocument();
    expect(screen.getByText('18 Nov 2026 · Shared expense')).toBeInTheDocument();
    expect(screen.getByText('3 members')).toBeInTheDocument();
    expect(screen.getByText('Paid by Priya')).toBeInTheDocument();
    expect(screen.getByText('Your share $28.00')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Show shares for Team dinner' }));
    const region = screen.getByRole('region', { name: 'Team dinner shares' });
    expect(within(region).getByText('Paid $84.00 for the group. Balance change: +$56.00.')).toBeInTheDocument();
    expect(within(screen.getByRole('row', { name: /Tom/ })).getByText('-$8.00')).toBeInTheDocument();
    expect(region).toHaveTextContent('Balances are after this expense was recorded.');
    expect(screen.queryByRole('region', { name: 'History' })).not.toBeInTheDocument();
  });

  it('shows a $0 share for a payer who did not share, and names the club bank', async () => {
    const user = userEvent.setup();
    renderList([
      expenseActivity({ shares: [{ ...dinner.shares[0], share_cents: 0, amount_cents: 8400 }, ...dinner.shares.slice(1)] }),
      { id: 'y', occurred_at: '2026-11-18T02:00:00Z', expense: { ...dinner, transaction_id: 'txn-coffee', description: 'Coffee', category: undefined, payer: { name: 'Club bank', bank: true }, shares: dinner.shares.slice(1) } },
    ], { showMember: true });
    expect(screen.getAllByText('2 members')).toHaveLength(2);
    expect(screen.getByText('Paid by club bank')).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Shared expense' })).toBeInTheDocument();
    expect(screen.queryByText(/Your share/)).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Show shares for Team dinner' }));
    expect(within(screen.getByRole('row', { name: /Priya/ })).getByText('$0.00')).toBeInTheDocument();
  });

  it('falls back to balance changes when shares cannot be rebuilt', async () => {
    const user = userEvent.setup();
    renderList([expenseActivity({ shares_available: false })], { userId: 'u1' });
    expect(screen.getByText('Your balance change $56.00')).toBeInTheDocument();
    await user.click(screen.getByRole('button'));
    expect(screen.getByText('Shares unavailable; showing balance changes.')).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Balance change' })).toBeInTheDocument();
    expect(within(screen.getByRole('row', { name: /Priya/ })).getByText('+$56.00')).toBeInTheDocument();
    expect(screen.queryByText(/Paid \$84.00 for the group/)).not.toBeInTheDocument();
  });

  it('labels an amended chain, shows its reason and lists the history newest first', async () => {
    const reversedEarlier: CorrectionHistoryItem = { ...amended, action: 'amended', recorded_at: '2026-12-20T03:00:00Z', reason: 'First fix', old_total_cents: 20000, new_total_cents: 19499, changes: [] };
    const user = userEvent.setup();
    renderList([expenseActivity({ amended: true, reason: amended.reason, history: [reversedEarlier, amended] })]);
    expect(screen.getByText('Amended')).toBeInTheDocument();
    expect(screen.getByText(`Reason: ${amended.reason}`)).toBeInTheDocument();
    await user.click(screen.getByRole('button'));
    const history = screen.getByRole('region', { name: 'History' });
    const items = within(history).getAllByRole('listitem');
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent(`Amended on 24 Dec 2026 by Karthik. Reason: ${amended.reason}`);
    expect(items[0]).toHaveTextContent('Total $194.99 → $192.99');
    expect(items[0]).toHaveTextContent('Hari $24.38 → $24.13 · Karthik $48.75 → $48.25');
    expect(items[0]).not.toHaveTextContent('Same');
    expect(items[1]).toHaveTextContent('First fix');
    expect(screen.getByText('Balances are recalculated from the amended figures.')).toBeInTheDocument();
  });

  it('greys a reversed chain and offers no actions on it', async () => {
    const reversal: CorrectionHistoryItem = { action: 'reversed', recorded_at: '2026-12-24T03:00:00Z', actor_name: 'Karthik', reason: 'Recorded twice', old_total_cents: 8400, changes: [{ user_id: 'u2', member_name: 'Marcus', old_cents: 2800, new_cents: 0 }] };
    const user = userEvent.setup();
    renderList([expenseActivity({ reversed: true, reason: 'Recorded twice', history: [reversal] })], { onChanged: () => {} });
    expect(screen.getByText('Reversed')).toBeInTheDocument();
    expect(screen.getByText('$84.00')).toHaveClass('line-through');
    await user.click(screen.getByRole('button'));
    expect(screen.getByRole('region', { name: 'History' })).toHaveTextContent('Reversed on 24 Dec 2026 by Karthik. Reason: Recorded twice');
    expect(screen.getByRole('region', { name: 'History' })).toHaveTextContent('Total $84.00 → $0.00');
    expect(screen.getByText(/no longer count toward balances/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Reverse/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Amend/ })).not.toBeInTheDocument();
  });
});

describe('Grouped row admin actions', () => {
  it('offers Amend and Reverse to an admin only', async () => {
    const user = userEvent.setup();
    const { unmount } = renderList([expenseActivity()]);
    await user.click(screen.getByRole('button'));
    expect(screen.queryByRole('link', { name: /Amend/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Reverse/ })).not.toBeInTheDocument();
    unmount();

    renderList([expenseActivity(), { id: 'g', occurred_at: '2026-12-23T00:00:00+11:00', game: { ...game, source: undefined, transaction_id: 'txn-game', settlement_id: 'st1' } }], { onChanged: () => {} });
    await user.click(screen.getByRole('button', { name: 'Show shares for Team dinner' }));
    await user.click(screen.getByRole('button', { name: 'Show shares for Game - 22/09' }));
    expect(screen.getByRole('link', { name: 'Amend Team dinner' })).toHaveAttribute('href', '/admin/transactions/txn-dinner/amend');
    expect(screen.getByRole('link', { name: 'Amend Game - 22/09' })).toHaveAttribute('href', '/admin/transactions/txn-game/amend');
    expect(screen.getByRole('button', { name: 'Reverse Game - 22/09' })).toBeInTheDocument();
  });

  it('offers nothing on imported history or a game without a transaction', async () => {
    const user = userEvent.setup();
    renderList([activity({ ...game, transaction_id: 'txn-imported' }), { ...activity({ ...game, source: undefined, title: 'Old game' }), id: 'a2' }], { onChanged: () => {} });
    for (const button of screen.getAllByRole('button')) await user.click(button);
    expect(screen.queryByRole('link', { name: /Amend/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Reverse/ })).not.toBeInTheDocument();
  });

  it('reverses the whole expense with a reason and refreshes the ledger', async () => {
    vi.mocked(api.reverseTransaction).mockResolvedValue({ id: 'r1' } as never);
    const onChanged = vi.fn();
    const user = userEvent.setup();
    renderList([expenseActivity()], { onChanged });
    await user.click(screen.getByRole('button', { name: 'Show shares for Team dinner' }));
    await user.click(screen.getByRole('button', { name: 'Reverse Team dinner' }));
    expect(screen.getByRole('group', { name: 'Reverse Team dinner?' })).toHaveTextContent('every member who shared it');
    await user.type(screen.getByLabelText('Reason (required)'), 'Recorded twice');
    await user.click(screen.getByRole('button', { name: 'Reverse expense' }));
    await vi.waitFor(() => expect(onChanged).toHaveBeenCalledTimes(1));
    expect(api.reverseTransaction).toHaveBeenCalledWith('txn-dinner', { reason: 'Recorded twice', request_id: expect.any(String) });
  });

  it('marks an amended game and keeps its note about recalculated balances', async () => {
    const user = userEvent.setup();
    renderList([activity({ ...game, source: undefined, amended: true, reason: 'Venue rate', history: [amended] })]);
    expect(screen.getByText('Amended')).toBeInTheDocument();
    await user.click(screen.getByRole('button'));
    expect(screen.getByText('Balances are recalculated from the amended figures.')).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'History' })).toBeInTheDocument();
  });
});
