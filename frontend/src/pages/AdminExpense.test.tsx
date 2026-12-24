import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Routes, Route } from 'react-router-dom';
import AdminExpense from './AdminExpense';
import { api } from '../services/api';
import { expenseFixture } from '../test/expense-fixture';
import type { ExpenseInput } from '../types';

vi.mock('../services/api', () => ({ api: { getSession: vi.fn(), listBalances: vi.fn(), previewExpense: vi.fn(), confirmExpense: vi.fn(), cancelUnplayedSession: vi.fn() } }));
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.getSession).mockResolvedValue({ session: { ...expenseFixture().session, session_date: '2026-10-01', rsvps: [{ user_id: 'u1', status: 'in' }, { user_id: 'u2', status: 'in' }, { user_id: 'u3', status: 'waitlisted' }] } } as never);
  vi.mocked(api.listBalances).mockResolvedValue([{ user_id: 'u1', name: 'Priya' }, { user_id: 'u2', name: 'Marcus' }, { user_id: 'u3', name: 'Tom' }] as never);
  vi.mocked(api.previewExpense).mockResolvedValue(expenseFixture());
  vi.mocked(api.confirmExpense).mockResolvedValue({ id: 'record' });
});
function show(draft?: ExpenseInput) { return render(<MemoryRouter initialEntries={[{ pathname: '/admin/sessions/s1/expense', state: { draft } }]}><Routes><Route path="/admin/sessions/:id/expense" element={<AdminExpense />} /></Routes></MemoryRouter>); }
describe('Expense form', () => {
  it('lets an early leaver pay only for the first two hours', async () => {
    const result = expenseFixture();
    const split = { ...result, input: { ...result.input, extra_participant_ids: ['u1'] } };
    split.settlement.lines[1].in_extra = false;
    split.settlement.lines[0].amount_cents = 7522;
    split.settlement.lines[1].amount_cents = 4111;
    split.settlement.bands.extra!.heads = 1;
    vi.mocked(api.previewExpense).mockResolvedValue(split);
    const user = userEvent.setup(); show();
    await screen.findByLabelText('Hours played');
    await user.selectOptions(screen.getByLabelText('Hours played'), '3');
    expect(screen.getByRole('checkbox', { name: 'Priya, extra hour' })).toBeChecked();
    await user.click(screen.getByRole('checkbox', { name: 'Marcus, extra hour' }));
    await user.type(screen.getByLabelText('Shuttles used'), '8');
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('region', { name: 'Expense preview' });
    expect(api.previewExpense).toHaveBeenCalledWith('s1', { total_hours: 3, shuttles_used: 8, participant_ids: ['u1', 'u2'], extra_participant_ids: ['u1'] });
    expect(screen.getByText('2 hours only')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /Confirm expense/ }));
    await screen.findByText('Expense recorded');
    expect(api.confirmExpense).toHaveBeenCalledWith('s1', { ...split.input, expected_preview: split.fingerprint });
  });
  it('uses confirmed RSVPs and asks for actual shuttle use', async () => {
    show();
    expect(await screen.findByRole('checkbox', { name: 'Priya' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Marcus' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Tom' })).not.toBeChecked();
    expect(screen.getByLabelText('Shuttles used')).toHaveValue(null);
    expect(api.previewExpense).not.toHaveBeenCalled();
  });
  it('retains the early departure group when editing an assistant preview', async () => {
    show({ ...expenseFixture().input, extra_participant_ids: ['u1'] });
    expect(await screen.findByRole('checkbox', { name: 'Priya, extra hour' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Marcus, extra hour' })).not.toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Marcus' })).toBeChecked();
  });
  it('clears stale previews and keeps extra-hour players within the main group', async () => {
    const user = userEvent.setup(); show({ ...expenseFixture().input });
    await screen.findByLabelText('Shuttles used');
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('button', { name: /Confirm expense/ });
    await user.click(screen.getByRole('checkbox', { name: 'Marcus, extra hour' }));
    expect(screen.queryByRole('button', { name: /Confirm expense/ })).not.toBeInTheDocument();
    await user.click(screen.getByRole('checkbox', { name: 'Priya' }));
    expect(screen.queryByRole('checkbox', { name: 'Priya, extra hour' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('checkbox', { name: 'Tom' }));
    expect(screen.getByRole('checkbox', { name: 'Tom, extra hour' })).toBeChecked();
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await waitFor(() => expect(api.previewExpense).toHaveBeenLastCalledWith('s1', { total_hours: 3, shuttles_used: 8, participant_ids: ['u2', 'u3'], extra_participant_ids: ['u3'] }));
  });
  it('requires an extra-hour player for three hours and omits that group for two hours', async () => {
    const user = userEvent.setup(); show({ ...expenseFixture().input, extra_participant_ids: ['u1'] });
    await screen.findByLabelText('Shuttles used');
    await user.click(screen.getByRole('checkbox', { name: 'Priya, extra hour' }));
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Select at least one player for the extra hour');
    expect(api.previewExpense).not.toHaveBeenCalled();
    await user.selectOptions(screen.getByLabelText('Hours played'), '2');
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await waitFor(() => expect(api.previewExpense).toHaveBeenCalledWith('s1', { total_hours: 2, shuttles_used: 8, participant_ids: ['u1', 'u2'] }));
  });
  it('previews without saving and confirms exactly the returned input', async () => {
    const user = userEvent.setup(); show();
    await screen.findByLabelText('Hours played');
    await user.selectOptions(screen.getByLabelText('Hours played'), '3');
    await user.type(screen.getByLabelText('Shuttles used'), '8');
    await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    expect(await screen.findByRole('region', { name: 'Expense preview' })).toBeInTheDocument();
    expect(api.confirmExpense).not.toHaveBeenCalled();
    expect(api.previewExpense).toHaveBeenCalledWith('s1', { total_hours: 3, shuttles_used: 8, participant_ids: ['u1', 'u2'], extra_participant_ids: ['u1', 'u2'] });
    await user.click(screen.getByRole('button', { name: /Confirm expense/ }));
    await screen.findByText('Expense recorded');
    expect(api.confirmExpense).toHaveBeenCalledWith('s1', { ...expenseFixture().input, expected_preview: expenseFixture().fingerprint });
  });
  it('removes an old preview as soon as a field changes', async () => {
    const user = userEvent.setup(); show(); await screen.findByLabelText('Shuttles used');
    await user.type(screen.getByLabelText('Shuttles used'), '8'); await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await screen.findByRole('button', { name: /Confirm expense/ });
    await user.clear(screen.getByLabelText('Shuttles used'));
    expect(screen.queryByRole('button', { name: /Confirm expense/ })).not.toBeInTheDocument();
  });
  it('discards a preview response after the inputs have changed', async () => {
    let resolve!: (value: ReturnType<typeof expenseFixture>) => void;
    vi.mocked(api.previewExpense).mockReturnValue(new Promise((done) => { resolve = done; }));
    const user = userEvent.setup(); show(); await screen.findByLabelText('Shuttles used');
    await user.type(screen.getByLabelText('Shuttles used'), '8'); await user.click(screen.getByRole('button', { name: 'Preview expense' }));
    await user.clear(screen.getByLabelText('Shuttles used')); resolve(expenseFixture());
    await waitFor(() => expect(screen.getByRole('button', { name: 'Preview expense' })).toBeEnabled());
    expect(screen.queryByRole('region', { name: 'Expense preview' })).not.toBeInTheDocument();
  });
});

it('directs confirmed guest sessions to advanced settlement instead of omitting guests', async () => {
  vi.mocked(api.getSession).mockResolvedValue({ session: { ...expenseFixture().session, guest_rsvps: [{ guest_name: 'Sam', status: 'in', charged_to_user_id: 'u1' }] } } as never);
  show();
  expect(await screen.findByRole('link', { name: 'Open the advanced settlement form' })).toHaveAttribute('href', '/admin/sessions/s1/settle');
  expect(screen.queryByRole('button', { name: 'Preview expense' })).not.toBeInTheDocument();
  expect(api.previewExpense).not.toHaveBeenCalled();
});

it('requires explicit cancellation confirmation without expense inputs and hides expense controls afterwards', async () => {
  vi.mocked(api.cancelUnplayedSession).mockResolvedValue({ status: 'cancelled' } as never);
  const user = userEvent.setup(); show();
  await user.click(await screen.findByRole('button', { name: /Session wasn’t played — mark as cancelled/ }));
  expect(api.cancelUnplayedSession).not.toHaveBeenCalled();
  expect(screen.queryByLabelText('Shuttles used')).not.toBeInTheDocument();
  expect(screen.getByText(/No charges will be created/)).toHaveTextContent('no notifications will be sent');
  await user.type(screen.getByLabelText('Cancellation reason (optional)'), '  No courts  ');
  await user.click(screen.getByRole('button', { name: 'Confirm cancellation' }));
  expect(await screen.findByRole('status')).toHaveTextContent('No settlement required');
  expect(api.cancelUnplayedSession).toHaveBeenCalledWith('s1', 'No courts');
  expect(screen.queryByRole('button', { name: 'Preview expense' })).not.toBeInTheDocument();
  expect(api.previewExpense).not.toHaveBeenCalled();
  expect(api.confirmExpense).not.toHaveBeenCalled();
});

it('allows keeping the expense form without cancelling and discards any old preview', async () => {
  const user = userEvent.setup(); show();
  await user.type(await screen.findByLabelText('Shuttles used'), '8');
  await user.click(screen.getByRole('button', { name: 'Preview expense' }));
  await screen.findByRole('region', { name: 'Expense preview' });
  await user.click(screen.getByRole('button', { name: /Session wasn’t played — mark as cancelled/ }));
  await user.click(screen.getByRole('button', { name: 'Keep expense form' }));
  expect(screen.getByLabelText('Shuttles used')).toHaveValue(8);
  expect(screen.queryByRole('region', { name: 'Expense preview' })).not.toBeInTheDocument();
  expect(api.cancelUnplayedSession).not.toHaveBeenCalled();
});

it('preserves the reason after a conflict and allows retry', async () => {
  vi.mocked(api.cancelUnplayedSession).mockRejectedValueOnce({ response: { data: { message: 'This session has recorded game results.' } } }).mockResolvedValueOnce({ status: 'cancelled' } as never);
  const user = userEvent.setup(); show();
  await user.click(await screen.findByRole('button', { name: /Session wasn’t played — mark as cancelled/ }));
  await user.type(screen.getByLabelText('Cancellation reason (optional)'), 'No courts');
  await user.click(screen.getByRole('button', { name: 'Confirm cancellation' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('recorded game results');
  expect(screen.getByLabelText('Cancellation reason (optional)')).toHaveValue('No courts');
  await user.click(screen.getByRole('button', { name: 'Confirm cancellation' }));
  expect(await screen.findByRole('status')).toHaveTextContent('No settlement required');
  expect(api.cancelUnplayedSession).toHaveBeenCalledTimes(2);
});

it('blocks duplicate cancellation submissions while saving', async () => {
  vi.mocked(api.cancelUnplayedSession).mockReturnValue(new Promise(() => {}));
  const user = userEvent.setup(); show();
  await user.click(await screen.findByRole('button', { name: /Session wasn’t played — mark as cancelled/ }));
  await user.dblClick(screen.getByRole('button', { name: 'Confirm cancellation' }));
  expect(api.cancelUnplayedSession).toHaveBeenCalledTimes(1);
  expect(screen.getByRole('button', { name: 'Keep expense form' })).toBeDisabled();
});

it('offers cancellation for an unplayed guest session', async () => {
  vi.mocked(api.getSession).mockResolvedValue({ session: { ...expenseFixture().session, guest_rsvps: [{ guest_name: 'Sam', status: 'in' }] } } as never);
  vi.mocked(api.cancelUnplayedSession).mockResolvedValue({ status: 'cancelled' } as never);
  const user = userEvent.setup(); show();
  await user.click(await screen.findByRole('button', { name: /Session wasn’t played — mark as cancelled/ }));
  expect(screen.queryByRole('link', { name: 'Open the advanced settlement form' })).not.toBeInTheDocument();
  await user.click(screen.getByRole('button', { name: 'Confirm cancellation' }));
  expect(await screen.findByRole('status')).toHaveTextContent('No settlement required');
});

it('shows an already cancelled session without expense controls', async () => {
  vi.mocked(api.getSession).mockResolvedValue({ session: { ...expenseFixture().session, status: 'cancelled' } } as never);
  show();
  expect(await screen.findByText('No settlement required. This session is excluded from pending expenses.')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Preview expense' })).not.toBeInTheDocument();
});

it('disables cancellation during expense confirmation', async () => {
  vi.mocked(api.confirmExpense).mockReturnValue(new Promise(() => {}));
  const user = userEvent.setup(); show();
  await user.type(await screen.findByLabelText('Shuttles used'), '8');
  await user.click(screen.getByRole('button', { name: 'Preview expense' }));
  await user.click(await screen.findByRole('button', { name: /Confirm expense/ }));
  expect(screen.getByRole('button', { name: /Session wasn’t played — mark as cancelled/ })).toBeDisabled();
});

it('allows cancellation even when the member list cannot load', async () => {
  vi.mocked(api.listBalances).mockRejectedValue(new Error('offline'));
  const user = userEvent.setup(); show();
  await user.click(await screen.findByRole('button', { name: /Session wasn’t played — mark as cancelled/ }));
  expect(screen.getByRole('button', { name: 'Confirm cancellation' })).toBeEnabled();
});
