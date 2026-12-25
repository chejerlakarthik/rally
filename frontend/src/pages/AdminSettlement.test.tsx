import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import AdminSettlement from './AdminSettlement';
import { api } from '../services/api';
import type { SettlementPreview } from '../types';

vi.mock('../services/api', () => ({
  api: {
    listBalances: vi.fn(),
    getSession: vi.fn(),
    previewSettlement: vi.fn(),
    settleSession: vi.fn(),
    recordShuttlePurchase: vi.fn(),
    cancelUnplayedSession: vi.fn(),
  },
}));

it('can mark an unplayed session cancelled from the advanced form', async () => {
  vi.mocked(api.cancelUnplayedSession).mockResolvedValue({ status: 'cancelled' } as never);
  const user = userEvent.setup();
  render(<MemoryRouter initialEntries={['/admin/sessions/s1/settle']}><Routes><Route path="/admin/sessions/:id/settle" element={<AdminSettlement />} /></Routes></MemoryRouter>);
  await user.click(await screen.findByRole('button', { name: /Session wasn’t played — mark as cancelled/ }));
  expect(screen.getByRole('heading', { name: 'Mark “Tuesday badminton” as cancelled?' })).toBeInTheDocument();
  expect(screen.queryByLabelText('Did you play on?')).not.toBeInTheDocument();
  await user.click(screen.getByRole('button', { name: 'Confirm cancellation' }));
  expect(await screen.findByRole('status')).toHaveTextContent('No settlement required');
  expect(api.cancelUnplayedSession).toHaveBeenCalledWith('s1', '');
  expect(api.settleSession).not.toHaveBeenCalled();
});

it('keeps cancellation available when an expense cannot be previewed', async () => {
  vi.mocked(api.previewSettlement).mockRejectedValue(shortfallError());
  const user = userEvent.setup();
  renderPage();
  await user.click(await screen.findByRole('button', { name: /Session wasn’t played — mark as cancelled/ }));
  expect(screen.getByRole('button', { name: 'Confirm cancellation' })).toBeEnabled();
});

const members = [
  { user_id: 'u1', name: 'Karthik', balance_cents: 4250 },
  { user_id: 'u2', name: 'Priya', balance_cents: 3100 },
];

function makePreview(overrides: Partial<SettlementPreview> = {}): SettlementPreview {
  return {
    bands: {
      base: {
        hours: 2,
        court_cents: 6000,
        shuttle_units: 10,
        shuttle_cents: 4167,
        total_cents: 10167,
        heads: 2,
      },
      extra: null,
    },
    totals: {
      court_cents: 6000,
      shuttle_cents: 4167,
      shuttle_units: 10,
      charged_cents: 10167,
      surplus_cents: 0,
    },
    lines: [
      { user_id: 'u1', name: 'Karthik', in_base: true, in_extra: false, comped: false, amount_cents: 5084 },
      { user_id: 'u2', name: 'Priya', in_base: true, in_extra: false, comped: false, amount_cents: 5083 },
    ],
    stock_after: { units: 14, amount_cents: 5833 },
    ...overrides,
  };
}

function shortfallError() {
  return {
    response: {
      data: {
        code: 'shuttle_stock_short',
        message: 'This session uses 10 shuttles but stock holds 3.',
        details: { required_units: 10, available_units: 3 },
      },
    },
  };
}

function lastCall<T extends unknown[]>(calls: T[]): T {
  return calls[calls.length - 1];
}

/** Names appear in both the participant list and the breakdown, so scope to one. */
function participants() {
  return within(screen.getByRole('list', { name: 'Participants' }));
}

function renderPage() {
  return render(
    <MemoryRouter initialEntries={['/admin/sessions/s1/settle']}>
      <Routes>
        <Route path="/admin/sessions/:id/settle" element={<AdminSettlement />} />
      </Routes>
    </MemoryRouter>
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.listBalances).mockResolvedValue(members);
  vi.mocked(api.getSession).mockResolvedValue({ session: { id: 's1', title: 'Tuesday badminton', status: 'open' } } as never);
  vi.mocked(api.previewSettlement).mockResolvedValue(makePreview());
});

describe('AdminSettlement', () => {
  it('seeds the form from who said they were coming', async () => {
    renderPage();

    await waitFor(() => expect(participants().getByText('Karthik')).toBeInTheDocument());
    expect(participants().getByText('Priya')).toBeInTheDocument();
  });

  it('shows each person’s share and the total it will charge', async () => {
    renderPage();

    await waitFor(() => expect(participants().getByText('$50.84')).toBeInTheDocument());
    expect(participants().getByText('$50.83')).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: /Settle — charge \$101\.67/ })
    ).toBeInTheDocument();
  });

  // The odd cent is the point: 10167 across two is 5083.5, and the total must
  // still come to exactly 10167.
  it('shows shares that sum to the total', async () => {
    renderPage();

    await waitFor(() => expect(participants().getByText('$50.84')).toBeInTheDocument());
    const preview = vi.mocked(api.previewSettlement).mock.results[0].value as Promise<SettlementPreview>;
    const resolved = await preview;
    const sum = resolved.lines.reduce((total, line) => total + line.amount_cents, 0);
    expect(sum).toBe(resolved.totals.charged_cents);
  });

  it('re-costs when the extra hour is added', async () => {
    const user = userEvent.setup();
    renderPage();

    await waitFor(() => expect(participants().getByText('Karthik')).toBeInTheDocument());
    vi.mocked(api.previewSettlement).mockClear();

    await user.selectOptions(screen.getByLabelText('Did you play on?'), '1');

    await waitFor(() => expect(api.previewSettlement).toHaveBeenCalled());
    const [, input] = lastCall(vi.mocked(api.previewSettlement).mock.calls);
    expect(input?.extra_hours).toBe(1);
  });

  // The form re-costs on every change, so settling must send the same input the
  // displayed figures were derived from — otherwise the admin approves one
  // number and the club charges another.
  it('posts exactly what it last displayed', async () => {
    const user = userEvent.setup();
    vi.mocked(api.settleSession).mockResolvedValue(makePreview());
    renderPage();

    await waitFor(() => expect(participants().getByText('Karthik')).toBeInTheDocument());

    // Change something, so there is a preview to compare the settle against.
    await user.selectOptions(screen.getByLabelText('Did you play on?'), '1');
    await waitFor(() => expect(api.previewSettlement).toHaveBeenCalledTimes(2));

    await user.click(screen.getByRole('button', { name: /Settle — charge/ }));
    await waitFor(() => expect(api.settleSession).toHaveBeenCalled());

    const [sessionId, settled] = lastCall(vi.mocked(api.settleSession).mock.calls);
    const [, previewed] = lastCall(vi.mocked(api.previewSettlement).mock.calls);
    expect(sessionId).toBe('s1');
    expect(settled).toEqual(previewed);
  });

  // Opening the form should cost one request, not two.
  it('costs the session once when opened', async () => {
    renderPage();

    await waitFor(() => expect(participants().getByText('Karthik')).toBeInTheDocument());
    expect(api.previewSettlement).toHaveBeenCalledTimes(1);
  });

  it('offers to record the missing shuttles rather than dead-ending', async () => {
    vi.mocked(api.previewSettlement)
      .mockResolvedValueOnce(makePreview())
      .mockRejectedValue(shortfallError());

    const user = userEvent.setup();
    renderPage();

    await waitFor(() => expect(participants().getByText('Karthik')).toBeInTheDocument());
    await user.selectOptions(screen.getByLabelText('Did you play on?'), '1');

    await waitFor(() =>
      expect(screen.getByText(/uses 10 shuttles but stock holds 3/)).toBeInTheDocument()
    );
    expect(screen.getByRole('button', { name: 'Record' })).toBeInTheDocument();
  });

  it('re-costs after the missing purchase is recorded', async () => {
    vi.mocked(api.previewSettlement)
      .mockResolvedValueOnce(makePreview())
      .mockRejectedValueOnce(shortfallError())
      .mockResolvedValue(makePreview());
    vi.mocked(api.recordShuttlePurchase).mockResolvedValue({} as never);

    const user = userEvent.setup();
    renderPage();

    await waitFor(() => expect(participants().getByText('Karthik')).toBeInTheDocument());
    await user.selectOptions(screen.getByLabelText('Did you play on?'), '1');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Record' })).toBeInTheDocument());

    await user.click(screen.getByRole('button', { name: 'Record' }));

    await waitFor(() => expect(api.recordShuttlePurchase).toHaveBeenCalledWith(
      12, 5000, 'Recorded while settling', undefined, expect.stringMatching(/^[0-9a-f-]{36}$/)
    ));
    await waitFor(() =>
      expect(screen.queryByText(/uses 10 shuttles but stock holds 3/)).not.toBeInTheDocument()
    );
  });

  it('lets a participant be removed', async () => {
    const user = userEvent.setup();
    renderPage();

    await waitFor(() => expect(participants().getByText('Priya')).toBeInTheDocument());
    await user.click(screen.getByRole('button', { name: 'Remove Priya' }));

    expect(participants().queryByText('Priya')).not.toBeInTheDocument();
  });
});

it('previews and posts the edited shuttle count, including zero', async () => {
  const user = userEvent.setup();
  renderPage();
  const field = await screen.findByRole('spinbutton', { name: 'Shuttles used' });
  expect(field).toHaveValue(10);
  await user.clear(field);
  expect(screen.getByRole('button', { name: 'Settle' })).toBeDisabled();
  await user.type(field, '201');
  expect(screen.getByRole('alert')).toHaveTextContent('0 to 200');
  expect(screen.getByRole('button', { name: 'Settle' })).toBeDisabled();
  await user.clear(field);
  vi.mocked(api.previewSettlement).mockResolvedValue(makePreview({
    fingerprint: 'reviewed-zero',
    totals: { court_cents: 6000, shuttle_cents: 0, shuttle_units: 0, charged_cents: 6000, surplus_cents: 0 },
  }));
  await user.type(field, '0');
  await waitFor(() => expect(api.previewSettlement).toHaveBeenLastCalledWith('s1', expect.objectContaining({ actual_shuttles: 0 })));
  expect(await screen.findByText('0 shuttles counted for the whole session')).toBeInTheDocument();
  await user.click(screen.getByRole('button', { name: 'Settle — charge $60.00' }));
  expect(api.settleSession).toHaveBeenCalledWith('s1', expect.objectContaining({ actual_shuttles: 0, expected_preview: 'reviewed-zero' }));
});

it('retains the RSVP list when the initial estimate exceeds stock', async () => {
  vi.mocked(api.previewSettlement).mockRejectedValueOnce(shortfallError());
  const user = userEvent.setup();
  renderPage();
  const field = await screen.findByLabelText('Shuttles used');
  expect(field).toHaveValue(10);
  expect(participants().getByText('Priya')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Settle' })).toBeDisabled();
  await user.clear(field);
  await user.type(field, '3');
  expect(await screen.findByText('3 shuttles counted for the whole session')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Record' })).not.toBeInTheDocument();
});

it('records a late arrival in hours 2 and 3', async () => {
  const user = userEvent.setup();
  renderPage();
  await user.selectOptions(await screen.findByLabelText('Did you play on?'), '1');
  await user.click(participants().getAllByLabelText('Hour 1')[0]);
  const [, input] = lastCall(vi.mocked(api.previewSettlement).mock.calls);
  expect(input?.lines?.[0]).toMatchObject({ hours_played: [2, 3] });
});

it('treats retyping the estimate as no override, and resets the count when the hours change', async () => {
  const user = userEvent.setup();
  renderPage();
  const field = await screen.findByRole('spinbutton', { name: 'Shuttles used' });
  expect(field).toHaveValue(10);

  await user.clear(field);
  await user.type(field, '7');
  await waitFor(() => expect(api.previewSettlement).toHaveBeenLastCalledWith('s1', expect.objectContaining({ actual_shuttles: 7 })));

  // Typing the estimate back is the estimate, not a count that happens to match it.
  await user.clear(field);
  await user.type(field, '10');
  await waitFor(() => expect(api.previewSettlement).toHaveBeenLastCalledWith('s1', expect.not.objectContaining({ actual_shuttles: expect.anything() })));

  await user.clear(field);
  await user.type(field, '7');
  await waitFor(() => expect(api.previewSettlement).toHaveBeenLastCalledWith('s1', expect.objectContaining({ actual_shuttles: 7 })));
  // A new session length has a new estimate, so a count typed against the old one is cleared.
  await user.selectOptions(screen.getByLabelText('Did you play on?'), '1');
  await waitFor(() => expect(api.previewSettlement).toHaveBeenLastCalledWith('s1', expect.objectContaining({ extra_hours: 1 })));
  expect(vi.mocked(api.previewSettlement).mock.lastCall?.[1]).not.toHaveProperty('actual_shuttles');
});

it('never sends a row with no hours, and names the row that needs fixing', async () => {
  const user = userEvent.setup();
  renderPage();
  await user.selectOptions(await screen.findByLabelText('Did you play on?'), '2');
  const firstRow = () => participants().getAllByRole('listitem')[0];
  const hour = (n: number) => within(firstRow()).getByLabelText(`Hour ${n}`);
  await user.click(hour(1));
  await user.click(hour(2));
  await user.click(hour(3));
  // The last ticked hour cannot be unticked; removing the player is the way to drop them.
  expect(hour(4)).toBeChecked();
  expect(hour(4)).toBeDisabled();

  // Shortening the session empties a row that only played the dropped hour.
  vi.mocked(api.previewSettlement).mockClear();
  await user.selectOptions(screen.getByLabelText('Did you play on?'), '1');
  expect(within(firstRow()).getByRole('alert')).toHaveTextContent(/Tick an hour or remove/);
  await new Promise(resolve => setTimeout(resolve, 50));
  for (const [, input] of vi.mocked(api.previewSettlement).mock.calls) {
    expect(input?.lines?.every(line => (line.hours_played?.length ?? 0) > 0)).toBe(true);
  }
  expect(screen.getByRole('button', { name: /^Settle/ })).toBeDisabled();

  await user.click(hour(1));
  await waitFor(() => expect(within(firstRow()).queryByRole('alert')).not.toBeInTheDocument());
});


describe('extra-hour court rate override', () => {
  it('keeps the club default unless a rate is entered', async () => {
    const user = userEvent.setup();
    renderPage();
    const hours = await screen.findByLabelText('Did you play on?');
    expect(screen.queryByLabelText('Extra-hour court rate ($/hour)')).not.toBeInTheDocument();
    await user.selectOptions(hours, '1');
    const field = screen.getByLabelText('Extra-hour court rate ($/hour)');
    expect(field).toHaveValue('');
    expect(vi.mocked(api.previewSettlement).mock.lastCall?.[1]).not.toHaveProperty('extra_rate_cents');

    fireEvent.change(field, { target: { value: '28.75' } });
    await waitFor(() => expect(api.previewSettlement).toHaveBeenLastCalledWith('s1', expect.objectContaining({ extra_rate_cents: 2875 })));
    fireEvent.change(field, { target: { value: '' } });
    await waitFor(() => expect(vi.mocked(api.previewSettlement).mock.lastCall?.[1]).not.toHaveProperty('extra_rate_cents'));
  });

  it.each([['28.75', 2875], ['0', 0]])('previews and confirms a %s dollar rate in integer cents', async (value, cents) => {
    const user = userEvent.setup();
    renderPage();
    await user.selectOptions(await screen.findByLabelText('Did you play on?'), '1');
    vi.mocked(api.previewSettlement).mockResolvedValue(makePreview({
      fingerprint: 'custom-rate-reviewed',
      totals: { court_cents: 6000 + cents, shuttle_cents: 0, shuttle_units: 0, charged_cents: 6000 + cents, surplus_cents: 0 },
    }));
    fireEvent.change(screen.getByLabelText('Extra-hour court rate ($/hour)'), { target: { value } });
    await waitFor(() => expect(api.previewSettlement).toHaveBeenLastCalledWith('s1', expect.objectContaining({ extra_rate_cents: cents })));
    const button = await screen.findByRole('button', { name: `Settle — charge $${cents === 0 ? '60.00' : '88.75'}` });
    await user.click(button);
    expect(api.settleSession).toHaveBeenCalledWith('s1', {
      ...vi.mocked(api.previewSettlement).mock.lastCall?.[1],
      expected_preview: 'custom-rate-reviewed',
    });
  });

  it.each(['-1', '23.001', 'abc', '1e2', '9007199254740992', ' '])('blocks invalid rate %s without requesting a preview', async value => {
    const user = userEvent.setup();
    renderPage();
    await user.selectOptions(await screen.findByLabelText('Did you play on?'), '1');
    await waitFor(() => expect(screen.getByRole('button', { name: /Settle — charge/ })).toBeEnabled());
    const calls = vi.mocked(api.previewSettlement).mock.calls.length;
    fireEvent.change(screen.getByLabelText('Extra-hour court rate ($/hour)'), { target: { value } });
    expect(await screen.findByRole('alert')).toHaveTextContent('Enter a court rate');
    expect(screen.getByRole('button', { name: 'Settle' })).toBeDisabled();
    expect(api.previewSettlement).toHaveBeenCalledTimes(calls);
    expect(api.settleSession).not.toHaveBeenCalled();
  });

  it('preserves the rate across duration changes and omits it without extra hours', async () => {
    const user = userEvent.setup();
    renderPage();
    const hours = await screen.findByLabelText('Did you play on?');
    await user.selectOptions(hours, '1');
    fireEvent.change(screen.getByLabelText('Extra-hour court rate ($/hour)'), { target: { value: '26' } });
    await user.selectOptions(hours, '2');
    await waitFor(() => expect(api.previewSettlement).toHaveBeenLastCalledWith('s1', expect.objectContaining({ extra_hours: 2, extra_rate_cents: 2600 })));
    await user.selectOptions(hours, '0');
    await waitFor(() => expect(vi.mocked(api.previewSettlement).mock.lastCall?.[1]).not.toHaveProperty('extra_rate_cents'));
    await user.selectOptions(hours, '1');
    expect(screen.getByLabelText('Extra-hour court rate ($/hour)')).toHaveValue('26');
  });

  it('blocks confirmation while the new rate is being previewed', async () => {
    const user = userEvent.setup();
    renderPage();
    await user.selectOptions(await screen.findByLabelText('Did you play on?'), '1');
    await waitFor(() => expect(screen.getByRole('button', { name: /Settle — charge/ })).toBeEnabled());
    let resolvePreview!: (preview: SettlementPreview) => void;
    vi.mocked(api.previewSettlement).mockImplementationOnce(() => new Promise(resolve => { resolvePreview = resolve; }));
    fireEvent.change(screen.getByLabelText('Extra-hour court rate ($/hour)'), { target: { value: '27' } });
    expect(screen.getByRole('button', { name: 'Settle' })).toBeDisabled();
    resolvePreview(makePreview({ fingerprint: 'new-rate' }));
    await waitFor(() => expect(screen.getByRole('button', { name: /Settle — charge/ })).toBeEnabled());
  });
});
