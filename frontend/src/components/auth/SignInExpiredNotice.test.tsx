import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import SignInExpiredNotice from './SignInExpiredNotice';
import { useAuth } from '../../context/useAuth';
import { currentAccessToken, setTokenProvider } from '../../services/auth-session';

vi.mock('../../context/useAuth', () => ({ useAuth: vi.fn() }));

const login = vi.fn();

async function expireSignIn(requests = 1) {
  setTokenProvider(async () => { throw { error: 'login_required' }; });
  await act(async () => {
    await Promise.allSettled(Array.from({ length: requests }, () => currentAccessToken()));
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  setTokenProvider(null);
  vi.mocked(useAuth).mockReturnValue({ login } as unknown as ReturnType<typeof useAuth>);
});

describe('SignInExpiredNotice', () => {
  it('shows nothing while the session is healthy', () => {
    render(<SignInExpiredNotice />);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('shows one message when several requests fail together', async () => {
    render(<SignInExpiredNotice />);
    await expireSignIn(4);
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(screen.getByRole('alert')).toHaveTextContent('Your sign-in has expired. Sign in again to continue.');
  });

  it('starts sign-in from the button', async () => {
    render(<SignInExpiredNotice />);
    await expireSignIn();
    await userEvent.click(screen.getByRole('button', { name: 'Sign in again' }));
    expect(login).toHaveBeenCalledOnce();
  });

  it('can be dismissed, so a member can copy unsaved work first', async () => {
    render(<SignInExpiredNotice />);
    await expireSignIn();
    await userEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(login).not.toHaveBeenCalled();
  });

  it('does not show for a network failure during renewal', async () => {
    render(<SignInExpiredNotice />);
    setTokenProvider(async () => { throw new TypeError('Failed to fetch'); });
    await act(async () => { await currentAccessToken().catch(() => undefined); });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });
});
