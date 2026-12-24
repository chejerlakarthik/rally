import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import CorrectionHistory from './CorrectionHistory';
import type { CorrectionHistoryItem } from '../../types';

const item: CorrectionHistoryItem = {
  action: 'amended', recorded_at: '2026-12-24T01:00:00Z', actor_name: 'Karthik', reason: 'Alice paid, not the bank',
  old_total_cents: 8400, new_total_cents: 8400,
  changes: [
    { user_id: 'u1', member_name: 'Priya', old_cents: 4200, new_cents: 4200 },
    { user_id: 'u2', member_name: 'Alice', old_cents: 0, new_cents: 0, old_paid_cents: 0, new_paid_cents: 8400 },
  ],
};

describe('Correction history', () => {
  it('lists a member whose paid amount changed, and leaves out unchanged members', () => {
    render(<CorrectionHistory history={[item]} />);
    const history = screen.getByRole('region', { name: 'History' });
    expect(history).toHaveTextContent('Alice $0.00 → $0.00 (paid $0.00 → $84.00)');
    expect(history).not.toHaveTextContent('Priya');
  });
});
