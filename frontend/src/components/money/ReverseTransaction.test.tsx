import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import ReverseTransaction from './ReverseTransaction';
import { reasonError } from './correction';

function setup(reverse = vi.fn().mockResolvedValue({ id: 'r1' })) {
  const onReversed = vi.fn();
  const user = userEvent.setup();
  render(<ReverseTransaction name="Team dinner" noun="expense" consequence="Every member who shared it is notified."
    reverse={reverse} onReversed={onReversed} />);
  return { user, reverse, onReversed };
}

describe('Reverse dialog', () => {
  it('asks first, and cancelling reverses nothing', async () => {
    const { user, reverse, onReversed } = setup();
    await user.click(screen.getByRole('button', { name: 'Reverse Team dinner' }));
    expect(screen.getByRole('group', { name: 'Reverse Team dinner?' })).toHaveTextContent('Every member who shared it is notified.');
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(reverse).not.toHaveBeenCalled();
    expect(onReversed).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Reverse Team dinner' })).toBeInTheDocument();
  });

  it('requires a reason before it posts', async () => {
    const { user, reverse } = setup();
    await user.click(screen.getByRole('button', { name: 'Reverse Team dinner' }));
    await user.type(screen.getByLabelText('Reason (required)'), '   ');
    await user.click(screen.getByRole('button', { name: 'Reverse expense' }));
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a reason');
    expect(screen.getByLabelText('Reason (required)')).toHaveAttribute('aria-invalid', 'true');
    expect(reverse).not.toHaveBeenCalled();
  });

  it('refuses control characters other than newlines', async () => {
    const { user, reverse } = setup();
    await user.click(screen.getByRole('button', { name: 'Reverse Team dinner' }));
    fireEvent.change(screen.getByLabelText('Reason (required)'), { target: { value: 'Recorded\ttwice' } });
    await user.click(screen.getByRole('button', { name: 'Reverse expense' }));
    expect(screen.getByRole('alert')).toHaveTextContent('special characters');
    expect(reverse).not.toHaveBeenCalled();
  });

  it('sends the trimmed reason once, with a request ID, then reports it', async () => {
    let finish: (value: unknown) => void = () => {};
    const { user, reverse, onReversed } = setup(vi.fn().mockReturnValue(new Promise((resolve) => { finish = resolve; })));
    await user.click(screen.getByRole('button', { name: 'Reverse Team dinner' }));
    await user.type(screen.getByLabelText('Reason (required)'), '  Recorded twice  ');
    await user.click(screen.getByRole('button', { name: 'Reverse expense' }));
    expect(screen.getByRole('button', { name: 'Reversing…' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Reversing…' }));
    finish({ id: 'r1' });
    await vi.waitFor(() => expect(onReversed).toHaveBeenCalledTimes(1));
    expect(reverse).toHaveBeenCalledTimes(1);
    expect(reverse).toHaveBeenCalledWith({ reason: 'Recorded twice', request_id: expect.stringMatching(/^[0-9a-f-]{36}$/) });
  });

  it('retries the same reason with the same request ID and a new reason with a new one', async () => {
    const reverse = vi.fn()
      .mockRejectedValueOnce(new Error('Network Error'))
      .mockRejectedValueOnce({ response: { data: { code: 'not_current', message: 'This transaction was already reversed or amended.' } } })
      .mockResolvedValue({ id: 'r1' });
    const { user, onReversed } = setup(reverse);
    await user.click(screen.getByRole('button', { name: 'Reverse Team dinner' }));
    await user.type(screen.getByLabelText('Reason (required)'), 'Recorded twice');
    await user.click(screen.getByRole('button', { name: 'Reverse expense' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Check your connection');
    await user.click(screen.getByRole('button', { name: 'Reverse expense' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('already reversed or amended');
    expect(onReversed).not.toHaveBeenCalled();
    await user.type(screen.getByLabelText('Reason (required)'), ' by mistake');
    await user.click(screen.getByRole('button', { name: 'Reverse expense' }));
    await vi.waitFor(() => expect(onReversed).toHaveBeenCalledTimes(1));
    const [first, second, third] = reverse.mock.calls.map(([body]) => body.request_id);
    expect(second).toBe(first);
    expect(third).not.toBe(first);
    expect(reverse.mock.calls[2][0].reason).toBe('Recorded twice by mistake');
  });
});

describe('reasonError', () => {
  it('accepts 1 to 1,000 characters after trimming, with newlines', () => {
    expect(reasonError('Venue charged $29/h\nfor the extra court.')).toBeNull();
    expect(reasonError(` ${'a'.repeat(1000)} `)).toBeNull();
    expect(reasonError('a'.repeat(1001))).toMatch(/1,000 characters/);
    expect(reasonError('\n \n')).toMatch(/Enter a reason/);
  });
});
