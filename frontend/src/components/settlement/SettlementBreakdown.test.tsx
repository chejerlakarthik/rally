import { expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import SettlementBreakdown from './SettlementBreakdown';
import { expenseFixture } from '../../test/expense-fixture';

it('shows hourly shuttle value shares without inventing per-hour shuttle counts', () => {
  const preview = expenseFixture().settlement;
  preview.bands.base = { hours: 2, court_cents: 6000, shuttle_units: 8, shuttle_cents: 2222, total_cents: 8222, heads: 2 };
  preview.bands.extra = { hours: 1, court_cents: 2300, shuttle_units: 0, shuttle_cents: 1111, total_cents: 3411, heads: 1 };
  preview.lines[1].in_extra = false;
  preview.lines[0].amount_cents = 7522;
  preview.lines[1].amount_cents = 4111;
  render(<SettlementBreakdown preview={preview} rates={{ base_hours: 2, base_rate_cents: 3000, extra_hours: 1, extra_rate_cents: 2300, shuttles_per_hour: 2, actual_shuttles: 8 }} showRates />);
  expect(screen.getByText(/2h court.*shuttle share \$22.22/)).toBeInTheDocument();
  expect(screen.getByText(/1h court.*shuttle share \$11.11/)).toBeInTheDocument();
  expect(screen.getByText(/8 shuttles counted for the whole session/)).toBeInTheDocument();
  const guestOrMember = screen.getByText('$41.11').closest('li');
  expect(guestOrMember).toHaveTextContent('Standard hours');
  expect(screen.queryByText(/0 shuttles/)).not.toBeInTheDocument();
});

it('puts each member total under that member\'s own lines, not as an extra list item', () => {
  const preview = expenseFixture().settlement;
  const [host, otherMember] = preview.lines;
  // Two different members who share a display name, each bringing a guest.
  preview.lines = [
    { ...host, amount_cents: 1000 },
    { ...otherMember, name: host.name, amount_cents: 1000 },
    { ...host, guest_name: 'Sam', amount_cents: 1000 },
    { ...otherMember, name: host.name, guest_name: 'Tom', amount_cents: 1100 },
  ];
  render(<SettlementBreakdown preview={preview} />);

  const lists = screen.getAllByRole('list');
  const charges = lists[lists.length - 1];
  const items = Array.from(charges.querySelectorAll(':scope > li'));
  expect(items).toHaveLength(4);
  expect(items[2]).toHaveTextContent('(for guest Sam)');
  expect(items[2]).toHaveTextContent('Total charge for Priya$20.00');
  expect(items[3]).toHaveTextContent('(for guest Tom)');
  expect(items[3]).toHaveTextContent('Total charge for Priya$21.00');
  expect(items[0]).not.toHaveTextContent('Total charge');
  expect(items[1]).not.toHaveTextContent('Total charge');
});

it('shows the member charged on each guest line and totals charges by member ID', () => {
  const preview = expenseFixture().settlement;
  const [host, otherMember] = preview.lines;
  preview.lines = [
    { ...host, amount_cents: 3878 },
    { ...otherMember, name: host.name, amount_cents: 3878 },
    { ...host, guest_name: 'Sam', amount_cents: 3877 },
  ];
  render(<SettlementBreakdown preview={preview} />);

  const guestRow = screen.getByText('(for guest Sam)').closest('li');
  expect(guestRow).toHaveTextContent('Priya (for guest Sam)');
  expect(guestRow).toHaveTextContent('$38.77');
  expect(screen.getByText('Total charge for Priya').closest('li')).toHaveTextContent('$77.55');
});
