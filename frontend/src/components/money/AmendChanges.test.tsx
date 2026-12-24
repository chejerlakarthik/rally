import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import AmendChanges from './AmendChanges';
import type { AmendPreview } from '../../types';

const base: AmendPreview = {
  kind: 'shared_expense', transaction_id: 't1', fingerprint: 'f', title: 'Coffee',
  old_total_cents: 900, new_total_cents: 900,
  changes: [{ user_id: 'u1', member_name: 'Priya', old_cents: 450, new_cents: 450 }],
  assets: { before: { bank_cents: 1000, court_credit_cents: 0, shuttle_units: 12, shuttle_value_cents: 5000 }, after: { bank_cents: 1000, court_credit_cents: 0, shuttle_units: 12, shuttle_value_cents: 5000 } },
};

describe('Amend changes', () => {
  it('says when no amount changes and hides unchanged assets that were not asked for', () => {
    render(<AmendChanges preview={base} noun="share" assets={[]} />);
    expect(screen.getByRole('status')).toHaveTextContent('No member’s share changes yet.');
    expect(screen.queryByText('Club assets')).not.toBeInTheDocument();
  });

  it('reads per-field before and after assets, and marks negative stock', () => {
    const assets = {
      bank_cents: { before: 1000, after: 100 }, court_credit_cents: { before: 0, after: 0 },
      shuttle_units: { before: 2, after: -1 }, shuttle_value_cents: { before: 800, after: -400 },
    } as unknown as AmendPreview['assets'];
    render(<AmendChanges preview={{ ...base, new_total_cents: 1800, assets }} noun="share" assets={['shuttle_stock']} />);
    expect(screen.getByText('Club bank').parentElement).toHaveTextContent('$10.00 → $1.00');
    const stock = screen.getByText('Shuttle stock').parentElement as HTMLElement;
    expect(stock).toHaveTextContent('2 shuttles · $8.00 → -1 shuttle · -$4.00Below zero');
    expect(within(stock).getByText('Below zero')).toBeInTheDocument();
    expect(screen.queryByText('Court credit')).not.toBeInTheDocument();
  });

  it('shows no asset rows when the server sends none', () => {
    render(<AmendChanges preview={{ ...base, assets: undefined as unknown as AmendPreview['assets'] }} noun="charge" assets={['court_credit']} />);
    expect(screen.queryByText('Club assets')).not.toBeInTheDocument();
  });

  it('counts a payer change as a change, and shows what the member paid', () => {
    const changes = [{ user_id: 'u2', member_name: 'Alice', old_cents: 0, new_cents: 0, old_paid_cents: 0, new_paid_cents: 8400 }];
    render(<AmendChanges preview={{ ...base, changes }} noun="share" assets={[]} />);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    const row = screen.getByRole('row', { name: /Alice/ });
    expect(row).toHaveTextContent('Paid $0.00 → $84.00');
    expect(row).toHaveTextContent('Paid changed');
  });
});
