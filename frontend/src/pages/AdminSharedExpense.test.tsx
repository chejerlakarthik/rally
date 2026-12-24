import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import AdminSharedExpense from './AdminSharedExpense';
import { api } from '../services/api';
import type { AmendPreview, SharedExpensePreview } from '../types';

vi.mock('../services/api', () => ({ api: {
  listBalances: vi.fn(), previewSharedExpense: vi.fn(), confirmSharedExpense: vi.fn(), reverseTransaction: vi.fn(),
  adminListMembers: vi.fn(), previewAmend: vi.fn(), amendTransaction: vi.fn(),
} }));

const preview: SharedExpensePreview = {
  input: { description: 'Team dinner', occurred_on: '2026-11-18', total_cents: 8400, payer_user_id: 'u1', split_method: 'equal', participants: [{ user_id: 'u1' }, { user_id: 'u2' }, { user_id: 'u3' }] },
  payer_name: 'Priya',
  fingerprint: 'f'.repeat(64),
  lines: [
    { user_id: 'u2', name: 'Marcus', share_cents: 2800, net_cents: -2800 },
    { user_id: 'u1', name: 'Priya', share_cents: 2800, net_cents: 5600 },
    { user_id: 'u3', name: 'Tom', share_cents: 2800, net_cents: -2800 },
  ],
};

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.listBalances).mockResolvedValue([{ user_id: 'u1', name: 'Priya' }, { user_id: 'u2', name: 'Marcus' }, { user_id: 'u3', name: 'Tom' }] as never);
  vi.mocked(api.previewSharedExpense).mockResolvedValue(preview);
  vi.mocked(api.confirmSharedExpense).mockResolvedValue({ id: 't1' } as never);
  vi.mocked(api.reverseTransaction).mockResolvedValue({ id: 't2' } as never);
});

async function show() {
  const user = userEvent.setup();
  render(<MemoryRouter><AdminSharedExpense /></MemoryRouter>);
  await screen.findByLabelText('Description');
  return user;
}

async function fill(user: ReturnType<typeof userEvent.setup>, total = '84.00') {
  await user.type(screen.getByLabelText('Description'), 'Team dinner');
  await user.type(screen.getByLabelText('Total ($)'), total);
}

describe('Shared expense form', () => {
  it('selects the paying member as a participant and lets the admin clear them', async () => {
    const user = await show();
    expect(screen.getByRole('checkbox', { name: 'Priya' })).not.toBeChecked();
    await user.selectOptions(screen.getByLabelText('Paid by'), 'u1');
    expect(screen.getByRole('checkbox', { name: 'Priya' })).toBeChecked();

    await user.click(screen.getByRole('checkbox', { name: 'Priya' }));
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    expect(screen.getByRole('checkbox', { name: 'Priya' })).not.toBeChecked();
  });

  it('unticks a payer chosen by mistake, but keeps one the admin ticked', async () => {
    const user = await show();
    await user.selectOptions(screen.getByLabelText('Paid by'), 'u1');
    await user.selectOptions(screen.getByLabelText('Paid by'), 'u2');
    expect(screen.getByRole('checkbox', { name: 'Priya' })).not.toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Marcus' })).toBeChecked();

    // Tom was ticked by hand before being made the payer, so a later change keeps him.
    await user.click(screen.getByRole('checkbox', { name: 'Tom' }));
    await user.selectOptions(screen.getByLabelText('Paid by'), 'u3');
    await user.selectOptions(screen.getByLabelText('Paid by'), 'bank');
    expect(screen.getByRole('checkbox', { name: 'Tom' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Marcus' })).not.toBeChecked();
  });

  it('retries a failed save with the same request ID and starts a new one after an edit', async () => {
    const user = await show();
    await fill(user);
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });

    // The response is lost: the server may or may not have recorded the expense.
    vi.mocked(api.confirmSharedExpense).mockRejectedValueOnce(new Error('Network Error'));
    await user.click(screen.getByRole('button', { name: 'Confirm expense' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('confirm again');
    expect(screen.getByRole('region', { name: 'Expense preview' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Confirm expense' }));
    await screen.findByText('Expense recorded');
    const [first, second] = vi.mocked(api.confirmSharedExpense).mock.calls.map(([input]) => input.request_id);
    expect(first).toBeTruthy();
    expect(second).toBe(first);
  });

  it('keeps the request ID through an Edit that changes nothing', async () => {
    const user = await show();
    await fill(user);
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });
    vi.mocked(api.confirmSharedExpense).mockRejectedValueOnce(new Error('Network Error'));
    await user.click(screen.getByRole('button', { name: 'Confirm expense' }));
    await screen.findByRole('alert');

    // The admin reopens the form to check it, then previews the same bill again.
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    await user.type(screen.getByLabelText('Description'), 'x{Backspace}');
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });
    await user.click(screen.getByRole('button', { name: 'Confirm expense' }));
    await screen.findByText('Expense recorded');
    const [first, second] = vi.mocked(api.confirmSharedExpense).mock.calls.map(([input]) => input.request_id);
    expect(first).toBeTruthy();
    expect(second).toBe(first);
  });

  it('uses a new request ID once the bill is edited', async () => {
    const user = await show();
    await fill(user);
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });
    vi.mocked(api.confirmSharedExpense).mockRejectedValueOnce({ response: { data: { code: 'preview_stale', message: 'The expense changed since the preview. Review it again.' } } });
    await user.click(screen.getByRole('button', { name: 'Confirm expense' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Review it again');
    expect(screen.queryByRole('region', { name: 'Expense preview' })).not.toBeInTheDocument();

    await user.type(screen.getByLabelText('Description'), ' again');
    vi.mocked(api.previewSharedExpense).mockResolvedValueOnce({ ...preview, input: { ...preview.input, description: 'Team dinner again' }, fingerprint: 'e'.repeat(64) });
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });
    await user.click(screen.getByRole('button', { name: 'Confirm expense' }));
    await screen.findByText('Expense recorded');
    const [first, second] = vi.mocked(api.confirmSharedExpense).mock.calls.map(([input]) => input.request_id);
    expect(second).not.toBe(first);
  });

  it('locks the form while saving, so an edit cannot hide the result', async () => {
    const user = await show();
    await fill(user);
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });

    let finish: (value: { id: string }) => void = () => {};
    vi.mocked(api.confirmSharedExpense).mockReturnValueOnce(new Promise((resolve) => { finish = resolve; }) as never);
    await user.click(screen.getByRole('button', { name: 'Confirm expense' }));
    expect(screen.getByLabelText('Description')).toBeDisabled();
    expect(screen.getByRole('checkbox', { name: 'Tom' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Saving…' }));
    finish({ id: 't1' });
    await screen.findByText('Expense recorded');
    expect(api.confirmSharedExpense).toHaveBeenCalledTimes(1);
  });

  it('previews an equal split paid by a member, then confirms the reviewed figures', async () => {
    const user = await show();
    await fill(user);
    await user.selectOptions(screen.getByLabelText('Paid by'), 'u1');
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    await user.click(screen.getByRole('checkbox', { name: 'Tom' }));
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));

    const review = await screen.findByRole('region', { name: 'Expense preview' });
    expect(api.previewSharedExpense).toHaveBeenCalledWith(expect.objectContaining({
      description: 'Team dinner', total_cents: 8400, payer_user_id: 'u1', split_method: 'equal',
      participants: [{ user_id: 'u1' }, { user_id: 'u2' }, { user_id: 'u3' }],
    }));
    expect(review).toHaveTextContent('Paid by Priya');
    expect(review).toHaveTextContent('Priya is credited $56.00');
    expect(screen.getAllByText('$28.00')).toHaveLength(3);

    await user.click(screen.getByRole('button', { name: 'Confirm expense' }));
    await screen.findByText('Expense recorded');
    expect(api.confirmSharedExpense).toHaveBeenCalledWith({ ...preview.input, request_id: expect.stringMatching(/^[0-9a-f-]{36}$/), expected_preview: preview.fingerprint });

    // A mistake is undone with a reversing transaction, which needs a reason.
    await user.click(screen.getByRole('button', { name: 'Reverse Team dinner' }));
    await user.type(screen.getByLabelText('Reason (required)'), 'Recorded the wrong night');
    await user.click(screen.getByRole('button', { name: 'Reverse expense' }));
    await screen.findByText('Expense reversed');
    expect(api.reverseTransaction).toHaveBeenCalledWith('t1', { reason: 'Recorded the wrong night', request_id: expect.stringMatching(/^[0-9a-f-]{36}$/) });
    expect(screen.queryByRole('button', { name: 'Reverse Team dinner' })).not.toBeInTheDocument();
  });

  it('sends a null payer when the club bank paid', async () => {
    const user = await show();
    await fill(user, '9');
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });
    expect(api.previewSharedExpense).toHaveBeenCalledWith(expect.objectContaining({ total_cents: 900, payer_user_id: null, participants: [{ user_id: 'u2' }] }));
  });

  it('requires exact amounts to add up to the total', async () => {
    const user = await show();
    await fill(user);
    await user.selectOptions(screen.getByLabelText('Split'), 'exact');
    await user.click(screen.getByRole('checkbox', { name: 'Priya' }));
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    await user.type(screen.getByLabelText('Amount for Priya'), '50');
    await user.type(screen.getByLabelText('Amount for Marcus'), '30');
    expect(screen.getByText('$4.00 still to assign.')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    expect(screen.getByRole('alert')).toHaveTextContent('The amounts must add up to the total.');
    expect(api.previewSharedExpense).not.toHaveBeenCalled();

    await user.clear(screen.getByLabelText('Amount for Marcus'));
    await user.type(screen.getByLabelText('Amount for Marcus'), '34.00');
    expect(screen.getByText('The amounts add up to the total.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });
    expect(api.previewSharedExpense).toHaveBeenCalledWith(expect.objectContaining({
      split_method: 'exact', participants: [{ user_id: 'u1', amount_cents: 5000 }, { user_id: 'u2', amount_cents: 3400 }],
    }));
  });

  it('sends a weight for each person when splitting by shares', async () => {
    const user = await show();
    await fill(user);
    await user.selectOptions(screen.getByLabelText('Split'), 'shares');
    await user.click(screen.getByRole('checkbox', { name: 'Priya' }));
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    expect(screen.getByLabelText('Shares for Marcus')).toHaveValue(1);
    await user.clear(screen.getByLabelText('Shares for Priya'));
    await user.type(screen.getByLabelText('Shares for Priya'), '2');
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });
    expect(api.previewSharedExpense).toHaveBeenCalledWith(expect.objectContaining({
      split_method: 'shares', participants: [{ user_id: 'u1', weight: 2 }, { user_id: 'u2', weight: 1 }],
    }));
  });

  it('discards the preview when the form changes', async () => {
    const user = await show();
    await fill(user);
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });
    await user.type(screen.getByLabelText('Total ($)'), '1');
    expect(screen.queryByRole('region', { name: 'Expense preview' })).not.toBeInTheDocument();
  });

  it('rejects a malformed total and shows a server refusal', async () => {
    const user = await show();
    await fill(user, '84.005');
    await user.click(screen.getByRole('checkbox', { name: 'Marcus' }));
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    expect(screen.getByRole('alert')).toHaveTextContent('Enter the total in dollars and cents');
    expect(api.previewSharedExpense).not.toHaveBeenCalled();

    vi.mocked(api.previewSharedExpense).mockRejectedValue({ response: { data: { code: 'not_settleable', message: 'Confirm club assets before recording expenses.' } } });
    await user.clear(screen.getByLabelText('Total ($)'));
    await user.type(screen.getByLabelText('Total ($)'), '84');
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Confirm club assets before recording expenses.');
  });
});

describe('Shared expense form in amend mode', () => {
  const seedInput = {
    description: 'Team dinner', occurred_on: '2026-11-18', total_cents: 8400, payer_user_id: 'u1', split_method: 'exact' as const,
    participants: [{ user_id: 'u1', amount_cents: 4200 }, { user_id: 'u2', amount_cents: 2100 }, { user_id: 'u9', amount_cents: 2100 }],
  };
  const amendResult: AmendPreview = {
    kind: 'shared_expense', transaction_id: 't1', fingerprint: 'c'.repeat(64), title: 'Team dinner',
    old_total_cents: 8400, new_total_cents: 8200,
    changes: [
      { user_id: 'u1', member_name: 'Priya', old_cents: 4200, new_cents: 4000 },
      { user_id: 'u2', member_name: 'Marcus', old_cents: 2100, new_cents: 2100 },
      { user_id: 'u9', member_name: 'Sam', old_cents: 2100, new_cents: 2100 },
    ],
    assets: { before: { bank_cents: 5000, court_credit_cents: 0, shuttle_units: 0, shuttle_value_cents: 0 }, after: { bank_cents: 5000, court_credit_cents: 0, shuttle_units: 0, shuttle_value_cents: 0 } },
  };

  async function showAmend(fromLedger = false) {
    vi.mocked(api.adminListMembers).mockResolvedValue([{ id: 'u9', name: 'Sam Former', nickname: '' }] as never);
    vi.mocked(api.previewAmend).mockResolvedValue(amendResult);
    vi.mocked(api.amendTransaction).mockResolvedValue({ replacement: { id: 't3' }, reversal: { id: 't2' } } as never);
    const user = userEvent.setup();
    render(<MemoryRouter><AdminSharedExpense amend={{ transactionId: 't1', seed: { input: seedInput, from_ledger: fromLedger } }} /></MemoryRouter>);
    await screen.findByRole('checkbox', { name: 'Sam' });
    return user;
  }

  it('opens with the stored inputs, including a member removed since', async () => {
    await showAmend();
    expect(screen.getByRole('heading', { name: 'Amend shared expense' })).toBeInTheDocument();
    expect(screen.getByLabelText('Description')).toHaveValue('Team dinner');
    expect(screen.getByLabelText('Total ($)')).toHaveValue('84.00');
    expect(screen.getByLabelText('Date')).toHaveValue('2026-11-18');
    expect(screen.getByLabelText('Paid by')).toHaveValue('u1');
    expect(screen.getByLabelText('Split')).toHaveValue('exact');
    expect(screen.getByRole('checkbox', { name: 'Sam' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Tom' })).not.toBeChecked();
    expect(screen.getByLabelText('Amount for Priya')).toHaveValue('42.00');
    expect(screen.queryByRole('note')).not.toBeInTheDocument();
  });

  it('says when the values come from ledger amounts', async () => {
    await showAmend(true);
    expect(screen.getByRole('note')).toHaveTextContent('ledger amounts as an exact split');
  });

  it('previews the old and new shares, then confirms with a reason, request ID and fingerprint', async () => {
    const user = await showAmend();
    await user.clear(screen.getByLabelText('Total ($)'));
    await user.type(screen.getByLabelText('Total ($)'), '82');
    await user.clear(screen.getByLabelText('Amount for Priya'));
    await user.type(screen.getByLabelText('Amount for Priya'), '40');
    await user.click(screen.getByRole('button', { name: 'Preview amend' }));

    const review = await screen.findByRole('region', { name: 'Amend preview' });
    const input = { ...seedInput, total_cents: 8200, participants: [{ user_id: 'u1', amount_cents: 4000 }, { user_id: 'u2', amount_cents: 2100 }, { user_id: 'u9', amount_cents: 2100 }] };
    expect(api.previewAmend).toHaveBeenCalledWith('t1', { expense: input });
    expect(api.previewSharedExpense).not.toHaveBeenCalled();
    expect(review).toHaveTextContent('$84.00 → $82.00');
    expect(screen.getByRole('columnheader', { name: 'Old share' })).toBeInTheDocument();
    expect(screen.getByRole('row', { name: /Priya/ })).toHaveTextContent('$42.00$40.00-$2.00');
    expect(screen.getByRole('row', { name: /Marcus/ })).toHaveTextContent('No change');
    expect(review).toHaveTextContent('Before: Priya credited $42.00.');
    expect(review).toHaveTextContent('After: Priya credited $42.00.');

    await user.click(screen.getByRole('button', { name: 'Confirm amend' }));
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a reason');
    expect(api.amendTransaction).not.toHaveBeenCalled();

    await user.type(screen.getByLabelText('Reason for the amend (required)'), 'The bill was $82.');
    await user.click(screen.getByRole('button', { name: 'Confirm amend' }));
    await screen.findByText('Expense amended');
    expect(api.amendTransaction).toHaveBeenCalledWith('t1', {
      expense: input, reason: 'The bill was $82.', request_id: expect.stringMatching(/^[0-9a-f-]{36}$/), expected_fingerprint: amendResult.fingerprint,
    });
    expect(screen.queryByRole('button', { name: /^Reverse/ })).not.toBeInTheDocument();
  });

  it('drops a stale preview and keeps the request ID on a lost response', async () => {
    const user = await showAmend();
    await user.selectOptions(screen.getByLabelText('Paid by'), 'bank');
    await user.click(screen.getByRole('button', { name: 'Preview amend' }));
    await screen.findByRole('region', { name: 'Amend preview' });
    expect(screen.getByRole('region', { name: 'Amend preview' })).toHaveTextContent('After: The club bank paid $84.00.');
    await user.type(screen.getByLabelText('Reason for the amend (required)'), 'The club paid.');

    vi.mocked(api.amendTransaction).mockRejectedValueOnce(new Error('Network Error'));
    await user.click(screen.getByRole('button', { name: 'Confirm amend' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('confirm again');
    vi.mocked(api.amendTransaction).mockRejectedValueOnce({ response: { data: { code: 'stale_preview', message: 'The figures changed. Preview again.' } } });
    await user.click(screen.getByRole('button', { name: 'Confirm amend' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Preview again');
    expect(screen.queryByRole('region', { name: 'Amend preview' })).not.toBeInTheDocument();
    const [first, second] = vi.mocked(api.amendTransaction).mock.calls.map(([, body]) => body.request_id);
    expect(second).toBe(first);
  });
});
