import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import Home from './Home';
import { useAuth } from '../context/useAuth';
import { api } from '../services/api';

vi.mock('../context/useAuth', () => ({ useAuth: vi.fn() }));
vi.mock('../services/api', () => ({ api: { getClub: vi.fn() } }));

const login = vi.fn();
const loginWithAccountChoice = vi.fn();

beforeEach(() => {
  vi.clearAllMocks();
  sessionStorage.clear();
  vi.mocked(useAuth).mockReturnValue({ login, loginWithAccountChoice } as unknown as ReturnType<typeof useAuth>);
  vi.mocked(api.getClub).mockResolvedValue({} as never);
});

describe('Home page', () => {
  it('uses the Google account chooser for the next sign-in press after a member asked to switch account', async () => {
    sessionStorage.setItem('rally:switch-account', 'true');
    render(<Home />);

    // Showing the page starts nothing and leaves the request in place.
    expect(await screen.findByRole('heading', { name: 'Rally', level: 1 })).toBeInTheDocument();
    expect(loginWithAccountChoice).not.toHaveBeenCalled();
    expect(sessionStorage.getItem('rally:switch-account')).toBe('true');

    await userEvent.click(screen.getByRole('button', { name: /sign in with google/i }));
    expect(loginWithAccountChoice).toHaveBeenCalledOnce();
    expect(login).not.toHaveBeenCalled();
    // One use only: the next press is a normal sign-in.
    expect(sessionStorage.getItem('rally:switch-account')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: /sign in with google/i }));
    expect(login).toHaveBeenCalledOnce();
    expect(loginWithAccountChoice).toHaveBeenCalledOnce();
  });

  it('falls back to normal sign-in when browser storage is unavailable', async () => {
    const getItem = vi.fn(() => { throw new Error('denied'); });
    vi.stubGlobal('sessionStorage', { getItem, setItem: getItem, removeItem: getItem });
    render(<Home />);

    try {
      await userEvent.click(screen.getByRole('button', { name: /sign in with google/i }));
    } finally {
      vi.unstubAllGlobals();
    }
    expect(getItem).toHaveBeenCalled();
    expect(login).toHaveBeenCalledOnce();
    expect(loginWithAccountChoice).not.toHaveBeenCalled();
  });

  it('offers the sign-in action', async () => {
    render(<Home />);

    await userEvent.click(screen.getByRole('button', { name: /sign in with google/i }));
    expect(login).toHaveBeenCalledOnce();
  });

  it('falls back to a default name before the club loads', async () => {
    render(<Home />);
    expect(await screen.findByRole('heading', { name: 'Rally', level: 1 })).toBeInTheDocument();
  });

  it('shows the club name and venue once loaded', async () => {
    vi.mocked(api.getClub).mockResolvedValue({
      name: 'Weekday Masters',
      venue_name: 'Olympic Park',
      venue_address: '1 Olympic Blvd',
    } as never);

    render(<Home />);

    expect(await screen.findByRole('heading', { name: 'Weekday Masters', level: 1 })).toBeInTheDocument();
    expect(screen.getByText('Olympic Park')).toBeInTheDocument();
    expect(screen.getByText('1 Olympic Blvd')).toBeInTheDocument();
  });

  it('still renders the landing page when the club request fails', async () => {
    vi.mocked(api.getClub).mockRejectedValue(new Error('offline'));
    vi.spyOn(console, 'error').mockImplementation(() => {});

    render(<Home />);

    expect(await screen.findByRole('button', { name: /sign in with google/i })).toBeInTheDocument();
    expect(screen.queryByText('Our Venue')).not.toBeInTheDocument();
  });
});
