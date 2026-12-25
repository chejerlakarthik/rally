import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import PendingApproval from './PendingApproval';
import { useAuth } from '../context/useAuth';
import { api } from '../services/api';
import { SWITCH_ACCOUNT_KEY } from '../utils/accountSwitch';
import type { MembershipStatus } from '../types';

vi.mock('../context/useAuth', () => ({ useAuth: vi.fn() }));
vi.mock('../services/api', () => ({ api: { getMe: vi.fn() } }));

const logout = vi.fn();
const login = vi.fn();
const refreshUser = vi.fn();

const jane = (membership_status: MembershipStatus) => ({
  name: 'Jane Player', email: 'jane@example.com', profile_picture: '', membership_status,
});

function signInAs(status: MembershipStatus | null) {
  vi.mocked(useAuth).mockReturnValue({
    user: status ? jane(status) : null,
    isApproved: status === 'approved',
    logout,
    login,
    refreshUser,
  } as unknown as ReturnType<typeof useAuth>);
}

function renderPage() {
  return render(
    <MemoryRouter initialEntries={['/pending']}>
      <Routes>
        <Route path="/pending" element={<PendingApproval />} />
        <Route path="/dashboard" element={<p>Club dashboard</p>} />
      </Routes>
    </MemoryRouter>,
  );
}

const checkButton = () => screen.getByRole('button', { name: /check status/i });

beforeEach(() => {
  vi.clearAllMocks();
  sessionStorage.clear();
  refreshUser.mockResolvedValue(undefined);
  signInAs('pending');
});

describe('PendingApproval page states', () => {
  it('tells a pending member their request is waiting and how to find out more', () => {
    renderPage();

    expect(screen.getByRole('heading', { name: 'Membership Pending' })).toBeInTheDocument();
    expect(screen.getByText(/waiting for a club admin/i)).toBeInTheDocument();
    expect(screen.getByText('Jane')).toBeInTheDocument();
  });

  it('does not promise a notification that the system never sends', () => {
    renderPage();

    expect(screen.queryByText(/be notified/i)).not.toBeInTheDocument();
    expect(screen.getByText(/does not send a message/i)).toBeInTheDocument();
  });

  it('tells a rejected member the request was not approved, not that it is pending', () => {
    signInAs('rejected');
    renderPage();

    expect(screen.getByRole('heading', { name: 'Request Not Approved' })).toBeInTheDocument();
    expect(screen.queryByText('Membership Pending')).not.toBeInTheDocument();
    expect(screen.getByText(/this app cannot change that decision/i)).toBeInTheDocument();
    expect(screen.getByText(/speak to a club admin/i)).toBeInTheDocument();
    expect(screen.queryByText(/what to do next/i)).not.toBeInTheDocument();
  });

  it('does not offer a rejected member a status check, because the status cannot change', () => {
    signInAs('rejected');
    renderPage();

    expect(screen.queryByRole('button', { name: /check status/i })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /sign in with a different account/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^sign out$/i })).toBeInTheDocument();
  });

  it('tells a removed member their membership has ended', () => {
    signInAs('removed');
    renderPage();

    expect(screen.getByRole('heading', { name: 'No Longer a Member' })).toBeInTheDocument();
    expect(screen.queryByText('Membership Pending')).not.toBeInTheDocument();
    expect(screen.getByText(/contact a club admin/i)).toBeInTheDocument();
  });

  it('renders without a user rather than crashing', () => {
    signInAs(null);
    renderPage();

    expect(screen.getByRole('heading', { name: 'Membership Pending' })).toBeInTheDocument();
  });

  it('sends an approved member who lands here into the app', () => {
    signInAs('approved');
    renderPage();

    expect(screen.getByText('Club dashboard')).toBeInTheDocument();
  });
});

describe('PendingApproval check status', () => {
  it('re-reads the member from the server and moves an approved member into the app', async () => {
    vi.mocked(api.getMe).mockResolvedValue(jane('approved') as never);
    // The context is what the router reads, so the page must ask it to refresh.
    refreshUser.mockImplementation(async () => signInAs('approved'));
    renderPage();

    await userEvent.click(checkButton());

    await waitFor(() => expect(refreshUser).toHaveBeenCalledOnce());
    expect(await screen.findByText('Club dashboard')).toBeInTheDocument();
  });

  it('gives an approved member a way in when the context refresh does not land', async () => {
    vi.mocked(api.getMe).mockResolvedValue(jane('approved') as never);
    renderPage();

    await userEvent.click(checkButton());

    expect(await screen.findByRole('heading', { name: 'Membership Approved' })).toBeInTheDocument();
    expect(screen.queryByText('Membership Pending')).not.toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(/membership is approved/i);
    expect(screen.getByRole('link', { name: /open the club/i })).toHaveAttribute('href', '/dashboard');
  });

  it('says so when the request is still pending', async () => {
    vi.mocked(api.getMe).mockResolvedValue(jane('pending') as never);
    renderPage();

    await userEvent.click(checkButton());

    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(/still waiting for approval/i));
    expect(refreshUser).not.toHaveBeenCalled();
    expect(checkButton()).toHaveFocus();
  });

  it('shows the rejection when the request was rejected while the screen stayed open', async () => {
    vi.mocked(api.getMe).mockResolvedValue(jane('rejected') as never);
    refreshUser.mockImplementation(async () => signInAs('rejected'));
    renderPage();

    await userEvent.click(checkButton());

    const heading = await screen.findByRole('heading', { name: 'Request Not Approved' });
    expect(screen.getByRole('status')).toHaveTextContent(/was not approved/i);
    expect(refreshUser).toHaveBeenCalledOnce();
    // The button it was pressed from is gone, so focus moves to the new heading.
    expect(screen.queryByRole('button', { name: /check status/i })).not.toBeInTheDocument();
    expect(heading).toHaveFocus();
  });

  it('keeps the heading and the message in step when the context refresh fails', async () => {
    vi.mocked(api.getMe).mockResolvedValue(jane('rejected') as never);
    // refreshUser swallows its own errors, so the context still says pending.
    renderPage();

    await userEvent.click(checkButton());

    expect(await screen.findByRole('heading', { name: 'Request Not Approved' })).toBeInTheDocument();
    expect(screen.queryByText('Membership Pending')).not.toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(/was not approved/i);
  });

  it('shows a neutral, visible error when the status cannot be read', async () => {
    vi.mocked(api.getMe).mockRejectedValue(new Error('Network Error'));
    renderPage();

    await userEvent.click(checkButton());

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Could not check your status. Try again in a moment.');
    expect(alert).not.toHaveTextContent(/connection/i);
    expect(screen.queryByRole('button', { name: /sign in again/i })).not.toBeInTheDocument();
    expect(api.getMe).toHaveBeenCalledOnce();
    expect(refreshUser).not.toHaveBeenCalled();
    expect(checkButton()).toHaveAttribute('aria-disabled', 'false');
  });

  it('asks the member to sign in again when the server refuses the saved sign-in', async () => {
    vi.mocked(api.getMe).mockRejectedValue({ response: { status: 401 } });
    renderPage();

    await userEvent.click(checkButton());

    expect(await screen.findByRole('alert')).toHaveTextContent(/sign-in has expired/i);
    // One read per press: renewal belongs to the API client, not this page.
    expect(api.getMe).toHaveBeenCalledOnce();
    expect(refreshUser).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole('button', { name: /sign in again/i }));
    expect(login).toHaveBeenCalledOnce();
  });

  it('ignores repeat presses while a check is in flight', async () => {
    let finish: (user: unknown) => void = () => {};
    vi.mocked(api.getMe).mockReturnValue(new Promise(resolve => { finish = resolve; }) as never);
    renderPage();

    // The label changes while the check runs, so hold on to the element.
    const button = checkButton();
    await userEvent.click(button);
    expect(button).toHaveAttribute('aria-disabled', 'true');
    expect(button).toHaveTextContent(/checking/i);
    await userEvent.click(button);
    await userEvent.click(button);
    expect(api.getMe).toHaveBeenCalledOnce();

    finish(jane('pending'));
    await waitFor(() => expect(button).toHaveAttribute('aria-disabled', 'false'));
    expect(button).toHaveTextContent(/check status/i);
  });
});

describe('PendingApproval account switch', () => {
  it('shows which account is signed in', () => {
    renderPage();

    expect(screen.getByText(/signed in as/i)).toHaveTextContent('jane@example.com');
  });

  it('signs out and asks the sign-in page to offer the account chooser', async () => {
    renderPage();

    await userEvent.click(screen.getByRole('button', { name: /sign in with a different account/i }));

    expect(sessionStorage.getItem(SWITCH_ACCOUNT_KEY)).toBe('true');
    expect(logout).toHaveBeenCalledOnce();
  });

  it('lets them sign out without switching', async () => {
    renderPage();

    await userEvent.click(screen.getByRole('button', { name: /^sign out$/i }));

    expect(logout).toHaveBeenCalledOnce();
    expect(sessionStorage.getItem(SWITCH_ACCOUNT_KEY)).toBeNull();
  });
});
