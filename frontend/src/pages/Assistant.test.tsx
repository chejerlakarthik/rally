import { beforeEach, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import Assistant from './Assistant';
import { api } from '../services/api';
import { useAuth } from '../context/useAuth';

vi.mock('../services/api', () => ({ api: { getSession: vi.fn() } }));
vi.mock('../context/useAuth', () => ({ useAuth: vi.fn() }));
vi.mock('../components/assistant/AssistantPanel', () => ({ default: () => <div>Assistant controls</div> }));

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(useAuth).mockReturnValue({ isAdmin: true } as never);
  vi.mocked(api.getSession).mockResolvedValue({ session: { id: 's1', title: 'Club night', session_date: '2026-11-24', status: 'open' } } as never);
});

it('links admins from an expense prompt to cancellation in the form', async () => {
  render(<MemoryRouter initialEntries={['/assistant?session=s1']}><Assistant /></MemoryRouter>);
  expect(await screen.findByRole('link', { name: /Session wasn’t played/ })).toHaveAttribute('href', '/admin/sessions/s1/expense#cancel-session');
});

it('does not offer cancellation to members', async () => {
  vi.mocked(useAuth).mockReturnValue({ isAdmin: false } as never);
  render(<MemoryRouter initialEntries={['/assistant?session=s1']}><Assistant /></MemoryRouter>);
  await screen.findByText('Club night');
  expect(screen.queryByRole('link', { name: /Session wasn’t played/ })).not.toBeInTheDocument();
});

it('shows cancelled sessions without assistant expense controls', async () => {
  vi.mocked(api.getSession).mockResolvedValue({ session: { id: 's1', status: 'cancelled' } } as never);
  render(<MemoryRouter initialEntries={['/assistant?session=s1']}><Assistant /></MemoryRouter>);
  expect(await screen.findByRole('status')).toHaveTextContent('No settlement required');
  expect(screen.queryByText('Assistant controls')).not.toBeInTheDocument();
});
