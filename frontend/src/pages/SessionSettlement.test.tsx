import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import SessionSettlement from './SessionSettlement';
import { api } from '../services/api';
import { useAuth } from '../context/useAuth';
import type { SettlementView } from '../types';

vi.mock('../services/api', () => ({ api: { getSessionSettlement: vi.fn(), reverseSettlement: vi.fn(), reverseTransaction: vi.fn() } }));
vi.mock('../context/useAuth', () => ({ useAuth: vi.fn() }));

const view: SettlementView = {
  settlement_id: 'st1', transaction_id: 't1',
  session: { id: 's1', title: 'Game - 22/12', starts_at: '2026-12-22T07:00:00Z', ends_at: '2026-12-22T10:00:00Z' },
  rates: { base_hours: 2, base_rate_cents: 3000, extra_hours: 1, extra_rate_cents: 2900, shuttles_per_hour: 5, actual_shuttles: 15 },
  bands: {
    base: { hours: 2, court_cents: 6000, shuttle_units: 10, shuttle_cents: 4000, total_cents: 10000, heads: 2 },
    extra: null,
  },
  totals: { court_cents: 6000, shuttle_cents: 4000, shuttle_units: 10, charged_cents: 10000, surplus_cents: 0 },
  lines: [
    { user_id: 'u1', name: 'Karthik', in_base: true, in_extra: false, comped: false, amount_cents: 5000 },
    { user_id: 'u2', name: 'Hari', in_base: true, in_extra: false, comped: false, amount_cents: 5000 },
  ],
  stock_after: { units: 0, amount_cents: 0 },
  settled_at: '2026-12-22T11:00:00Z',
  reversed_at: null,
};

function renderPage(path = '/sessions/s1/settlement') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes><Route path="/sessions/:id/settlement" element={<SessionSettlement />} /></Routes>
    </MemoryRouter>
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(useAuth).mockReturnValue({ isAdmin: true } as never);
  vi.mocked(api.getSessionSettlement).mockResolvedValue(view);
});

describe('Session settlement page', () => {
  it('offers an admin Amend and Reverse on the live settlement', async () => {
    renderPage();
    expect(await screen.findByRole('link', { name: 'Amend Game - 22/12' })).toHaveAttribute('href', '/admin/transactions/t1/amend');
    expect(screen.getByRole('button', { name: 'Reverse Game - 22/12' })).toBeInTheDocument();
  });

  it('offers a member neither action', async () => {
    vi.mocked(useAuth).mockReturnValue({ isAdmin: false } as never);
    renderPage();
    await screen.findByText('Game - 22/12');
    expect(screen.queryByRole('link', { name: /Amend/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Reverse/ })).not.toBeInTheDocument();
  });

  it('offers no action on a reversed or imported settlement', async () => {
    vi.mocked(api.getSessionSettlement).mockResolvedValue({ ...view, reversed_at: '2026-12-24T00:00:00Z' });
    const { unmount } = renderPage();
    expect(await screen.findByText(/This settlement was reversed on/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Reverse/ })).not.toBeInTheDocument();
    unmount();
    vi.mocked(api.getSessionSettlement).mockResolvedValue({ ...view, imported: { played_date: '2026-09-22', date_basis: 'title', total_cents: 0, lines: [], sources: [] } });
    renderPage();
    await screen.findByText('Game - 22/12');
    expect(screen.queryByRole('link', { name: /Amend/ })).not.toBeInTheDocument();
  });

  it('shows the Amended banner, the reason and the history', async () => {
    vi.mocked(api.getSessionSettlement).mockResolvedValue({
      ...view, amended: true, reason: 'Venue charged $29/h for the extra court.',
      history: [{ action: 'amended', recorded_at: '2026-12-24T03:00:00Z', actor_name: 'Karthik', reason: 'Venue charged $29/h for the extra court.', old_total_cents: 19499, new_total_cents: 19299, changes: [{ user_id: 'u2', member_name: 'Hari', old_cents: 2438, new_cents: 2413 }] }],
    });
    renderPage();
    expect(await screen.findByRole('status')).toHaveTextContent('Amended');
    expect(screen.getByRole('status')).toHaveTextContent('Reason: Venue charged $29/h for the extra court.');
    expect(screen.getByRole('region', { name: 'History' })).toHaveTextContent('Hari $24.38 → $24.13');
  });

  it('reverses with a reason through the generic route and shows the reversed settlement', async () => {
    vi.mocked(api.reverseTransaction).mockResolvedValue({ id: 'r1' } as never);
    const user = userEvent.setup();
    renderPage();
    await user.click(await screen.findByRole('button', { name: 'Reverse Game - 22/12' }));
    await user.type(screen.getByLabelText('Reason (required)'), 'Wrong night');
    vi.mocked(api.getSessionSettlement).mockResolvedValue({ ...view, reversed_at: '2026-12-24T00:00:00Z' });
    await user.click(screen.getByRole('button', { name: 'Reverse settlement' }));
    expect(await screen.findByText(/This settlement was reversed on/)).toBeInTheDocument();
    expect(api.reverseTransaction).toHaveBeenCalledWith('t1', { reason: 'Wrong night', request_id: expect.any(String) });
    expect(api.reverseSettlement).not.toHaveBeenCalled();
    await waitFor(() => expect(api.getSessionSettlement).toHaveBeenLastCalledWith('s1', 'st1'));
  });

  it('hides Amend when the server does not name the transaction', async () => {
    vi.mocked(api.getSessionSettlement).mockResolvedValue({ ...view, transaction_id: undefined });
    renderPage();
    expect(await screen.findByRole('button', { name: 'Reverse Game - 22/12' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Amend/ })).not.toBeInTheDocument();
  });

  it('reverses through the settlement route when the server does not name the transaction', async () => {
    vi.mocked(api.getSessionSettlement).mockResolvedValue({ ...view, transaction_id: undefined });
    vi.mocked(api.reverseSettlement).mockResolvedValue({ id: 'r1' } as never);
    const user = userEvent.setup();
    renderPage();
    await user.click(await screen.findByRole('button', { name: 'Reverse Game - 22/12' }));
    await user.type(screen.getByLabelText('Reason (required)'), 'Wrong night');
    await user.click(screen.getByRole('button', { name: 'Reverse settlement' }));
    await waitFor(() => expect(api.reverseSettlement).toHaveBeenCalledWith('st1', { reason: 'Wrong night', request_id: expect.any(String) }));
  });
});
