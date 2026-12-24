import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { api } from '../../services/api';
import LedgerList from './LedgerList';
import type { LedgerActivityView } from '../../types';

vi.mock('../../services/api', () => ({ api: { reverseTransaction: vi.fn() } }));
beforeEach(() => { vi.resetAllMocks(); });

function entry(id: string, category: string, description: string, overrides: Record<string, unknown> = {}): LedgerActivityView {
  return {
    id, occurred_at: '2026-11-18T02:00:00Z',
    entry: { id, transaction_id: `txn-${id}`, occurred_at: '2026-11-18T02:00:00Z', kind: 'shared_expense', description, category, member_name: 'Priya', inactive: false, amount_cents: -450, balance_after_cents: 1550, reversed: false, ...overrides },
  } as LedgerActivityView;
}

describe('LedgerList shared expenses', () => {
  it('shows a cup for coffee, cutlery for a meal and a receipt otherwise', () => {
    render(<LedgerList entries={[entry('a', 'coffee', 'Coffee after training'), entry('b', 'food', 'Team dinner'), entry('c', 'other', "Friday at Joe's")]} />);
    expect(screen.getByRole('img', { name: 'Coffee' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Food and drink' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Other transaction' })).toBeInTheDocument();
  });
});

describe('LedgerList single entries', () => {
  const rows = [
    entry('a', 'coffee', 'Coffee after training'),
    entry('c', 'topup', 'Bank transfer', { kind: 'player_topup' }),
    entry('d', 'reversal', 'Reversal of Team dinner', { kind: 'reversal' }),
  ];

  // Shared expenses arrive as grouped rows, which carry the admin actions. A
  // single entry never offers one, even to an admin.
  it('offers no amend or reverse action on a single entry', () => {
    render(<LedgerList entries={rows} onChanged={() => {}} />);
    expect(screen.queryByRole('button', { name: /Reverse/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Amend/ })).not.toBeInTheDocument();
    expect(api.reverseTransaction).not.toHaveBeenCalled();
  });
});
