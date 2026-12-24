import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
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

  it('offers reviewed changes for live native top-ups only', () => {
    render(<MemoryRouter><LedgerList entries={[
      ...rows,
      entry('e', 'topup', 'Reversed deposit', { kind: 'player_topup', reversed: true }),
      entry('f', 'topup', 'Imported deposit', { kind: 'splitwise_import', source: 'splitwise' }),
    ]} onChanged={() => {}} /></MemoryRouter>);
    expect(screen.getByRole('link', { name: 'Amend Bank transfer' })).toHaveAttribute('href', '/admin/transactions/txn-c/amend');
    expect(screen.getByRole('link', { name: 'Reverse Bank transfer' })).toHaveAttribute('href', '/admin/transactions/txn-c/amend?action=reverse');
    expect(screen.getAllByRole('link')).toHaveLength(2);
    expect(api.reverseTransaction).not.toHaveBeenCalled();
  });

  it('hides top-up actions for members', () => {
    render(<LedgerList entries={rows} />);
    expect(screen.queryByRole('link', { name: /Amend|Reverse/ })).not.toBeInTheDocument();
  });
});
