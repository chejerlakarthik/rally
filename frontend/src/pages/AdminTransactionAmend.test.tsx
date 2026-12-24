import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import AdminTransactionAmend from './AdminTransactionAmend';
import { api } from '../services/api';
import type { AmendPreview, AmendSeed, SettlementPreview } from '../types';

vi.mock('../services/api', () => ({
  api: {
    getAmendSeed: vi.fn(),
    previewAmend: vi.fn(),
    amendTransaction: vi.fn(),
    listBalances: vi.fn(),
    adminListMembers: vi.fn(),
    getSession: vi.fn(),
    previewSettlement: vi.fn(),
    recordShuttlePurchase: vi.fn(),
  },
}));

const settlementSeed: AmendSeed = {
  kind: 'session_settlement', transaction_id: 't1', actionable: true,
  settlement: {
    session_id: 's1', session_title: 'Game - 22/12', settlement_id: 'st1',
    input: {
      per_hour: true, base_hours: 2, base_rate_cents: 3000, extra_hours: 1, extra_rate_cents: 3000,
      shuttles_per_hour: 5, actual_shuttles: 15,
      lines: [
        { user_id: 'u1', in_base: true, in_extra: true, comped: false, hours_played: [1, 2, 3] },
        { user_id: 'u2', in_base: true, in_extra: false, comped: false },
        { user_id: 'u9', guest_name: 'Visitor', in_base: true, in_extra: true, comped: false },
      ],
    },
  },
};

const settlementPreview: SettlementPreview = {
  bands: {
    base: { hours: 2, court_cents: 6000, shuttle_units: 10, shuttle_cents: 4000, total_cents: 10000, heads: 3 },
    extra: { hours: 1, court_cents: 2900, shuttle_units: 5, shuttle_cents: 2000, total_cents: 4900, heads: 2 },
  },
  totals: { court_cents: 8900, shuttle_cents: 6000, shuttle_units: 15, charged_cents: 14900, surplus_cents: 0 },
  lines: [
    { user_id: 'u1', name: 'Karthik', in_base: true, in_extra: true, comped: false, amount_cents: 5784 },
    { user_id: 'u2', name: 'Hari', in_base: true, in_extra: false, comped: false, amount_cents: 3333 },
    { user_id: 'u9', name: 'Sam', guest_name: 'Visitor', in_base: true, in_extra: true, comped: false, amount_cents: 5783 },
  ],
  stock_after: { units: 0, amount_cents: 0 },
};

function amendPreview(newKarthik = 5784): AmendPreview {
  return {
    kind: 'session_settlement', transaction_id: 't1', fingerprint: `f${newKarthik}`, title: 'Game - 22/12',
    old_total_cents: 15000, new_total_cents: 14900,
    changes: [
      { user_id: 'u1', member_name: 'Karthik', old_cents: 5834, new_cents: newKarthik },
      { user_id: 'u2', member_name: 'Hari', old_cents: 3333, new_cents: 3333 },
      { user_id: 'u9', member_name: 'Sam', old_cents: 5833, new_cents: 5783 },
    ],
    assets: {
      before: { bank_cents: 10000, court_credit_cents: 500, shuttle_units: 0, shuttle_value_cents: 0 },
      after: { bank_cents: 10000, court_credit_cents: -400, shuttle_units: 0, shuttle_value_cents: 0 },
    },
    settlement_preview: settlementPreview,
  };
}

function renderAt(id = 't1') {
  return render(
    <MemoryRouter initialEntries={[`/admin/transactions/${id}/amend`]}>
      <Routes>
        <Route path="/admin/transactions/:id/amend" element={<AdminTransactionAmend />} />
        <Route path="/sessions/:id/settlement" element={<p>Settlement page</p>} />
      </Routes>
    </MemoryRouter>
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.getAmendSeed).mockResolvedValue(settlementSeed);
  vi.mocked(api.listBalances).mockResolvedValue([
    { user_id: 'u1', name: 'Karthik', balance_cents: 1000 },
    { user_id: 'u2', name: 'Hari', balance_cents: 500 },
  ]);
  vi.mocked(api.adminListMembers).mockResolvedValue([{ id: 'u9', name: 'Sam Removed', nickname: '' }] as never);
  vi.mocked(api.previewAmend).mockImplementation(async (_id, body) =>
    amendPreview(body.settlement?.extra_rate_cents === 2900 ? 5784 : 5834));
  vi.mocked(api.amendTransaction).mockResolvedValue({ replacement: { id: 't3' }, reversal: { id: 't2' } } as never);
});

describe('Settlement form in amend mode', () => {
  it('opens with the recorded values, not club defaults, and previews them at once', async () => {
    renderAt();
    expect(await screen.findByRole('heading', { name: 'Amend settlement' })).toBeInTheDocument();
    expect(screen.getByText('Game - 22/12')).toBeInTheDocument();
    expect(screen.getByLabelText('Court rate for standard hours ($/hour)')).toHaveValue('30.00');
    expect(screen.getByLabelText('Did you play on?')).toHaveValue('1');
    expect(screen.getByLabelText('Extra-hour court rate ($/hour)')).toHaveValue('30.00');
    expect(screen.getByLabelText('Shuttles used')).toHaveValue(15);
    expect(screen.queryByRole('button', { name: /mark as cancelled/ })).not.toBeInTheDocument();
    const participants = within(screen.getByRole('list', { name: 'Participants' }));
    expect(participants.getByText('Hari')).toBeInTheDocument();
    expect(participants.getByText('Sam')).toBeInTheDocument();
    expect(participants.getByText(/for guest Visitor/)).toBeInTheDocument();

    await waitFor(() => expect(api.previewAmend).toHaveBeenCalledTimes(1));
    expect(api.previewSettlement).not.toHaveBeenCalled();
    expect(api.getSession).not.toHaveBeenCalled();
    expect(api.previewAmend).toHaveBeenCalledWith('t1', { settlement: {
      per_hour: true, base_hours: 2, base_rate_cents: 3000, shuttles_per_hour: 5, extra_hours: 1,
      extra_rate_cents: 3000, actual_shuttles: 15,
      lines: [
        { user_id: 'u1', guest_name: undefined, hours_played: [1, 2, 3], in_base: true, in_extra: true, comped: false },
        // A line recorded without hours is opened from its bands.
        { user_id: 'u2', guest_name: undefined, hours_played: [1, 2], in_base: true, in_extra: false, comped: false },
        { user_id: 'u9', guest_name: 'Visitor', hours_played: [1, 2, 3], in_base: true, in_extra: true, comped: false },
      ],
    } });
  });

  it('recosts the extra-hour rate, shows old, new and difference, then amends with a reason', async () => {
    const user = userEvent.setup();
    renderAt();
    const rate = await screen.findByLabelText('Extra-hour court rate ($/hour)');
    await waitFor(() => expect(api.previewAmend).toHaveBeenCalledTimes(1));
    await user.clear(rate);
    await user.type(rate, '29.00');
    await waitFor(() => expect(api.previewAmend).toHaveBeenLastCalledWith('t1', { settlement: expect.objectContaining({ extra_rate_cents: 2900 }) }));

    const changes = await screen.findByRole('region', { name: 'Amend changes' });
    expect(within(changes).getByRole('columnheader', { name: 'Old charge' })).toBeInTheDocument();
    expect(within(changes).getByRole('row', { name: /Karthik/ })).toHaveTextContent('$58.34$57.84-$0.50');
    expect(within(changes).getByRole('row', { name: /Hari/ })).toHaveTextContent('No change');
    expect(changes).toHaveTextContent('$150.00 → $149.00(-$1.00)');
    // Court credit goes below zero, and says so.
    expect(within(changes).getByText('Court credit').parentElement).toHaveTextContent('$5.00 → -$4.00Below zero');
    expect(within(changes).getByText('Shuttle stock')).toBeInTheDocument();
    expect(within(changes).queryByText('Club bank')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Amend settlement' }));
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a reason');
    expect(api.amendTransaction).not.toHaveBeenCalled();

    await user.type(screen.getByLabelText('Reason for the amend (required)'), 'Venue charged $29/h for the extra court.');
    await user.click(screen.getByRole('button', { name: 'Amend settlement' }));
    expect(await screen.findByText('Settlement page')).toBeInTheDocument();
    const [id, body] = vi.mocked(api.amendTransaction).mock.calls[0];
    const [, previewed] = vi.mocked(api.previewAmend).mock.lastCall!;
    expect(id).toBe('t1');
    expect(body).toEqual({
      settlement: previewed.settlement, reason: 'Venue charged $29/h for the extra court.',
      request_id: expect.stringMatching(/^[0-9a-f-]{36}$/), expected_fingerprint: 'f5784',
    });
  });

  it('previews again when the figures went stale, and refuses a blank extra rate', async () => {
    const user = userEvent.setup();
    renderAt();
    await screen.findByRole('region', { name: 'Amend changes' });
    await user.type(screen.getByLabelText('Reason for the amend (required)'), 'Recount');
    vi.mocked(api.amendTransaction).mockRejectedValueOnce({ response: { data: { code: 'stale_preview', message: 'stale' } } });
    await user.click(screen.getByRole('button', { name: 'Amend settlement' }));
    expect(await screen.findByText('Costs changed. Review the new amounts before amending.')).toBeInTheDocument();
    await waitFor(() => expect(api.previewAmend).toHaveBeenCalledTimes(2));

    await user.clear(screen.getByLabelText('Extra-hour court rate ($/hour)'));
    expect(screen.getByText('Enter a court rate of $0 or more, with at most two decimal places.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Amend settlement' })).toBeDisabled();
  });

  it('tells the admin when nothing has changed yet', async () => {
    vi.mocked(api.previewAmend).mockRejectedValue({ response: { data: { code: 'no_change', message: 'Nothing changed.' } } });
    renderAt();
    expect(await screen.findByText('Nothing has changed yet. Change a value to see the new charges.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Amend settlement' })).toBeDisabled();
  });

  it('shows a server refusal on confirm', async () => {
    const user = userEvent.setup();
    renderAt();
    await screen.findByRole('region', { name: 'Amend changes' });
    await user.type(screen.getByLabelText('Reason for the amend (required)'), 'Recount');
    vi.mocked(api.amendTransaction).mockRejectedValueOnce({ response: { data: { code: 'not_current', message: 'This settlement was already amended.' } } });
    await user.click(screen.getByRole('button', { name: 'Amend settlement' }));
    expect(await screen.findByText('This settlement was already amended.')).toBeInTheDocument();
  });
});

describe('Amend route', () => {
  it('refuses a version that is no longer current', async () => {
    vi.mocked(api.getAmendSeed).mockResolvedValue({ ...settlementSeed, actionable: false });
    renderAt();
    expect(await screen.findByRole('alert')).toHaveTextContent('already reversed or amended');
    expect(screen.getByRole('link', { name: 'Back to the ledger' })).toHaveAttribute('href', '/money?tab=ledger');
  });

  it('shows the server message when the seed cannot load', async () => {
    vi.mocked(api.getAmendSeed).mockRejectedValue({ response: { data: { code: 'not_correctable', message: 'Opening balances cannot be amended.' } } });
    renderAt();
    expect(await screen.findByRole('alert')).toHaveTextContent('Opening balances cannot be amended.');
  });

  it('opens the shared expense form for a shared expense', async () => {
    vi.mocked(api.getAmendSeed).mockResolvedValue({
      kind: 'shared_expense', transaction_id: 't5', actionable: true,
      expense: { from_ledger: false, input: { description: 'Coffee', occurred_on: '2026-12-01', total_cents: 900, payer_user_id: null, split_method: 'equal', participants: [{ user_id: 'u1' }] } },
    });
    renderAt('t5');
    expect(await screen.findByRole('heading', { name: 'Amend shared expense' })).toBeInTheDocument();
    expect(await screen.findByLabelText('Description')).toHaveValue('Coffee');
  });

  it('refuses a kind with no form', async () => {
    vi.mocked(api.getAmendSeed).mockResolvedValue({ kind: 'player_topup', transaction_id: 't6', actionable: true });
    renderAt('t6');
    expect(await screen.findByRole('alert')).toHaveTextContent('cannot be amended');
  });
});
